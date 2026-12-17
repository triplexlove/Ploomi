package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ContainerSourcer lists the running Docker containers.
type ContainerSourcer interface {
	// Containers returns the running containers with their published ports.
	// An empty result is not an error.
	Containers(ctx context.Context) ([]Container, error)
}

// ContainerStopper stops a Docker container.
type ContainerStopper interface {
	// StopContainer stops the container, letting it at most timeout to exit
	// before it is killed.
	StopContainer(ctx context.Context, id string, timeout time.Duration) error
}

// ErrContainerNotFound is returned (wrapped) by ContainerStopper
// implementations when the container no longer exists.
var ErrContainerNotFound = errors.New("docker: no such container")

// ErrDockerCLINotFound is returned (wrapped) when no docker CLI is available.
var ErrDockerCLINotFound = errors.New("docker: CLI not found")

// DefaultDockerTimeout bounds each docker CLI call.
const DefaultDockerTimeout = 3 * time.Second

// DefaultContainerStopTimeout is how long a container gets to shut down
// gracefully before docker kills it.
const DefaultContainerStopTimeout = 10 * time.Second

// wellKnownDockerPaths are where the Docker Desktop and OrbStack CLIs live.
// GUI apps inherit launchd's minimal PATH (/usr/bin:/bin:/usr/sbin:/sbin), so
// the CLI is looked up there when it is not on PATH.
var wellKnownDockerPaths = []string{
	"/usr/local/bin/docker",
	"/opt/homebrew/bin/docker",
	"/Applications/Docker.app/Contents/Resources/bin/docker",
	"/Applications/OrbStack.app/Contents/MacOS/xbin/docker",
}

// DockerContainerSource implements ContainerSourcer with the docker CLI:
// `docker ps -q` followed by `docker inspect`. The result is empty when the
// CLI is missing or the daemon is down; that is never an error. The zero value
// is ready to use.
type DockerContainerSource struct {
	// ExecutablePath pins the docker CLI to use. When empty, the CLI is
	// searched on PATH and in the well-known install locations, and every
	// distinct CLI that answers is asked (machines can run several runtimes).
	ExecutablePath string
	// Timeout bounds each CLI call (default 3 s).
	Timeout time.Duration
}

func NewDockerContainerSource() *DockerContainerSource {
	return &DockerContainerSource{}
}

// Containers lists running containers with their published ports.
func (s *DockerContainerSource) Containers(ctx context.Context) ([]Container, error) {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultDockerTimeout
	}
	var all []Container
	seen := map[string]bool{}
	for _, docker := range s.candidates() {
		out, err := runDocker(ctx, docker, timeout, "ps", "-q")
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue // daemon down or CLI broken: try the next one
		}
		ids := dockerLines(out)
		if len(ids) == 0 {
			continue
		}
		containers, err := inspectContainers(ctx, docker, timeout, ids)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		for _, container := range containers {
			if container.ID != "" && seen[container.ID] {
				continue
			}
			seen[container.ID] = true
			all = append(all, container)
		}
	}
	if all == nil {
		return []Container{}, nil
	}
	return all, nil
}

// candidates returns the distinct docker CLI executables to try, in order.
func (s *DockerContainerSource) candidates() []string {
	if s.ExecutablePath != "" {
		if isExecutableFile(s.ExecutablePath) {
			return []string{s.ExecutablePath}
		}
		return nil
	}
	paths := []string{}
	if onPath, err := exec.LookPath("docker"); err == nil {
		paths = append(paths, onPath)
	}
	paths = append(paths, wellKnownDockerPaths...)
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, ".orbstack", "bin", "docker"))
	}
	var out []string
	resolved := map[string]bool{}
	for _, path := range paths {
		if !isExecutableFile(path) {
			continue
		}
		// Symlinks (e.g. /usr/local/bin/docker -> OrbStack) name the same CLI.
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			real = path
		}
		if resolved[real] {
			continue
		}
		resolved[real] = true
		out = append(out, path)
	}
	return out
}

// runDocker runs the docker CLI and returns its stdout. The call is bounded
// by timeout; the context must come from the caller.
func runDocker(ctx context.Context, docker string, timeout time.Duration, args ...string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, docker, args...)
	cmd.Env = append(os.Environ(), "DOCKER_CLI_HINTS=false")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		if runCtx.Err() != nil && ctx.Err() == nil {
			return nil, fmt.Errorf("docker %s: %w", strings.Join(args, " "), context.DeadlineExceeded)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return nil, fmt.Errorf("docker %s: %s", strings.Join(args, " "), message)
	}
	return stdout.Bytes(), nil
}

func dockerLines(out []byte) []string {
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// inspectContainers runs `docker inspect` for the ids (in batches) and
// converts the result.
func inspectContainers(ctx context.Context, docker string, timeout time.Duration, ids []string) ([]Container, error) {
	var containers []Container
	for start := 0; start < len(ids); start += dockerInspectBatch {
		end := min(start+dockerInspectBatch, len(ids))
		out, err := runDocker(ctx, docker, timeout, append([]string{"inspect"}, ids[start:end]...)...)
		if err != nil {
			return nil, err
		}
		var inspected []dockerInspect
		if err := json.Unmarshal(out, &inspected); err != nil {
			return nil, fmt.Errorf("docker inspect: %w", err)
		}
		for _, item := range inspected {
			containers = append(containers, containerFromInspect(item))
		}
	}
	return containers, nil
}

const dockerInspectBatch = 100

// dockerInspect is the subset of `docker inspect` output that is used.
type dockerInspect struct {
	ID    string `json:"Id"`
	Name  string `json:"Name"`
	Image string `json:"Image"`
	State struct {
		Status    string `json:"Status"`
		StartedAt string `json:"StartedAt"`
	} `json:"State"`
	Config struct {
		Image  string            `json:"Image"`
		Labels map[string]string `json:"Labels"`
	} `json:"Config"`
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
	} `json:"NetworkSettings"`
}

const (
	labelComposeProject   = "com.docker.compose.project"
	labelComposeWorkDir   = "com.docker.compose.project.working_dir"
	containerStateRunning = "running"
)

// containerFromInspect converts one `docker inspect` entry.
func containerFromInspect(d dockerInspect) Container {
	container := Container{
		ID:    d.ID,
		Name:  strings.TrimPrefix(d.Name, "/"),
		Image: d.Config.Image,
		State: d.State.Status,
	}
	if container.Image == "" {
		container.Image = d.Image
	}
	if container.State == "" {
		container.State = containerStateRunning // `docker ps -q` only lists running containers
	}
	container.StartedAt = parseDockerTime(d.State.StartedAt)
	container.ComposeProject = d.Config.Labels[labelComposeProject]
	container.ComposeWorkDir = d.Config.Labels[labelComposeWorkDir]

	for key, bindings := range d.NetworkSettings.Ports {
		containerPort, proto := splitContainerPort(key)
		if containerPort == 0 {
			continue
		}
		for _, binding := range bindings {
			hostPort, err := strconv.ParseUint(binding.HostPort, 10, 16)
			if err != nil || hostPort == 0 {
				continue // unpublished (null binding) or unparseable
			}
			container.Published = append(container.Published, PublishedPort{
				HostIP:        binding.HostIP,
				HostPort:      uint16(hostPort),
				ContainerPort: containerPort,
				Proto:         proto,
			})
		}
	}
	sort.Slice(container.Published, func(i, j int) bool {
		a, b := container.Published[i], container.Published[j]
		if a.HostPort != b.HostPort {
			return a.HostPort < b.HostPort
		}
		if a.ContainerPort != b.ContainerPort {
			return a.ContainerPort < b.ContainerPort
		}
		return a.Proto < b.Proto
	})
	return container
}

// splitContainerPort splits a docker port key such as "80/tcp" or "8080".
func splitContainerPort(key string) (port uint16, proto string) {
	proto = "tcp"
	number := key
	if i := strings.IndexByte(key, '/'); i >= 0 {
		number, proto = key[:i], key[i+1:]
	}
	value, err := strconv.ParseUint(number, 10, 16)
	if err != nil {
		return 0, proto
	}
	return uint16(value), proto
}

// parseDockerTime parses docker's RFC 3339Nano timestamps. Docker reports
// "0001-01-01T00:00:00Z" for never-started containers; that stays zero.
func parseDockerTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() < 1970 {
		return time.Time{}
	}
	return t
}

// DockerContainerStopper stops containers with `docker stop -t <sec> <id>`.
// The zero value is ready to use.
type DockerContainerStopper struct {
	// ExecutablePath pins the docker CLI (found like DockerContainerSource when empty).
	ExecutablePath string
	// Grace is how much extra time the CLI gets on top of the stop timeout
	// before the call is abandoned (default 10 s).
	Grace time.Duration
}

func NewDockerContainerStopper() *DockerContainerStopper {
	return &DockerContainerStopper{}
}

// StopContainer runs `docker stop -t <timeout> <id>`. It returns an error
// wrapping ErrContainerNotFound when no runtime knows the container, and one
// wrapping context.DeadlineExceeded when the call did not finish in time.
func (s *DockerContainerStopper) StopContainer(ctx context.Context, id string, timeout time.Duration) error {
	source := DockerContainerSource{ExecutablePath: s.ExecutablePath}
	candidates := source.candidates()
	if len(candidates) == 0 {
		return fmt.Errorf("docker stop %s: %w", id, ErrDockerCLINotFound)
	}
	grace := s.Grace
	if grace <= 0 {
		grace = DefaultContainerStopTimeout
	}
	seconds := int(math.Ceil(timeout.Seconds()))
	if seconds < 0 {
		seconds = 0
	}

	notFound := false
	var lastErr error
	for _, docker := range candidates {
		var stdout, stderr bytes.Buffer
		if ctx == nil {
			ctx = context.Background()
		}
		runCtx, cancel := context.WithTimeout(ctx, timeout+grace)
		cmd := exec.CommandContext(runCtx, docker, "stop", "-t", strconv.Itoa(seconds), id)
		cmd.Env = append(os.Environ(), "DOCKER_CLI_HINTS=false")
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		runErr := runCtx.Err()
		cancel()
		if runErr != nil && ctx.Err() == nil {
			return fmt.Errorf("docker stop %s: %w", id, context.DeadlineExceeded)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil {
			return nil
		}
		message := strings.TrimSpace(stderr.String())
		if strings.Contains(message, "No such container") || strings.Contains(message, "No such object") {
			notFound = true
			continue
		}
		if message == "" {
			message = err.Error()
		}
		lastErr = fmt.Errorf("docker stop %s: %s", id, message)
		// A daemon that is down is not an error about this container: try the
		// next runtime's CLI.
	}
	if notFound {
		return fmt.Errorf("docker stop %s: %w", id, ErrContainerNotFound)
	}
	return lastErr
}
