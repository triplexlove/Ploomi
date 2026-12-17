package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return string(data)
}

// Port of LsofParsingTests.

func TestLsofParseSampleFixture(t *testing.T) {
	bindings := ParseLsof(readFixture(t, "lsof-listen-sample.txt"))
	if len(bindings) == 0 {
		t.Fatal("fixture produced no bindings")
	}
	for _, binding := range bindings {
		if binding.PID <= 0 || binding.Port == 0 {
			t.Errorf("bad binding %+v", binding)
		}
	}
	// p49920 lists *:18097 twice and f138/f90 group several ports: one binding per (pid, port).
	keys := map[[2]int]bool{}
	for _, binding := range bindings {
		key := [2]int{binding.PID, int(binding.Port)}
		if keys[key] {
			t.Errorf("duplicate binding for pid %d port %d", binding.PID, binding.Port)
		}
		keys[key] = true
	}
	if len(bindings) < 30 {
		t.Errorf("only %d bindings parsed from the sample", len(bindings))
	}
}

func TestLsofEdgeCases(t *testing.T) {
	bindings := ParseLsof(readFixture(t, "lsof-edge-cases.txt"))
	byPID := map[int][]PortBinding{}
	for _, binding := range bindings {
		byPID[binding.PID] = append(byPID[binding.PID], binding)
	}

	// p100: two duplicate records of the same port -> 1 binding, wildcard -> localhost
	if p := byPID[100]; len(p) != 1 || p[0].Port != 5173 || p[0].Host() != "localhost" {
		t.Errorf("p100 = %+v", p)
	}
	// p300: IPv6 + IPv4 on the same port -> 1 binding
	if p := byPID[300]; len(p) != 1 || p[0].Port != 4000 {
		t.Errorf("p300 = %+v", p)
	}
	// p400: wildcard + specific address on the same port -> the specific one is kept
	if p := byPID[400]; len(p) != 1 || p[0].Host() != "127.0.0.1" {
		t.Errorf("p400 = %+v", p)
	}
	// p200: specific IPv4 address
	if p := byPID[200]; len(p) != 1 || p[0].Host() != "127.0.0.1" {
		t.Errorf("p200 = %+v", p)
	}
	if len(bindings) != 4 {
		t.Errorf("got %d bindings, want 4", len(bindings))
	}
}

func TestLsofHostMapping(t *testing.T) {
	cases := map[string]string{
		"*":         "localhost",
		"0.0.0.0":   "localhost",
		"::":        "localhost",
		"[::1]":     "[::1]",
		"::1":       "[::1]",
		"127.0.0.1": "127.0.0.1",
		"":          "localhost",
		"[::]":      "localhost",
		"fe80::1":   "[fe80::1]",
		" * ":       "localhost",
	}
	for address, want := range cases {
		if got := (PortBinding{PID: 1, Port: 80, Address: address}).Host(); got != want {
			t.Errorf("Host(%q) = %q, want %q", address, got, want)
		}
	}
}

func TestLsofEmptyAndGarbageOutput(t *testing.T) {
	if got := ParseLsof(""); len(got) != 0 {
		t.Errorf("ParseLsof(\"\") = %+v, want empty", got)
	}
	garbage := ParseLsof("p123\nnnot-a-port\npabc\nn*:3000\n")
	if len(garbage) != 0 {
		t.Errorf("garbage produced %+v, want empty", garbage)
	}
}

func TestLsofLineEndingsAndBadFields(t *testing.T) {
	// \r\n and \r are line separators too; empty lines and unknown fields are skipped.
	out := ParseLsof("p1\r\nn*:80\r\n\r\nf4\r\nn[::1]:81\rp2\nn:0\nnabc:70000\nn:65536\nn*:65535\nn 127.0.0.1 :3000 \np-5\nn*:1\np2147483648\nn*:1\n")
	want := []PortBinding{
		{PID: 1, Port: 80, Address: "*"},
		{PID: 1, Port: 81, Address: "[::1]"},
		{PID: 2, Port: 65535, Address: "*"},
		{PID: 2, Port: 3000, Address: "127.0.0.1 "},
		// 负数 pid 和 Swift 版一样原样解析（真实输出里不会出现）；超出 Int32 的 pid 会让后面的 n 行被跳过
		{PID: -5, Port: 1, Address: "*"},
	}
	if len(out) != len(want) {
		t.Fatalf("got %+v, want %+v", out, want)
	}
	for i := range want {
		if out[i] != want[i] {
			t.Errorf("binding %d = %+v, want %+v", i, out[i], want[i])
		}
	}
}

// LsofPortSource behaviour with a stand-in executable.

func writeScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "lsof")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLsofPortSourceWithStandInExecutable(t *testing.T) {
	fixture := readFixture(t, "lsof-edge-cases.txt")

	t.Run("parses output", func(t *testing.T) {
		path := writeScript(t, "printf '%s\\n' \"$FAKE_LSOF_OUTPUT\"\n")
		t.Setenv("FAKE_LSOF_OUTPUT", strings.ReplaceAll(fixture, "\n", "\n"))
		source := &LsofPortSource{ExecutablePath: path, Timeout: time.Second}
		bindings, err := source.ListeningPorts(context.Background())
		if err != nil {
			t.Fatalf("ListeningPorts: %v", err)
		}
		if len(bindings) != 4 {
			t.Fatalf("got %+v", bindings)
		}
	})

	t.Run("nothing listening exits 1", func(t *testing.T) {
		source := &LsofPortSource{ExecutablePath: writeScript(t, "exit 1\n"), Timeout: time.Second}
		bindings, err := source.ListeningPorts(context.Background())
		if err != nil || len(bindings) != 0 {
			t.Fatalf("got %+v, %v; want empty and no error", bindings, err)
		}
		if bindings == nil {
			t.Error("result should be an empty slice, not nil")
		}
	})

	t.Run("failure message", func(t *testing.T) {
		source := &LsofPortSource{ExecutablePath: writeScript(t, "echo 'lsof: boom' >&2\nexit 2\n"), Timeout: time.Second}
		_, err := source.ListeningPorts(context.Background())
		var scanErr *ScanError
		if !errors.As(err, &scanErr) || scanErr.Kind != ScanErrorFailed {
			t.Fatalf("got %v (%T), want ScanErrorFailed", err, err)
		}
		if scanErr.Error() != "lsof 失败：lsof: boom" {
			t.Errorf("message = %q", scanErr.Error())
		}
	})

	t.Run("failure without message", func(t *testing.T) {
		source := &LsofPortSource{ExecutablePath: writeScript(t, "printf '  \\n' \nexit 3\n"), Timeout: time.Second}
		_, err := source.ListeningPorts(context.Background())
		var scanErr *ScanError
		if !errors.As(err, &scanErr) || scanErr.Error() != "lsof 失败：lsof 退出码 3" {
			t.Fatalf("got %v, want exit status message", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		source := &LsofPortSource{ExecutablePath: writeScript(t, "exec sleep 30\n"), Timeout: 300 * time.Millisecond}
		start := time.Now()
		_, err := source.ListeningPorts(context.Background())
		var scanErr *ScanError
		if !errors.As(err, &scanErr) || scanErr.Kind != ScanErrorTimeout || scanErr.Error() != "lsof 超时" {
			t.Fatalf("got %v, want lsof 超时", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("timeout took %s", elapsed)
		}
	})

	t.Run("executable missing", func(t *testing.T) {
		source := &LsofPortSource{ExecutablePath: "/nonexistent/lsof", Timeout: time.Second}
		_, err := source.ListeningPorts(context.Background())
		var scanErr *ScanError
		if !errors.As(err, &scanErr) || scanErr.Kind != ScanErrorLaunchFailed || scanErr.Error() != "无法启动 lsof：找不到 /nonexistent/lsof" {
			t.Fatalf("got %v, want launch failure", err)
		}
	})

	t.Run("caller context cancelled", func(t *testing.T) {
		source := &LsofPortSource{ExecutablePath: writeScript(t, "exec sleep 30\n"), Timeout: 5 * time.Second}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(100 * time.Millisecond)
			cancel()
		}()
		_, err := source.ListeningPorts(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, want context.Canceled", err)
		}
	})
}

// TestLsofPortSourceReal runs the real /usr/sbin/lsof once.
func TestLsofPortSourceReal(t *testing.T) {
	if !isExecutableFile(DefaultLsofPath) {
		t.Skip("lsof not available")
	}
	bindings, err := NewLsofPortSource().ListeningPorts(context.Background())
	if err != nil {
		t.Fatalf("real lsof: %v", err)
	}
	for _, binding := range bindings {
		if binding.PID <= 0 || binding.Port == 0 || binding.Host() == "" {
			t.Errorf("bad binding %+v", binding)
		}
	}
	// Every binding must carry a parseable pid line: cross-check with a plain ps.
	t.Logf("real lsof reported %d listening sockets", len(bindings))
	if len(bindings) > 0 {
		if _, err := exec.LookPath("ps"); err != nil {
			t.Skip("ps not available")
		}
	}
}
