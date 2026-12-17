package core

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

// Scan / probe scheduling intervals (Swift defaults).
const (
	DefaultScanIntervalOpen    = 2 * time.Second
	DefaultScanIntervalClosed  = 5 * time.Second
	DefaultProbeIntervalOpen   = 5 * time.Second
	DefaultProbeIntervalClosed = 30 * time.Second

	// hiddenProbeInterval is how often a hidden (never responding) service is re-probed.
	hiddenProbeInterval = 10 * time.Second
	// startingHideAfter is how long a service that never responded stays visible.
	startingHideAfter = 20 * time.Second
	// probeTimeout is the per-attempt HTTP probe timeout.
	probeTimeout = 1500 * time.Millisecond
	// defaultOnceProbeWait bounds the probe wait of RunOnce (Swift runOnce(probeWait: 3.5)).
	defaultOnceProbeWait = 3500 * time.Millisecond
	// oncePollInterval is how often RunOnce checks for finished probes (Swift: 50 ms).
	oncePollInterval = 20 * time.Millisecond
	// containerStopTimeout is how long a container gets to stop gracefully.
	containerStopTimeout = DefaultContainerStopTimeout
)

// MonitorDeps wires the Monitor. Nil fields fall back to the real
// implementations and zero durations to the Swift defaults.
type MonitorDeps struct {
	Ports               ListeningPortSource
	Processes           ProcessInspecting
	Probe               HTTPProbing
	Rules               ClassifierRules
	Config              *ConfigStore
	Terminator          ProcessTerminating
	Containers          ContainerSourcer
	ContainerStopper    ContainerStopper
	ScanIntervalOpen    time.Duration // default 2s
	ScanIntervalClosed  time.Duration // default 5s
	ProbeIntervalOpen   time.Duration // default 5s
	ProbeIntervalClosed time.Duration // default 30s
	// Now replaces the clock (tests). Default time.Now.
	Now func() time.Time
	// Home is the user's home directory ("" = look it up).
	Home string
}

// serviceState is what the monitor tracks for one service between scans.
type serviceState struct {
	service          Service
	record           *ProcessRecord // nil for Docker services without a readable listener record
	container        *Container     // non-nil for Docker services
	firstSeenAt      time.Time
	lastProbeAt      *time.Time
	lastOutcome      *ProbeInfo
	hasEverResponded bool
	probeInFlight    bool
	hidden           bool
}

type cachedRoot struct {
	root         string
	unclassified bool
}

// Monitor schedules scans and probes and publishes immutable Snapshots. All
// state is guarded by a mutex; probes run on their own goroutines.
type Monitor struct {
	ports               ListeningPortSource
	processes           ProcessInspecting
	prober              HTTPProbing
	configStore         *ConfigStore
	rules               ClassifierRules
	classifier          Classifier
	projectResolver     ProjectResolver
	labeler             Labeler
	primaryResolver     PrimaryEntryResolver
	stopper             *ServiceStopper
	containers          ContainerSourcer
	containerStopper    ContainerStopper
	now                 func() time.Time
	scanIntervalOpen    time.Duration
	scanIntervalClosed  time.Duration
	probeIntervalOpen   time.Duration
	probeIntervalClosed time.Duration
	// probeWait bounds the probe wait of RunOnce (tests shorten it).
	probeWait time.Duration

	mu                 sync.Mutex
	states             map[ServiceID]*serviceState
	projectRootCache   map[string]cachedRoot
	probeTasks         map[ServiceID]context.CancelFunc
	lastSnapshot       Snapshot
	failedSince        *time.Time
	lastFailureMessage string
	currentConfig      Config
	panelOpen          bool
	isScanning         bool
	pendingScan        bool
	stopping           map[ServiceID]bool
	stopErrors         map[ServiceID]error
	running            bool
	loopDone           chan struct{}
	wake               chan struct{}
	subscribers        map[int]func(Snapshot)
	nextSubscriberID   int

	// notifyMu serializes subscriber callbacks.
	notifyMu sync.Mutex
}

// NewMonitor builds a monitor. See MonitorDeps for the defaults.
func NewMonitor(deps MonitorDeps) *Monitor {
	rules := deps.Rules
	if rules.isZero() {
		if loaded, err := LoadDefaultRules(); err == nil {
			rules = loaded
		} else {
			rules = BuiltInDefaultRules()
		}
	}
	configStore := deps.Config
	if configStore == nil {
		configStore, _ = OpenConfigStore(DefaultConfigPath())
	}
	ports := deps.Ports
	if ports == nil {
		ports = NewLsofPortSource()
	}
	processes := deps.Processes
	if processes == nil {
		processes = NewNativeProcessInspector()
	}
	prober := deps.Probe
	if prober == nil {
		prober = NewHTTPProber()
	}
	terminator := deps.Terminator
	if terminator == nil {
		terminator = NewSystemProcessTerminator()
	}
	containers := deps.Containers
	if containers == nil {
		containers = NewDockerContainerSource()
	}
	containerStopper := deps.ContainerStopper
	if containerStopper == nil {
		containerStopper = NewDockerContainerStopper()
	}
	home := deps.Home
	if home == "" {
		home = homeDirectory()
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}

	m := &Monitor{
		ports:               ports,
		processes:           processes,
		prober:              prober,
		configStore:         configStore,
		rules:               rules,
		classifier:          NewClassifier(rules, home),
		projectResolver:     NewProjectResolver(rules, home),
		labeler:             NewLabeler(rules),
		primaryResolver:     NewPrimaryEntryResolver(rules),
		stopper:             NewServiceStopper(processes, terminator),
		containers:          containers,
		containerStopper:    containerStopper,
		now:                 now,
		scanIntervalOpen:    durationOr(deps.ScanIntervalOpen, DefaultScanIntervalOpen),
		scanIntervalClosed:  durationOr(deps.ScanIntervalClosed, DefaultScanIntervalClosed),
		probeIntervalOpen:   durationOr(deps.ProbeIntervalOpen, DefaultProbeIntervalOpen),
		probeIntervalClosed: durationOr(deps.ProbeIntervalClosed, DefaultProbeIntervalClosed),
		probeWait:           defaultOnceProbeWait,

		states:           map[ServiceID]*serviceState{},
		projectRootCache: map[string]cachedRoot{},
		probeTasks:       map[ServiceID]context.CancelFunc{},
		lastSnapshot:     EmptySnapshot(now()),
		currentConfig:    configStore.Current(),
		stopping:         map[ServiceID]bool{},
		stopErrors:       map[ServiceID]error{},
		wake:             make(chan struct{}, 1),
		subscribers:      map[int]func(Snapshot){},
	}
	return m
}

func durationOr(value, fallback time.Duration) time.Duration {
	if value > 0 {
		return value
	}
	return fallback
}

// ---------------------------------------------------------------------------
// Public interface

// Run scans immediately and then every scan interval (2 s while the panel is
// open, 5 s otherwise) until ctx is done. It blocks. Calling Run again while
// it is running blocks until the first loop ends or ctx is done.
func (m *Monitor) Run(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	if m.running {
		done := m.loopDone
		m.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-done:
		}
		return
	}
	m.running = true
	m.loopDone = make(chan struct{})
	done := m.loopDone
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		m.running = false
		// Cancel in-flight probes; their results are discarded and the
		// services are probed again right away next time.
		for id, cancel := range m.probeTasks {
			cancel()
			delete(m.probeTasks, id)
			if state := m.states[id]; state != nil {
				state.probeInFlight = false
				state.lastProbeAt = nil
			}
		}
		close(done)
		m.mu.Unlock()
	}()

	for {
		m.tick(ctx)
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		interval := m.currentScanIntervalLocked()
		m.mu.Unlock()
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-m.wake: // panel toggled, refresh requested or a stop finished: rescan now
			timer.Stop()
		case <-timer.C:
		}
	}
}

// Current returns the latest snapshot (a private copy; safe to mutate).
func (m *Monitor) Current() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastSnapshot.clone()
}

// Subscribe registers fn for every new snapshot. Callbacks are serialized
// (never concurrent with each other) and run on the goroutine that produced
// the snapshot; they must not block for long and must not call Subscribe,
// RunOnce or StopServices. The new subscriber is first handed the current
// snapshot (best effort: skipped when a notification is already in flight).
// The returned function unsubscribes and is idempotent.
func (m *Monitor) Subscribe(fn func(Snapshot)) (unsubscribe func()) {
	m.mu.Lock()
	id := m.nextSubscriberID
	m.nextSubscriberID++
	m.subscribers[id] = fn
	m.mu.Unlock()

	if m.notifyMu.TryLock() {
		current := m.Current()
		fn(current)
		m.notifyMu.Unlock()
	}

	return func() {
		m.mu.Lock()
		delete(m.subscribers, id)
		m.mu.Unlock()
	}
}

// SetPanelOpen switches between the open-panel and closed-panel cadence and
// triggers an immediate rescan when the value changes.
func (m *Monitor) SetPanelOpen(open bool) {
	m.mu.Lock()
	changed := m.panelOpen != open
	m.panelOpen = open
	running := m.running
	m.mu.Unlock()
	if changed && running {
		m.requestWake()
	}
}

// RefreshNow rescans as soon as possible. While Run is active it only nudges
// the loop; otherwise the scan runs synchronously before returning.
func (m *Monitor) RefreshNow() {
	m.mu.Lock()
	running := m.running
	m.mu.Unlock()
	if running {
		m.requestWake()
		return
	}
	m.tick(context.Background())
}

// RunOnce performs one scan and then waits (at most ~3.5 s) for the probes
// it launched to finish. It is what the CLI and tests use. A scan failure is
// not an error: it is reported through Snapshot.ScanState.
func (m *Monitor) RunOnce(ctx context.Context) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.tick(ctx)

	deadline := time.Now().Add(m.probeWait)
	for {
		m.mu.Lock()
		scanning, pending := m.isScanning, len(m.probeTasks)
		m.mu.Unlock()
		if (!scanning && pending == 0) || (!time.Now().Before(deadline)) || ctx.Err() != nil {
			break
		}
		timer := time.NewTimer(oncePollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if err := ctx.Err(); err != nil {
		return m.Current(), err
	}
	return m.Current(), nil
}

// Stopping returns the ids whose stop is in flight.
func (m *Monitor) Stopping() map[ServiceID]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[ServiceID]bool, len(m.stopping))
	for id := range m.stopping {
		out[id] = true
	}
	return out
}

// StopError returns the error behind StopOutcomeFailed (and, when set, the
// cause of a timeout) of the last StopServices call for the id, or nil.
func (m *Monitor) StopError(id ServiceID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopErrors[id]
}

// StopServices stops the given services. A process listening on several ports
// is stopped once, and a Docker container backing several services is
// stopped once. Native services follow ServiceStopper semantics (identity
// check, SIGTERM to the pid and its descendants, SIGKILL after the grace
// period); Docker services are stopped with the ContainerStopper and their
// listener process is never signalled. Unknown ids yield StopOutcomeNotFound.
// A rescan follows when the loop is running, or runs synchronously otherwise.
func (m *Monitor) StopServices(ctx context.Context, ids []ServiceID) map[ServiceID]StopOutcome {
	if ctx == nil {
		ctx = context.Background()
	}
	results := make(map[ServiceID]StopOutcome, len(ids))

	m.mu.Lock()
	for _, id := range ids {
		m.stopping[id] = true
		delete(m.stopErrors, id)
	}
	services := make(map[ServiceID]Service, len(ids))
	for _, id := range ids {
		if state := m.states[id]; state != nil {
			services[id] = state.service
		}
	}
	running := m.running
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		for _, id := range ids {
			delete(m.stopping, id)
		}
		m.mu.Unlock()
	}()

	type processKey struct {
		pid       int
		startTime ProcessStartTime
	}
	byProcess := map[processKey]StopOutcome{}
	byContainer := map[string]StopOutcome{}

	for _, id := range ids {
		service, known := services[id]
		if !known {
			// The service is not in the latest scan: it exited or changed.
			// Nothing is signalled, which also protects Docker's helper process.
			results[id] = StopOutcomeNotFound
			continue
		}
		if service.Container != nil {
			if outcome, done := byContainer[service.Container.ID]; done {
				results[id] = outcome
				continue
			}
			outcome, err := m.stopContainer(ctx, service.Container.ID)
			byContainer[service.Container.ID] = outcome
			results[id] = outcome
			if err != nil {
				m.mu.Lock()
				m.stopErrors[id] = err
				m.mu.Unlock()
			}
			continue
		}
		key := processKey{pid: service.PID, startTime: service.ID.StartTime}
		if outcome, done := byProcess[key]; done {
			results[id] = outcome
			continue
		}
		outcome := m.stopper.Stop(ctx, service.PID, service.ID.StartTime)
		byProcess[key] = outcome
		results[id] = outcome
	}

	if ctx.Err() == nil {
		if running {
			m.requestWake()
		} else {
			m.tick(ctx)
		}
	}
	return results
}

// stopContainer stops one container and classifies the result.
func (m *Monitor) stopContainer(ctx context.Context, containerID string) (StopOutcome, error) {
	stopCtx, cancel := context.WithTimeout(ctx, containerStopTimeout+DefaultContainerStopTimeout)
	defer cancel()
	err := m.containerStopper.StopContainer(stopCtx, containerID, containerStopTimeout)
	switch {
	case err == nil:
		return StopOutcomeStopped, nil
	case errors.Is(err, ErrContainerNotFound):
		return StopOutcomeNotFound, err
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		return StopOutcomeTimeout, err
	default:
		return StopOutcomeFailed, err
	}
}

// ---------------------------------------------------------------------------
// Scan scheduling

func (m *Monitor) requestWake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Monitor) currentScanIntervalLocked() time.Duration {
	if m.panelOpen {
		return m.scanIntervalOpen
	}
	return m.scanIntervalClosed
}

// tick runs a scan; when a scan is already in progress it asks that scan to
// run once more and returns.
func (m *Monitor) tick(ctx context.Context) {
	m.mu.Lock()
	if m.isScanning {
		m.pendingScan = true
		m.mu.Unlock()
		return
	}
	m.isScanning = true
	m.mu.Unlock()

	for {
		m.mu.Lock()
		m.pendingScan = false
		m.mu.Unlock()

		m.performScan(ctx)

		m.mu.Lock()
		again := m.pendingScan
		if !again {
			m.isScanning = false
		}
		m.mu.Unlock()
		if !again {
			return
		}
	}
}

// ---------------------------------------------------------------------------
// One scan

// pidFacts is the per-process classification shared by all ports of a pid.
type pidFacts struct {
	exeName           string
	cwd               string
	projectRoot       *string
	relativeDirectory string
	ownership         Ownership
	// runtime is the runtime key: from the executable name, else from the
	// binary itself (a compiled Go program is still a Go service).
	runtime string
}

// candidate is a service found by the scan, before state is carried over.
type candidate struct {
	service   Service
	record    *ProcessRecord
	container *Container
	facts     pidFacts
}

func (m *Monitor) performScan(ctx context.Context) {
	now := m.now()
	config := m.configStore.Current()

	bindings, err := m.ports.ListeningPorts(ctx)

	m.mu.Lock()
	m.currentConfig = config
	if err != nil {
		// Like a successful scan, a failure is published: the UI keeps the
		// previous list and shows the error.
		snapshot := m.handleScanFailureLocked(err, now)
		m.mu.Unlock()
		m.notify(snapshot)
		return
	}
	m.failedSince = nil
	m.lastFailureMessage = ""
	m.mu.Unlock()

	portsByPID := map[int][]PortBinding{}
	pidOrder := []int{}
	for _, binding := range bindings {
		if _, seen := portsByPID[binding.PID]; !seen {
			pidOrder = append(pidOrder, binding.PID)
		}
		portsByPID[binding.PID] = append(portsByPID[binding.PID], binding)
	}
	records := loadRecords(m.processes, pidOrder)

	// Docker containers: attribute listeners by published port. Errors are
	// not fatal; an unreachable runtime simply yields no containers.
	containers, _ := m.containers.Containers(ctx)
	index := indexPublishedPorts(containers)

	resolver := OwnershipResolver{Processes: m.processes, Rules: m.rules, ExtraAgentNames: config.AIAgentProcessNames}
	var candidates []candidate
	for _, pid := range pidOrder {
		record := records[pid]
		facts, nativeAllowed := m.classifyPID(pid, record, config, resolver)
		for _, binding := range portsByPID[pid] {
			if container := index.match(binding); container != nil {
				if c, ok := m.dockerCandidate(pid, binding, record, container, config); ok {
					candidates = append(candidates, c)
				}
				continue
			}
			// Not a container port (or no container publishes it): normal classification.
			if !nativeAllowed {
				continue
			}
			candidates = append(candidates, m.nativeCandidate(pid, binding, record, facts))
		}
	}

	m.mu.Lock()
	newStates := make(map[ServiceID]*serviceState, len(candidates))
	for _, c := range candidates {
		newStates[c.service.ID] = m.mergeStateLocked(c, now)
	}
	for id := range m.probeTasks {
		if _, kept := newStates[id]; !kept {
			m.cancelProbeLocked(id)
		}
	}
	m.states = newStates
	snapshot := m.buildSnapshotLocked(config, now)
	m.lastSnapshot = snapshot
	m.scheduleProbesLocked(now)
	m.mu.Unlock()

	m.notify(snapshot)
}

// classifyPID runs the per-process gates of the native path.
func (m *Monitor) classifyPID(pid int, record *ProcessRecord, config Config, resolver OwnershipResolver) (pidFacts, bool) {
	if record == nil || m.classifier.IsExcludedProcess(record) {
		return pidFacts{}, false
	}
	exeName := record.ExecutableName()
	if m.classifier.IsKnownNonWebProcess(exeName) {
		return pidFacts{}, false
	}
	cwd := StandardizedPath(record.WorkingDirectory)
	projectRoot := m.projectRootFor(cwd, config)
	if projectRoot != nil && config.IsIgnoredProject(*projectRoot) {
		return pidFacts{}, false
	}
	if config.IsIgnored(cwd, exeName) {
		return pidFacts{}, false
	}
	runtime := m.labeler.RuntimeKey(exeName)
	if runtime == "" {
		runtime = CompiledRuntime(record.ExecutablePath)
	}
	facts := pidFacts{
		exeName:     exeName,
		cwd:         cwd,
		projectRoot: projectRoot,
		ownership:   resolver.Ownership(pid),
		runtime:     runtime,
	}
	if projectRoot != nil {
		facts.relativeDirectory = m.projectResolver.RelativeDirectory(cwd, *projectRoot)
	}
	return facts, true
}

// nativeCandidate builds the service of a native listener.
func (m *Monitor) nativeCandidate(pid int, binding PortBinding, record *ProcessRecord, facts pidFacts) candidate {
	return candidate{
		record: record,
		facts:  facts,
		service: Service{
			ID:                ServiceID{PID: pid, Port: binding.Port, StartTime: record.StartTime},
			Port:              binding.Port,
			Host:              binding.Host(),
			Scheme:            "http",
			PID:               pid,
			ExecutableName:    facts.exeName,
			ExecutablePath:    record.ExecutablePath,
			WorkingDirectory:  facts.cwd,
			ProjectRoot:       facts.projectRoot,
			RelativeDirectory: facts.relativeDirectory,
			Runtime:           facts.runtime,
			Ownership:         facts.ownership,
			Status:            StatusStarting,
			Arguments:         record.Arguments,
			StartTime:         record.StartTime,
			StartedAt:         record.StartTime.Time(),
		},
	}
}

// dockerCandidate builds the service of a listener attributed to a running
// container. It is exempt from the excluded-process gate: the listener
// belongs to the runtime's helper, which lives under /Applications.
func (m *Monitor) dockerCandidate(pid int, binding PortBinding, record *ProcessRecord, container *Container, config Config) (candidate, bool) {
	if config.IsIgnoredContainer(container.Name) {
		return candidate{}, false
	}
	var exeName, cwd string
	if record != nil {
		exeName = record.ExecutableName()
		cwd = StandardizedPath(record.WorkingDirectory)
	}
	projectRoot, relativeDirectory := m.containerProjectRoot(container.ComposeWorkDir, config)
	if projectRoot != nil && config.IsIgnoredProject(*projectRoot) {
		return candidate{}, false
	}
	if record != nil && config.IsIgnored(cwd, exeName) {
		return candidate{}, false
	}

	var startTime ProcessStartTime
	var exePath string
	if record != nil {
		startTime = record.StartTime
		exePath = record.ExecutablePath
	}
	return candidate{
		record:    record,
		container: container,
		service: Service{
			ID:                ServiceID{PID: pid, Port: binding.Port, StartTime: startTime},
			Port:              binding.Port,
			Host:              binding.Host(),
			Scheme:            "http",
			PID:               pid,
			ExecutableName:    exeName,
			ExecutablePath:    exePath,
			WorkingDirectory:  cwd,
			ProjectRoot:       projectRoot,
			RelativeDirectory: relativeDirectory,
			Label:             container.Name,
			Runtime:           "docker",
			Ownership:         Ownership{Kind: OwnershipDocker},
			Status:            StatusNormal,
			StartTime:         startTime,
			StartedAt:         container.StartedAt,
			Container:         container,
		},
	}, true
}

// containerProjectRoot returns the project root of a container: the compose
// working directory when it exists on disk (resolved to its git root or
// marker directory so the stack groups with the rest of its project), else
// nil (unclassified).
func (m *Monitor) containerProjectRoot(composeWorkDir string, config Config) (*string, string) {
	if composeWorkDir == "" {
		return nil, ""
	}
	info, err := os.Stat(composeWorkDir)
	if err != nil || !info.IsDir() {
		return nil, ""
	}
	root := m.projectRootFor(composeWorkDir, config)
	if root == nil {
		// Excluded as a root for native services (e.g. /tmp/stack), but it is
		// where the stack lives: group the containers there anyway.
		literal := StandardizedPath(composeWorkDir)
		root = &literal
	}
	return root, m.projectResolver.RelativeDirectory(composeWorkDir, *root)
}

// projectRootFor resolves the root of a working directory: manual assignment,
// then the per-directory cache, then the resolver.
func (m *Monitor) projectRootFor(cwd string, config Config) *string {
	if manual := config.ManualProjectRoot(cwd); manual != nil {
		return manual
	}
	m.mu.Lock()
	cached, ok := m.projectRootCache[cwd]
	m.mu.Unlock()
	if ok {
		if cached.unclassified {
			return nil
		}
		root := cached.root
		return &root
	}
	resolved := m.projectResolver.Resolve(cwd, nil)
	m.mu.Lock()
	if resolved == nil {
		m.projectRootCache[cwd] = cachedRoot{unclassified: true}
	} else {
		m.projectRootCache[cwd] = cachedRoot{root: *resolved}
	}
	m.mu.Unlock()
	return resolved
}

// mergeStateLocked finalises a candidate, carrying probe memory over from the
// previous state of the same service id.
func (m *Monitor) mergeStateLocked(c candidate, now time.Time) *serviceState {
	id := c.service.ID
	existing := m.states[id]
	state := &serviceState{firstSeenAt: now, record: c.record, container: c.container}
	if c.container != nil {
		// Only keep probe memory while it is the very same container instance.
		if existing != nil && existing.container != nil &&
			existing.container.ID == c.container.ID && existing.service.StartedAt.Equal(c.container.StartedAt) {
			state.firstSeenAt = existing.firstSeenAt
			state.lastProbeAt = existing.lastProbeAt
			state.lastOutcome = existing.lastOutcome
			state.hasEverResponded = existing.hasEverResponded
			state.probeInFlight = existing.probeInFlight
		}
		state.hidden = false
		state.service = c.service
		state.service.Framework = m.labeler.DetectFramework(nil, state.lastOutcome)
		if outcome := state.lastOutcome; outcome != nil {
			state.service.Probe = *outcome
			if outcome.Responded {
				state.service.Scheme = outcome.Scheme
				state.service.IsHTML = outcome.IsHTML
				state.hasEverResponded = true
			}
		}
		return state
	}

	if existing != nil {
		state.firstSeenAt = existing.firstSeenAt
		state.lastProbeAt = existing.lastProbeAt
		state.lastOutcome = existing.lastOutcome
		state.hasEverResponded = existing.hasEverResponded
		state.probeInFlight = existing.probeInFlight
	}

	service := c.service
	framework := m.labeler.DetectFramework(c.record, state.lastOutcome)
	service.Framework = framework
	service.Label = m.labeler.Label(c.facts.relativeDirectory, c.facts.exeName, framework)

	hadResponded := state.hasEverResponded
	switch outcome := state.lastOutcome; {
	case outcome == nil:
		service.Status = StatusStarting
	case outcome.Responded:
		service.Scheme = outcome.Scheme
		service.IsHTML = outcome.IsHTML
		service.Probe = *outcome
		service.Status = statusForCode(outcome.StatusCode)
		state.hasEverResponded = true
	default:
		service.Probe = *outcome
		if hadResponded {
			service.Status = StatusAbnormal
		} else {
			service.Status = StatusStarting
		}
	}
	state.hidden = !state.hasEverResponded && now.Sub(state.firstSeenAt) >= startingHideAfter
	state.service = service
	return state
}

// statusForCode maps an HTTP status to a service status.
func statusForCode(code int) Status {
	if code >= 500 {
		return StatusAbnormal
	}
	return StatusNormal
}

func loadRecords(inspector ProcessInspecting, pids []int) map[int]*ProcessRecord {
	records := make(map[int]*ProcessRecord, len(pids))
	for _, pid := range pids {
		if record := inspector.Record(pid); record != nil {
			records[pid] = record
		}
	}
	return records
}

func (m *Monitor) handleScanFailureLocked(err error, now time.Time) Snapshot {
	if m.failedSince == nil {
		since := now
		m.failedSince = &since
	}
	m.lastFailureMessage = err.Error()
	previous := m.lastSnapshot
	snapshot := Snapshot{
		// Keep the list of the last successful scan.
		Projects:     previous.Projects,
		Unclassified: previous.Unclassified,
		ScanState: ScanState{
			Failed:  true,
			Message: m.lastFailureMessage,
			Since:   *m.failedSince,
		},
		GeneratedAt: now,
	}
	m.lastSnapshot = snapshot
	return snapshot
}

// ---------------------------------------------------------------------------
// Snapshot

func (m *Monitor) buildSnapshotLocked(config Config, now time.Time) Snapshot {
	grouped := map[string][]Service{}
	var unclassified []Service
	for _, state := range m.states {
		if state.hidden {
			continue
		}
		service := state.service
		if service.ProjectRoot != nil {
			grouped[*service.ProjectRoot] = append(grouped[*service.ProjectRoot], service)
		} else {
			unclassified = append(unclassified, service)
		}
	}

	projects := make([]Project, 0, len(grouped))
	for root, services := range grouped {
		override := config.PrimaryOverrideForProjectRoot(root)
		primaryID := m.primaryResolver.PrimaryServiceID(services, override)

		updated := make([]Service, len(services))
		copy(updated, services)
		for i := range updated {
			updated[i].IsPrimary = primaryID != nil && updated[i].ID == *primaryID
		}
		slices.SortStableFunc(updated, func(a, b Service) int {
			return compareServices(a, b, primaryID)
		})

		name := lastPathComponent(root)
		projects = append(projects, Project{
			Root:             root,
			Name:             name,
			DisplayName:      name,
			Services:         updated,
			PrimaryServiceID: primaryID,
			LastOpenedAt:     config.LastOpenedDateForProjectRoot(root),
		})
	}

	// Disambiguate projects that share a name with their parent directory.
	nameCounts := map[string]int{}
	for _, project := range projects {
		nameCounts[project.Name]++
	}
	for i, project := range projects {
		if nameCounts[project.Name] <= 1 {
			continue
		}
		parent := lastPathComponent(deletingLastPathComponent(project.Root))
		if parent != "" {
			projects[i].DisplayName = parent + "/" + project.Name
		}
	}

	slices.SortStableFunc(projects, compareProjects)

	if unclassified == nil {
		unclassified = []Service{}
	}
	slices.SortStableFunc(unclassified, func(a, b Service) int {
		return comparePortThenPID(&a, &b)
	})

	scanState := ScanState{}
	if m.failedSince != nil {
		scanState = ScanState{Failed: true, Message: m.lastFailureMessage, Since: *m.failedSince}
	}
	return Snapshot{
		Projects:     projects,
		Unclassified: unclassified,
		ScanState:    scanState,
		GeneratedAt:  now,
	}
}

// compareServices orders a project's services: primary first, then port, then pid.
func compareServices(a, b Service, primary *ServiceID) int {
	if a.ID == b.ID {
		return 0
	}
	aPrimary := primary != nil && a.ID == *primary
	bPrimary := primary != nil && b.ID == *primary
	if aPrimary != bPrimary {
		if aPrimary {
			return -1
		}
		return 1
	}
	return comparePortThenPID(&a, &b)
}

// compareProjects orders projects: last opened first (most recent first),
// then by the newest service start time, then by name.
func compareProjects(a, b Project) int {
	switch {
	case a.LastOpenedAt != nil && b.LastOpenedAt != nil:
		if !a.LastOpenedAt.Equal(*b.LastOpenedAt) {
			return b.LastOpenedAt.Compare(*a.LastOpenedAt)
		}
	case a.LastOpenedAt != nil:
		return -1
	case b.LastOpenedAt != nil:
		return 1
	}
	left, right := newestStart(a.Services), newestStart(b.Services)
	if !left.Equal(right) {
		return right.Compare(left)
	}
	return compareLocalized(a.Name, b.Name)
}

// newestStart returns the latest start time among the services.
func newestStart(services []Service) time.Time {
	var newest time.Time
	for _, service := range services {
		if service.StartedAt.After(newest) {
			newest = service.StartedAt
		}
	}
	return newest
}

// notify hands the snapshot to every subscriber, one at a time.
func (m *Monitor) notify(snapshot Snapshot) {
	m.notifyMu.Lock()
	defer m.notifyMu.Unlock()

	m.mu.Lock()
	callbacks := make([]func(Snapshot), 0, len(m.subscribers))
	for _, fn := range m.subscribers {
		callbacks = append(callbacks, fn)
	}
	m.mu.Unlock()

	for _, fn := range callbacks {
		fn(snapshot.clone())
	}
}

// ---------------------------------------------------------------------------
// Probing

func (m *Monitor) scheduleProbesLocked(now time.Time) {
	interval := m.probeIntervalClosed
	if m.panelOpen {
		interval = m.probeIntervalOpen
	}
	for id, state := range m.states {
		if state.probeInFlight {
			continue
		}
		due := state.lastProbeAt == nil
		if !due {
			gap := interval
			if state.hidden {
				gap = hiddenProbeInterval
			}
			due = now.Sub(*state.lastProbeAt) >= gap
		}
		if due {
			m.launchProbeLocked(id, state, now)
		}
	}
}

func (m *Monitor) launchProbeLocked(id ServiceID, state *serviceState, now time.Time) {
	probeCtx, cancel := context.WithCancel(context.Background())
	state.probeInFlight = true
	probeAt := now
	state.lastProbeAt = &probeAt
	m.probeTasks[id] = cancel

	prober := m.prober
	timeout := probeTimeout
	host, port := state.service.Host, state.service.Port
	go func() {
		outcome := prober.Probe(probeCtx, host, port, timeout)
		cancel()
		m.completeProbe(id, outcome)
	}()
}

func (m *Monitor) cancelProbeLocked(id ServiceID) {
	if cancel, ok := m.probeTasks[id]; ok {
		cancel()
		delete(m.probeTasks, id)
		if state := m.states[id]; state != nil {
			state.probeInFlight = false
		}
	}
}

// completeProbe applies a probe result to the service and publishes a new
// snapshot. Results of cancelled probes are dropped.
func (m *Monitor) completeProbe(id ServiceID, outcome ProbeInfo) {
	m.mu.Lock()
	if _, inFlight := m.probeTasks[id]; !inFlight {
		m.mu.Unlock()
		return
	}
	delete(m.probeTasks, id)
	state := m.states[id]
	if state == nil {
		m.mu.Unlock()
		return
	}

	now := m.now()
	result := outcome
	state.probeInFlight = false
	probeAt := now
	state.lastProbeAt = &probeAt
	state.lastOutcome = &result
	isDocker := state.container != nil

	if outcome.Responded {
		state.hasEverResponded = true
		state.service.Scheme = outcome.Scheme
		state.service.IsHTML = outcome.IsHTML
		state.service.Probe = outcome
		state.service.Status = statusForCode(outcome.StatusCode)
		state.hidden = false
	} else {
		state.service.Probe = outcome
		if isDocker {
			// A container is healthy while it runs, whatever it answers.
			state.service.Status = StatusNormal
		} else if state.hasEverResponded {
			state.service.Status = StatusAbnormal
		} else {
			state.service.Status = StatusStarting
		}
		state.hidden = !isDocker && !state.hasEverResponded && now.Sub(state.firstSeenAt) >= startingHideAfter
	}
	if isDocker {
		state.service.Status = StatusNormal
	}

	// Framework detection from the response signature (command line and
	// dependencies do not apply to containers).
	var record *ProcessRecord
	if !isDocker {
		record = state.record
	}
	if framework := m.labeler.DetectFramework(record, &result); !sameString(framework, state.service.Framework) {
		state.service.Framework = framework
		if !isDocker {
			state.service.Label = m.labeler.Label(state.service.RelativeDirectory, state.service.ExecutableName, framework)
		}
	}

	snapshot := m.buildSnapshotLocked(m.currentConfig, now)
	m.lastSnapshot = snapshot
	m.mu.Unlock()

	m.notify(snapshot)
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// ---------------------------------------------------------------------------
// Docker attribution

type addressClass int

const (
	addressWildcard addressClass = iota
	addressLoopback
	addressSpecific
)

type publishedRef struct {
	container *Container
	port      PublishedPort
}

// containerIndex maps published TCP host ports to their containers.
type containerIndex struct {
	byPort map[uint16][]publishedRef
}

func indexPublishedPorts(containers []Container) containerIndex {
	index := containerIndex{byPort: map[uint16][]publishedRef{}}
	for i := range containers {
		container := &containers[i]
		for _, published := range container.Published {
			if published.Proto != "tcp" && published.Proto != "tcp6" {
				continue
			}
			index.byPort[published.HostPort] = append(index.byPort[published.HostPort], publishedRef{container: container, port: published})
		}
	}
	return index
}

// classifyAddress classifies a listener address or a mapping's host IP.
func classifyAddress(address string) addressClass {
	a := trimWhitespace(address)
	switch a {
	case "", "*", "0.0.0.0", "::", "[::]", "[*]", "0:0:0:0:0:0:0:0":
		return addressWildcard
	}
	if len(a) > 1 && a[0] == '[' && a[len(a)-1] == ']' {
		a = a[1 : len(a)-1]
	}
	if a == "::1" || strings.HasPrefix(a, "127.") {
		return addressLoopback
	}
	return addressSpecific
}

// match returns the container that owns the listener binding, or nil. Listeners
// are attributed by port number, never by process name: the socket belongs to
// the runtime's helper (com.docker.backend, OrbStack Helper, ...).
func (index containerIndex) match(binding PortBinding) *Container {
	refs := index.byPort[binding.Port]
	if len(refs) == 0 {
		return nil
	}
	listener := classifyAddress(binding.Address)
	best := -1
	bestRank := 1 << 30
	for i, ref := range refs {
		mapping := classifyAddress(ref.port.HostIP)
		if !listenerCompatible(listener, mapping) {
			continue
		}
		rank := 2
		switch {
		case listener == addressWildcard:
			rank = 1
		case sameHostAddress(binding.Address, ref.port.HostIP):
			rank = 0
		}
		if rank < bestRank {
			best, bestRank = i, rank
		}
	}
	if best < 0 {
		return nil
	}
	return refs[best].container
}

// listenerCompatible decides whether a listener can be the forwarder of a
// published port. Port mismatches are ignored (the runtime decides what it
// binds), except that a mapping bound to loopback only claims loopback
// listeners: a wildcard or non-loopback listener on the same port number is
// another process, and must stay a native service.
func listenerCompatible(listener, mapping addressClass) bool {
	switch mapping {
	case addressWildcard:
		return true
	case addressLoopback:
		return listener == addressLoopback
	default:
		return listener != addressLoopback
	}
}

func sameHostAddress(listenerAddress, hostIP string) bool {
	return trimWhitespace(listenerAddress) == trimWhitespace(hostIP)
}
