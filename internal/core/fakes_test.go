package core

// Test fakes mirroring TestFactory / TestProcessInspector / MutablePortSource /
// FakeHTTPProber / FakeTerminator from the Swift test suite.

import (
	"context"
	"sync"
	"time"
)

// recordSpec describes a ProcessRecord for tests. Zero fields take the same
// defaults as TestFactory.record in the Swift tests.
type recordSpec struct {
	pid, ppid   int
	uid         uint32
	comm        string
	exe         string
	cwd         string
	tty         uint32 // 0 = no controlling terminal
	args        []string
	start       uint64
	startMicros uint64
	children    []int
}

func (s recordSpec) build() *ProcessRecord {
	ppid := s.ppid
	if ppid == 0 {
		ppid = 1
	}
	uid := s.uid
	if uid == 0 {
		uid = 501
	}
	comm := s.comm
	if comm == "" {
		comm = "node"
	}
	exe := s.exe
	if exe == "" {
		exe = "/opt/homebrew/bin/node"
	}
	tty := s.tty
	if tty == 0 {
		tty = NoControllingTTY
	}
	start := s.start
	if start == 0 {
		start = 100
	}
	return &ProcessRecord{
		PID:              s.pid,
		PPID:             ppid,
		UID:              uid,
		Comm:             comm,
		ExecutablePath:   exe,
		WorkingDirectory: s.cwd,
		StartTime:        ProcessStartTime{Seconds: start, Microseconds: s.startMicros},
		ControllingTTY:   tty,
		Arguments:        s.args,
	}
}

// fakeProcessInspector is TestProcessInspector: records plus a children map.
type fakeProcessInspector struct {
	mu       sync.Mutex
	records  map[int]*ProcessRecord
	children map[int][]int
}

func newFakeInspector() *fakeProcessInspector {
	return &fakeProcessInspector{records: map[int]*ProcessRecord{}, children: map[int][]int{}}
}

func (f *fakeProcessInspector) add(spec recordSpec) {
	record := spec.build()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.records[record.PID] = record
	f.children[record.PID] = spec.children
}

func (f *fakeProcessInspector) remove(pid int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.records, pid)
}

func (f *fakeProcessInspector) Record(pid int) *ProcessRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	if record, ok := f.records[pid]; ok {
		copy := *record
		copy.Arguments = append([]string(nil), record.Arguments...)
		return &copy
	}
	return nil
}

func (f *fakeProcessInspector) Descendants(pid int) []int {
	f.mu.Lock()
	defer f.mu.Unlock()
	var result []int
	queue := append([]int(nil), f.children[pid]...)
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		result = append(result, next)
		queue = append(queue, f.children[next]...)
	}
	return result
}

// fakePortSource is MutablePortSource.
type fakePortSource struct {
	mu       sync.Mutex
	bindings []PortBinding
	err      error
	calls    int
	block    chan struct{} // when non-nil, each call waits for it to close
}

func (f *fakePortSource) ListeningPorts(ctx context.Context) ([]PortBinding, error) {
	f.mu.Lock()
	f.calls++
	bindings := append([]PortBinding(nil), f.bindings...)
	err, block := f.err, f.block
	f.mu.Unlock()
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return bindings, err
}

func (f *fakePortSource) set(bindings []PortBinding) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bindings = bindings
}

func (f *fakePortSource) setShouldFail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// fakeProber is FakeHTTPProber: outcomes keyed by port.
type fakeProber struct {
	outcomes map[uint16]ProbeInfo
}

func (f *fakeProber) Probe(_ context.Context, _ string, port uint16, _ time.Duration) ProbeInfo {
	if outcome, ok := f.outcomes[port]; ok {
		return outcome
	}
	return ProbeInfo{}
}

// responding builds a responding ProbeOutcome.responding.
func responding(scheme string, status int, isHTML bool, signature string) ProbeInfo {
	return ProbeInfo{Responded: true, Scheme: scheme, StatusCode: status, IsHTML: isHTML, signature: signature}
}

// timedOut builds ProbeOutcome.timeout.
func timedOut() ProbeInfo {
	return ProbeInfo{LatencyMs: -1, timedOut: true}
}

// fakeTerminator is FakeTerminator.
type fakeTerminator struct {
	mu           sync.Mutex
	alive        map[int]bool
	ignoringTerm map[int]bool
	terminated   []int
	forceKilled  []int
}

func newFakeTerminator(alive []int, ignoringTerm ...int) *fakeTerminator {
	f := &fakeTerminator{alive: map[int]bool{}, ignoringTerm: map[int]bool{}}
	for _, pid := range alive {
		f.alive[pid] = true
	}
	for _, pid := range ignoringTerm {
		f.ignoringTerm[pid] = true
	}
	return f
}

func (f *fakeTerminator) Terminate(pid int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terminated = append(f.terminated, pid)
	if !f.ignoringTerm[pid] {
		delete(f.alive, pid)
	}
}

func (f *fakeTerminator) ForceKill(pid int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forceKilled = append(f.forceKilled, pid)
	delete(f.alive, pid)
}

func (f *fakeTerminator) IsAlive(pid int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.alive[pid]
}

func (f *fakeTerminator) calls() (terminated []int, forceKilled []int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]int(nil), f.terminated...), append([]int(nil), f.forceKilled...)
}

// noSleep returns instantly, like StopTests.noSleep.
func noSleep(context.Context, time.Duration) error { return nil }

// fakeContainerSource lists canned containers.
type fakeContainerSource struct {
	mu         sync.Mutex
	containers []Container
	err        error
	calls      int
}

func (f *fakeContainerSource) Containers(context.Context) ([]Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return append([]Container(nil), f.containers...), f.err
}

// fakeContainerStopper records StopContainer calls.
type fakeContainerStopper struct {
	mu    sync.Mutex
	calls []containerStopCall
	err   error
	hook  func(id string) error
}

type containerStopCall struct {
	id      string
	timeout time.Duration
}

func (f *fakeContainerStopper) StopContainer(_ context.Context, id string, timeout time.Duration) error {
	f.mu.Lock()
	f.calls = append(f.calls, containerStopCall{id: id, timeout: timeout})
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		return hook(id)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err
}

func (f *fakeContainerStopper) stopCalls() []containerStopCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]containerStopCall(nil), f.calls...)
}

// fakeClock is a manually advanced replacement for time.Now that is safe for
// concurrent use by the monitor goroutines.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newFakeClock(t time.Time) *fakeClock { return &fakeClock{t: t} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}
