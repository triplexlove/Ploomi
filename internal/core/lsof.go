package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ListeningPortSource lists the machine's listening TCP sockets together with
// the pid that owns each one.
type ListeningPortSource interface {
	ListeningPorts(ctx context.Context) ([]PortBinding, error)
}

// ScanErrorKind classifies a failure of the port scan.
type ScanErrorKind int

const (
	// ScanErrorLaunchFailed: lsof could not be started.
	ScanErrorLaunchFailed ScanErrorKind = iota
	// ScanErrorTimeout: lsof did not finish within its timeout.
	ScanErrorTimeout
	// ScanErrorFailed: lsof exited with an unexpected status.
	ScanErrorFailed
)

// ScanError is the error returned by LsofPortSource. Error() carries the same
// Chinese message as the Swift LocalizedError descriptions.
type ScanError struct {
	Kind    ScanErrorKind
	Message string
}

func (e *ScanError) Error() string {
	switch e.Kind {
	case ScanErrorLaunchFailed:
		return "无法启动 lsof：" + e.Message
	case ScanErrorTimeout:
		return "lsof 超时"
	default:
		return "lsof 失败：" + e.Message
	}
}

// DefaultLsofPath is the only port source on macOS: the system's lsof.
const DefaultLsofPath = "/usr/sbin/lsof"

const defaultLsofTimeout = 3 * time.Second

// LsofPortSource is the only port source: it calls /usr/sbin/lsof, because
// macOS does not expose socket ownership to third-party programs. The zero
// value is ready to use.
type LsofPortSource struct {
	ExecutablePath string
	Timeout        time.Duration
}

func NewLsofPortSource() *LsofPortSource {
	return &LsofPortSource{ExecutablePath: DefaultLsofPath, Timeout: defaultLsofTimeout}
}

// ListeningPorts runs lsof and parses its field output. An empty result means
// nothing is listening; it is not an error.
func (s *LsofPortSource) ListeningPorts(ctx context.Context) ([]PortBinding, error) {
	executable := s.ExecutablePath
	if executable == "" {
		executable = DefaultLsofPath
	}
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = defaultLsofTimeout
	}
	if !isExecutableFile(executable) {
		return nil, &ScanError{Kind: ScanErrorLaunchFailed, Message: "找不到 " + executable}
	}

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, executable, "-w", "-iTCP", "-sTCP:LISTEN", "-P", "-n", "-Fpn")
	// Stdin == nil connects /dev/null (FileHandle.nullDevice in Swift).
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// On timeout: SIGTERM, give it one second, then SIGKILL.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second

	err := cmd.Run()
	if runCtx.Err() != nil {
		if ctx.Err() == nil {
			return nil, &ScanError{Kind: ScanErrorTimeout}
		}
		return nil, ctx.Err()
	}

	status := 0
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return nil, &ScanError{Kind: ScanErrorLaunchFailed, Message: err.Error()}
		}
		status = exitErr.ExitCode()
	}

	text := stdout.String()
	if strings.TrimSpace(text) == "" {
		// lsof exits with 1 when nothing matches: "no listening ports", not a failure.
		if status == 0 || status == 1 {
			return []PortBinding{}, nil
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = fmt.Sprintf("lsof 退出码 %d", status)
		}
		return nil, &ScanError{Kind: ScanErrorFailed, Message: message}
	}

	return ParseLsof(text), nil
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// ParseLsof parses lsof's field output (-Fpn): a "p<pid>" line starts a
// process block and each "n<address>" line is one listening address.
// Bindings are returned in order of first appearance, one per (pid, port).
func ParseLsof(output string) []PortBinding {
	type portKey struct {
		pid  int
		port uint16
	}

	var currentPID *int
	byKey := make(map[portKey]PortBinding)
	var order []portKey

	for _, line := range splitLines(output) {
		if line == "" {
			continue
		}
		rest := line[1:]
		switch line[0] {
		case 'p':
			if pid, err := strconv.ParseInt(rest, 10, 32); err == nil {
				value := int(pid)
				currentPID = &value
			} else {
				currentPID = nil
			}
		case 'n':
			if currentPID == nil {
				continue
			}
			binding, ok := bindingFromAddressField(rest, *currentPID)
			if !ok {
				continue
			}
			key := portKey{pid: *currentPID, port: binding.Port}
			if existing, exists := byKey[key]; exists {
				// Keep a single record per process and port; prefer a specific
				// address over the wildcard one (IPv4 + IPv6 record the same port twice).
				if existing.Host() == "localhost" && binding.Host() != "localhost" {
					byKey[key] = binding
				}
			} else {
				byKey[key] = binding
				order = append(order, key)
			}
		}
	}

	out := make([]PortBinding, 0, len(order))
	for _, key := range order {
		out = append(out, byKey[key])
	}
	return out
}

// bindingFromAddressField parses an lsof "n" field, e.g. "*:5173",
// "127.0.0.1:3000" or "[::1]:4000".
func bindingFromAddressField(field string, pid int) (PortBinding, bool) {
	trimmed := strings.TrimSpace(field)
	colon := strings.LastIndexByte(trimmed, ':')
	if colon < 0 {
		return PortBinding{}, false
	}
	port, err := strconv.ParseUint(trimmed[colon+1:], 10, 16)
	if err != nil || port == 0 {
		return PortBinding{}, false
	}
	address := trimmed[:colon]
	if address == "" {
		address = "*"
	}
	return PortBinding{PID: pid, Port: uint16(port), Address: address}, true
}

// splitLines splits on "\n", "\r\n" or "\r" and omits empty lines, like
// String.split(whereSeparator:) in the Swift parser.
func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\n':
			if i > start {
				lines = append(lines, s[start:i])
			}
			start = i + 1
		case '\r':
			if i > start {
				lines = append(lines, s[start:i])
			}
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}
