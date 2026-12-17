// Package core is the Go port of PloomiCore: it scans the machine's listening
// TCP ports, classifies the owning processes into projects, probes them over
// HTTP and publishes immutable Snapshots.
//
// It is a behaviour-faithful port of the Swift package (Models.swift,
// Monitor.swift, ...). Snapshots handed out by the Monitor are read-only:
// callers get their own copy and must not rely on being able to mutate shared
// state.
package core

import (
	"fmt"
	"net/url"
	"time"
)

// ProcessStartTime identifies one instance of a process: the start time the
// kernel reports for it. It is what makes a ServiceID stable across pid reuse.
type ProcessStartTime struct {
	Seconds      uint64
	Microseconds uint64
}

// Time returns the start time as a wall-clock instant.
func (t ProcessStartTime) Time() time.Time {
	return time.Unix(int64(t.Seconds), int64(t.Microseconds)*1000)
}

// PortBinding is one listening socket as reported by lsof.
type PortBinding struct {
	PID  int
	Port uint16
	// Address is the raw lsof address part, e.g. "*", "127.0.0.1", "[::1]".
	Address string
}

// Host returns the host name to use when building a URL for the binding.
func (b PortBinding) Host() string {
	a := trimWhitespace(b.Address)
	switch a {
	case "", "*", "0.0.0.0", "::", "[::]", "0:0:0:0:0:0:0:0":
		return "localhost"
	}
	if len(a) > 0 && a[0] == '[' {
		return a
	}
	for i := 0; i < len(a); i++ {
		if a[i] == ':' {
			return "[" + a + "]"
		}
	}
	return a
}

// ServiceID identifies one service instance: the process, the port and the
// process start time. It is comparable and usable as a map key.
type ServiceID struct {
	PID       int
	Port      uint16
	StartTime ProcessStartTime
}

// String returns the stable key used by the frontend,
// e.g. "4821-5173-1734300123.123456".
func (id ServiceID) String() string {
	return fmt.Sprintf("%d-%d-%d.%06d", id.PID, id.Port, id.StartTime.Seconds, id.StartTime.Microseconds)
}

// OwnershipKind says who a service belongs to.
type OwnershipKind string

const (
	// OwnershipAI: started inside an AI coding session.
	OwnershipAI OwnershipKind = "ai"
	// OwnershipTerminal: started from an interactive terminal.
	OwnershipTerminal OwnershipKind = "terminal"
	// OwnershipOrphan: the parent is launchd (pid 1), e.g. a leftover of a closed terminal.
	OwnershipOrphan OwnershipKind = "orphan"
	// OwnershipBackground: anything else (IDE, launchd service, ...).
	OwnershipBackground OwnershipKind = "background"
	// OwnershipDocker: the listener belongs to a running Docker container.
	OwnershipDocker OwnershipKind = "docker"
)

// Ownership is the resolved owner of a service.
type Ownership struct {
	Kind  OwnershipKind
	Agent string // set when Kind == OwnershipAI
}

// DisplayName returns the Chinese display name used by the Swift app.
func (o Ownership) DisplayName() string {
	switch o.Kind {
	case OwnershipAI:
		return "AI 会话"
	case OwnershipTerminal:
		return "终端"
	case OwnershipOrphan:
		return "孤儿"
	case OwnershipBackground:
		return "后台进程"
	case OwnershipDocker:
		return "Docker 容器"
	}
	return string(o.Kind)
}

// Status is the health of a service as derived from its last HTTP probe.
type Status string

const (
	StatusStarting Status = "starting"
	StatusNormal   Status = "normal"
	StatusAbnormal Status = "abnormal"
)

// DisplayName returns the Chinese display name used by the Swift app.
func (s Status) DisplayName() string {
	switch s {
	case StatusStarting:
		return "启动中"
	case StatusNormal:
		return "正常"
	case StatusAbnormal:
		return "异常"
	}
	return string(s)
}

// ProbeInfo is the outcome of one HTTP probe of a service. When Responded is
// false, LatencyMs is -1 if the probe timed out and otherwise the time (>= 0)
// it took to be refused.
type ProbeInfo struct {
	Responded   bool
	Scheme      string // scheme that actually answered, e.g. "http" or "https"
	StatusCode  int
	ContentType string
	LatencyMs   int
	IsHTML      bool

	// signature is the lower-cased "Content-Type\n<body prefix>" text used to
	// recognise frameworks from the response (Swift: ProbeOutcome.responding's
	// signature). It is unexported so it never reaches the frontend.
	signature string
	// timedOut marks a failed probe whose last attempt timed out (Swift's
	// .timeout) rather than being refused/unreachable (.unreachable).
	timedOut bool
}

// Container is a running Docker container together with its port mappings.
type Container struct {
	ID    string
	Name  string
	Image string
	State string
	// ComposeProject and ComposeWorkDir come from the labels
	// com.docker.compose.project / com.docker.compose.project.working_dir
	// and are empty when absent.
	ComposeProject string
	ComposeWorkDir string
	StartedAt      time.Time
	Published      []PublishedPort
}

// PublishedPort is one published port mapping of a container.
type PublishedPort struct {
	HostIP        string
	HostPort      uint16
	ContainerPort uint16
	Proto         string
}

// Service is one listening port of a process (or of a Docker container).
type Service struct {
	ID               ServiceID
	Port             uint16
	Host             string
	Scheme           string
	PID              int
	ExecutableName   string
	ExecutablePath   string
	WorkingDirectory string
	// ProjectRoot is nil for unclassified services.
	ProjectRoot       *string
	RelativeDirectory string
	Framework         *string
	Label             string
	// Runtime is the canonical runtime key: "node", "bun", "deno", "python",
	// "ruby", "php", "java", "go", "docker"; "" when unknown.
	Runtime   string
	Ownership Ownership
	Status    Status
	IsHTML    bool
	IsPrimary bool
	// Arguments is the process argv; nil/empty for Docker services.
	Arguments []string
	// StartTime is the start time of the listening process (the same value
	// as ID.StartTime, mirrored as a field like Swift's service.startTime).
	// For Docker services it is the runtime helper's start time.
	StartTime ProcessStartTime
	// StartedAt is when the process (or, for Docker, the container) started.
	StartedAt time.Time
	Probe     ProbeInfo
	// Container is non-nil only for Docker services.
	Container *Container
}

// URL returns the address to open in a browser for the service.
func (s Service) URL() string {
	raw := fmt.Sprintf("%s://%s:%d/", s.Scheme, s.Host, s.Port)
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return raw
	}
	return fmt.Sprintf("http://localhost:%d/", s.Port)
}

// IsUnclassified reports whether the service has no project root.
func (s Service) IsUnclassified() bool { return s.ProjectRoot == nil }

// IsDocker reports whether the service is a published Docker container port.
func (s Service) IsDocker() bool { return s.Container != nil }

// Project is a group of services sharing one project root.
type Project struct {
	Root        string
	Name        string
	DisplayName string
	Services    []Service
	// PrimaryServiceID is nil when the project has no services.
	PrimaryServiceID *ServiceID
	// LastOpenedAt is nil when the project was never opened from Ploomi.
	LastOpenedAt *time.Time
}

// PrimaryService returns the project's primary entry service, if any.
func (p Project) PrimaryService() (Service, bool) {
	if p.PrimaryServiceID == nil {
		return Service{}, false
	}
	for _, s := range p.Services {
		if s.ID == *p.PrimaryServiceID {
			return s, true
		}
	}
	return Service{}, false
}

// ScanState tells whether the last scan succeeded.
type ScanState struct {
	Failed  bool
	Message string
	// Since is when the current run of failures began (zero when Failed is false).
	Since time.Time
}

// Snapshot is an immutable view of all visible services.
type Snapshot struct {
	Projects []Project
	// Unclassified holds services with ProjectRoot == nil. Docker services
	// whose compose project directory cannot be resolved land here too
	// (Container != nil / Runtime == "docker").
	Unclassified []Service
	ScanState    ScanState
	GeneratedAt  time.Time
}

// EmptySnapshot returns the snapshot published before the first scan.
func EmptySnapshot(now time.Time) Snapshot {
	return Snapshot{
		Projects:     []Project{},
		Unclassified: []Service{},
		ScanState:    ScanState{},
		GeneratedAt:  now,
	}
}

// VisibleServiceCount returns the number of services shown in the panel.
func (s Snapshot) VisibleServiceCount() int {
	n := len(s.Unclassified)
	for i := range s.Projects {
		n += len(s.Projects[i].Services)
	}
	return n
}

// clone returns a deep copy so callers cannot mutate published state.
func (s Snapshot) clone() Snapshot {
	out := Snapshot{
		Projects:     make([]Project, len(s.Projects)),
		Unclassified: make([]Service, len(s.Unclassified)),
		ScanState:    s.ScanState,
		GeneratedAt:  s.GeneratedAt,
	}
	for i := range s.Projects {
		out.Projects[i] = s.Projects[i].clone()
	}
	for i := range s.Unclassified {
		out.Unclassified[i] = s.Unclassified[i].clone()
	}
	return out
}

func (p Project) clone() Project {
	out := p
	out.Services = make([]Service, len(p.Services))
	for i := range p.Services {
		out.Services[i] = p.Services[i].clone()
	}
	if p.PrimaryServiceID != nil {
		id := *p.PrimaryServiceID
		out.PrimaryServiceID = &id
	}
	if p.LastOpenedAt != nil {
		t := *p.LastOpenedAt
		out.LastOpenedAt = &t
	}
	return out
}

func (s Service) clone() Service {
	out := s
	out.ProjectRoot = cloneString(s.ProjectRoot)
	out.Framework = cloneString(s.Framework)
	if s.Arguments != nil {
		out.Arguments = append([]string(nil), s.Arguments...)
	}
	if s.Container != nil {
		c := *s.Container
		c.Published = append([]PublishedPort(nil), s.Container.Published...)
		out.Container = &c
	}
	return out
}

func cloneString(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}
