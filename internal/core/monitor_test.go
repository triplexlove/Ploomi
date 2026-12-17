package core

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Port of MonitorTests, plus the Docker attribution that the Go version adds.

type monitorFixture struct {
	inspector        *fakeProcessInspector
	ports            *fakePortSource
	prober           *fakeProber
	terminator       *fakeTerminator
	containers       *fakeContainerSource
	containerStopper *fakeContainerStopper
	store            *ConfigStore
	monitor          *Monitor
	temp             string
}

func newTestMonitor(t *testing.T, records []recordSpec, outcomes map[uint16]ProbeInfo, bindings []PortBinding, tweak ...func(*MonitorDeps)) *monitorFixture {
	t.Helper()
	temp := t.TempDir()
	f := &monitorFixture{
		inspector:        newFakeInspector(),
		ports:            &fakePortSource{bindings: bindings},
		prober:           &fakeProber{outcomes: outcomes},
		terminator:       newFakeTerminator(nil),
		containers:       &fakeContainerSource{},
		containerStopper: &fakeContainerStopper{},
		temp:             temp,
	}
	for _, record := range records {
		f.inspector.add(record)
	}
	f.store, _ = OpenConfigStore(filepath.Join(temp, "config.json"))
	deps := MonitorDeps{
		Ports:            f.ports,
		Processes:        f.inspector,
		Probe:            f.prober,
		Rules:            BuiltInDefaultRules(),
		Config:           f.store,
		Terminator:       f.terminator,
		Containers:       f.containers,
		ContainerStopper: f.containerStopper,
		Home:             temp,
	}
	for _, fn := range tweak {
		fn(&deps)
	}
	f.monitor = NewMonitor(deps)
	// The fakes answer at once: no need to really sleep while waiting for
	// processes to die, and the fake records belong to uid 501.
	f.monitor.stopper.Sleep = noSleep
	f.monitor.stopper.CurrentUID = 501
	return f
}

func (f *monitorFixture) runOnce(t *testing.T) Snapshot {
	t.Helper()
	snapshot, err := f.monitor.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	return snapshot
}

func findProject(snapshot Snapshot, root string) (Project, bool) {
	for _, project := range snapshot.Projects {
		if project.Root == root {
			return project, true
		}
	}
	return Project{}, false
}

func serviceByPort(services []Service, port uint16) (Service, bool) {
	for _, service := range services {
		if service.Port == port {
			return service, true
		}
	}
	return Service{}, false
}

func portsOf(services []Service) []uint16 {
	out := make([]uint16, 0, len(services))
	for _, service := range services {
		out = append(out, service.Port)
	}
	return out
}

func TestMonitorScanGroupingSortingAndPrimary(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "acme-web/package.json")
	properRoot := StandardizedPath(filepath.Join(temp, "acme-web"))
	touchTestFile(t, temp, "blog/pyproject.toml")
	blogRoot := StandardizedPath(filepath.Join(temp, "blog"))

	records := []recordSpec{
		{pid: 100, ppid: 1, comm: "node", exe: "/opt/homebrew/bin/node", cwd: filepath.Join(temp, "acme-web"), start: 200},
		{pid: 101, ppid: 1, comm: "node", exe: "/opt/homebrew/bin/node", cwd: filepath.Join(temp, "acme-web"), start: 190},
		{pid: 200, ppid: 1, comm: "python3.12", exe: "/opt/homebrew/bin/python3.12", cwd: filepath.Join(temp, "blog"), start: 150},
		{pid: 300, ppid: 400, comm: "opencode", exe: "/opt/homebrew/bin/opencode", cwd: "/tmp", start: 100},
		{pid: 400, ppid: 1, comm: "ZCode Helper", exe: "/Applications/ZCode.app/Contents/Frameworks/ZCode Helper.app/Contents/MacOS/ZCode Helper", args: []string{"zcode-cli"}, start: 90},
	}
	outcomes := map[uint16]ProbeInfo{
		5173:  responding("http", 200, true, `<script src="/@vite/client">`),
		8787:  responding("http", 200, false, "application/json\n{}"),
		8765:  responding("http", 200, true, "<html>"),
		49374: responding("http", 200, true, "<html>"),
	}
	bindings := []PortBinding{
		{PID: 100, Port: 5173, Address: "127.0.0.1"},
		{PID: 101, Port: 8787, Address: "127.0.0.1"},
		{PID: 200, Port: 8765, Address: "127.0.0.1"},
		{PID: 300, Port: 49374, Address: "127.0.0.1"},
	}
	f := newTestMonitor(t, records, outcomes, bindings)
	snapshot := f.runOnce(t)

	if snapshot.ScanState.Failed {
		t.Fatalf("scan failed: %s", snapshot.ScanState.Message)
	}
	if len(snapshot.Projects) != 2 || len(snapshot.Unclassified) != 1 {
		t.Fatalf("got %d projects, %d unclassified: %+v", len(snapshot.Projects), len(snapshot.Unclassified), snapshot)
	}
	if got := snapshot.Unclassified[0]; got.Port != 49374 || got.Ownership != (Ownership{Kind: OwnershipAI, Agent: "zcode-cli"}) {
		t.Errorf("unclassified = %+v", got)
	}
	if snapshot.VisibleServiceCount() != 4 {
		t.Errorf("VisibleServiceCount = %d, want 4", snapshot.VisibleServiceCount())
	}

	proper, ok := findProject(snapshot, properRoot)
	if !ok {
		t.Fatalf("no acme-web project in %+v", snapshot.Projects)
	}
	if proper.Name != "acme-web" {
		t.Errorf("name = %q", proper.Name)
	}
	if got := portsOf(proper.Services); !slices.Equal(got, []uint16{5173, 8787}) {
		t.Errorf("ports = %v, want [5173 8787]", got)
	}
	if proper.PrimaryServiceID == nil || proper.PrimaryServiceID.Port != 5173 {
		t.Errorf("primary = %v, want port 5173", proper.PrimaryServiceID)
	}
	web, api := proper.Services[0], proper.Services[1]
	if !web.IsPrimary || stringPtrValue(web.Framework) != "Vite" || web.Label != "Vite" || web.Runtime != "node" {
		t.Errorf("web = primary %v framework %s label %q", web.IsPrimary, stringPtrValue(web.Framework), web.Label)
	}
	if api.Framework != nil || api.Label != "Node" || api.Ownership.Kind != OwnershipOrphan {
		t.Errorf("api = framework %s label %q ownership %+v", stringPtrValue(api.Framework), api.Label, api.Ownership)
	}

	blog, ok := findProject(snapshot, blogRoot)
	if !ok {
		t.Fatalf("no blog project in %+v", snapshot.Projects)
	}
	if python, _ := serviceByPort(blog.Services, 8765); python.Label != "Python" || python.Runtime != "python" || blog.PrimaryServiceID == nil || blog.PrimaryServiceID.Port != 8765 {
		t.Errorf("blog = %+v", blog)
	}
}

func TestMonitorIgnoreProjectAndThenRestore(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "Alpha/package.json")
	touchTestFile(t, temp, "Beta/package.json")
	alphaRoot := StandardizedPath(filepath.Join(temp, "Alpha"))

	records := []recordSpec{
		{pid: 1, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Alpha")},
		{pid: 2, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Beta")},
	}
	outcomes := map[uint16]ProbeInfo{
		4101: responding("http", 200, true, "<html>"),
		4102: responding("http", 200, true, "<html>"),
	}
	bindings := []PortBinding{
		{PID: 1, Port: 4101, Address: "127.0.0.1"},
		{PID: 2, Port: 4102, Address: "127.0.0.1"},
	}
	f := newTestMonitor(t, records, outcomes, bindings)

	projectNames := func(s Snapshot) []string {
		names := make([]string, 0, len(s.Projects))
		for _, project := range s.Projects {
			names = append(names, project.Name)
		}
		return names
	}

	if got := projectNames(f.runOnce(t)); len(got) != 2 {
		t.Fatalf("projects = %v, want two", got)
	}
	f.store.IgnoreProject(alphaRoot)
	if got := projectNames(f.runOnce(t)); !slices.Equal(got, []string{"Beta"}) {
		t.Errorf("after ignore: %v, want [Beta]", got)
	}
	f.store.UnignoreProject(alphaRoot)
	if got := projectNames(f.runOnce(t)); len(got) != 2 {
		t.Errorf("after restore: %v, want [Alpha Beta]", got)
	}
}

func TestMonitorScanFailureKeepsPreviousSnapshot(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "Alpha/package.json")
	f := newTestMonitor(t,
		[]recordSpec{{pid: 1, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Alpha")}},
		map[uint16]ProbeInfo{4200: responding("http", 200, true, "<html>")},
		[]PortBinding{{PID: 1, Port: 4200, Address: "127.0.0.1"}},
	)

	// A probe may still be publishing when RunOnce returns, so the list is guarded.
	var publishedMu sync.Mutex
	var published []ScanState
	unsubscribe := f.monitor.Subscribe(func(s Snapshot) {
		publishedMu.Lock()
		defer publishedMu.Unlock()
		published = append(published, s.ScanState)
	})
	defer unsubscribe()

	if first := f.runOnce(t); len(first.Projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(first.Projects))
	}

	// No probe runs during a failed scan, so the callback only runs on this goroutine.
	f.ports.setShouldFail(&ScanError{Kind: ScanErrorTimeout})
	publishedMu.Lock()
	published = nil
	publishedMu.Unlock()
	failed := f.runOnce(t)
	if !failed.ScanState.Failed || failed.ScanState.Message != "lsof 超时" || failed.ScanState.Since.IsZero() {
		t.Errorf("scanState = %+v", failed.ScanState)
	}
	// 扫描失败时保留上一次成功的列表，并且这一次也要通知到订阅者
	if len(failed.Projects) != 1 || len(failed.Projects[0].Services) != 1 || failed.Projects[0].Services[0].Port != 4200 {
		t.Errorf("failed snapshot lost the previous list: %+v", failed.Projects)
	}
	publishedMu.Lock()
	got := append([]ScanState(nil), published...)
	publishedMu.Unlock()
	if len(got) != 1 || !got[0].Failed {
		t.Errorf("a failed scan must publish one failed snapshot, got %+v", got)
	}

	// Recovery clears the failure state.
	f.ports.setShouldFail(nil)
	if recovered := f.runOnce(t); recovered.ScanState.Failed {
		t.Errorf("scan state still failed after a good scan: %+v", recovered.ScanState)
	}
}

func TestMonitorStatusTransitionsFromHTTPResponses(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "Alpha/package.json")
	f := newTestMonitor(t,
		[]recordSpec{
			{pid: 1, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Alpha")},
			{pid: 2, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Alpha")},
		},
		map[uint16]ProbeInfo{
			4300: responding("http", 503, false, "application/json"),
			4301: timedOut(),
		},
		[]PortBinding{
			{PID: 1, Port: 4300, Address: "127.0.0.1"},
			{PID: 2, Port: 4301, Address: "127.0.0.1"},
		},
	)
	snapshot := f.runOnce(t)
	if len(snapshot.Projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(snapshot.Projects))
	}
	services := snapshot.Projects[0].Services
	if s, _ := serviceByPort(services, 4300); s.Status != StatusAbnormal || s.Probe.StatusCode != 503 {
		t.Errorf("4300 = %s (%d), want abnormal 503", s.Status, s.Probe.StatusCode)
	}
	// A timeout of a service that never answered is still "starting", and the
	// timeout is reported through a negative latency.
	if s, _ := serviceByPort(services, 4301); s.Status != StatusStarting || s.Probe.Responded || s.Probe.LatencyMs >= 0 {
		t.Errorf("4301 = %s probe %+v, want starting with a timed-out probe", s.Status, s.Probe)
	}
}

// A service that never answers stays "starting" for a while and is then
// hidden; it comes back as soon as it answers.
func TestMonitorHidesServicesThatNeverAnswer(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "Alpha/package.json")
	clock := newFakeClock(time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC))
	f := newTestMonitor(t,
		[]recordSpec{{pid: 1, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Alpha")}},
		map[uint16]ProbeInfo{},
		[]PortBinding{{PID: 1, Port: 4200, Address: "127.0.0.1"}},
		func(deps *MonitorDeps) { deps.Now = clock.Now },
	)

	if first := f.runOnce(t); first.VisibleServiceCount() != 1 || first.Projects[0].Services[0].Status != StatusStarting {
		t.Fatalf("first snapshot = %+v", first)
	}
	clock.Advance(startingHideAfter + time.Second)
	if hidden := f.runOnce(t); hidden.VisibleServiceCount() != 0 || len(hidden.Projects) != 0 {
		t.Errorf("still listed %v after never answering", hidden)
	}

	f.prober.outcomes[4200] = responding("http", 200, true, "<html>")
	clock.Advance(hiddenProbeInterval + time.Second)
	if back := f.runOnce(t); back.VisibleServiceCount() != 1 {
		t.Errorf("not listed again once it answers: %+v", back)
	}
}

func TestMonitorManualAssignmentApplies(t *testing.T) {
	temp := t.TempDir()
	mkdirTest(t, temp, "repo")
	scratch := mkdirTest(t, temp, "scratch/service")
	f := newTestMonitor(t,
		[]recordSpec{{pid: 1, ppid: 1, comm: "node", cwd: scratch}},
		map[uint16]ProbeInfo{4100: responding("http", 200, true, "<html>")},
		[]PortBinding{{PID: 1, Port: 4100, Address: "127.0.0.1"}},
	)
	// No marker anywhere: the working directory is its own (temporary) project.
	if first := f.runOnce(t); len(first.Projects) != 1 || first.Projects[0].Root != StandardizedPath(scratch) {
		t.Fatalf("before assignment: %+v", first.Projects)
	}
	f.store.AssignManual(scratch, filepath.Join(temp, "repo"))
	second := f.runOnce(t)
	if len(second.Projects) != 1 || second.Projects[0].Name != "repo" || second.Projects[0].Services[0].RelativeDirectory != "service" {
		t.Errorf("after assignment: %+v", second.Projects)
	}
}

func TestMonitorSubscriberGetsSnapshots(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "Alpha/package.json")
	f := newTestMonitor(t,
		[]recordSpec{{pid: 1, ppid: 1, comm: "node", cwd: filepath.Join(temp, "Alpha")}},
		map[uint16]ProbeInfo{4200: responding("http", 200, true, "<html>")},
		[]PortBinding{{PID: 1, Port: 4200, Address: "127.0.0.1"}},
	)
	// Probes publish from their own goroutines, so the counter is atomic.
	var count atomic.Int32
	unsubscribe := f.monitor.Subscribe(func(Snapshot) { count.Add(1) })
	if got := count.Load(); got != 1 { // the current snapshot is handed over at once
		t.Errorf("count = %d after Subscribe, want 1", got)
	}
	f.runOnce(t)
	if got := count.Load(); got < 2 {
		t.Errorf("count = %d after a scan, want >= 2", got)
	}
	unsubscribe()
	unsubscribe() // idempotent
	before := count.Load()
	f.runOnce(t)
	if got := count.Load(); got != before {
		t.Errorf("count = %d after unsubscribing, want %d", got, before)
	}
	// Current hands out copies: mutating one must not change the next.
	a := f.monitor.Current()
	a.Projects[0].Services[0].Label = "mutated"
	if b := f.monitor.Current(); b.Projects[0].Services[0].Label == "mutated" {
		t.Error("Current returned shared state")
	}
}

// Docker.

var dockerStarted = time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)

func TestMonitorDockerAttributionAndStop(t *testing.T) {
	temp := t.TempDir()
	touchTestFile(t, temp, "acme-web/package.json")
	records := []recordSpec{
		{pid: 100, ppid: 1, comm: "node", cwd: filepath.Join(temp, "acme-web"), start: 200},
		// The listener of a published port is the runtime's helper process.
		{pid: 900, ppid: 1, comm: "OrbStack Helper", exe: "/Applications/OrbStack.app/Contents/MacOS/xbin/OrbStack Helper", start: 300},
	}
	f := newTestMonitor(t, records,
		map[uint16]ProbeInfo{5173: responding("http", 200, true, "<html>")},
		[]PortBinding{
			{PID: 100, Port: 5173, Address: "127.0.0.1"},
			{PID: 900, Port: 5432, Address: "*"},
			{PID: 900, Port: 6379, Address: "*"},
		},
	)
	f.containers.containers = []Container{
		{ID: "c1", Name: "shop-db", Image: "postgres:16", State: "running", ComposeProject: "shop", ComposeWorkDir: filepath.Join(temp, "stack"), StartedAt: dockerStarted,
			Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 5432, ContainerPort: 5432, Proto: "tcp"}}},
		{ID: "c2", Name: "cache", Image: "redis:7", State: "running", StartedAt: dockerStarted,
			Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 6379, ContainerPort: 6379, Proto: "tcp"}}},
	}
	snapshot := f.runOnce(t)

	if len(snapshot.Projects) != 1 || snapshot.Projects[0].Name != "acme-web" {
		t.Fatalf("native project missing: %+v", snapshot.Projects)
	}
	if len(snapshot.Unclassified) != 2 {
		t.Fatalf("unclassified = %+v, want the two container ports", snapshot.Unclassified)
	}
	db, ok := serviceByPort(snapshot.Unclassified, 5432)
	if !ok || db.Container == nil {
		t.Fatalf("5432 was not attributed to its container: %+v", db)
	}
	if db.Runtime != "docker" || db.Label != "shop-db" || db.Ownership != (Ownership{Kind: OwnershipDocker}) || db.Status != StatusNormal || !db.StartedAt.Equal(dockerStarted) {
		t.Errorf("db = runtime %q label %q ownership %+v status %s started %v", db.Runtime, db.Label, db.Ownership, db.Status, db.StartedAt)
	}
	if db.ID.PID != 900 || db.Port != 5432 || db.Host != "localhost" {
		t.Errorf("db = id %+v host %q", db.ID, db.Host)
	}
	if cache, _ := serviceByPort(snapshot.Unclassified, 6379); cache.Container == nil || cache.Container.ID != "c2" {
		t.Errorf("6379 = %+v", cache)
	}

	// Stopping the container service runs docker stop; the helper process is
	// never signalled. The native service is terminated as usual.
	results := f.monitor.StopServices(context.Background(), []ServiceID{db.ID, snapshot.Projects[0].Services[0].ID})
	if results[db.ID] != StopOutcomeStopped || results[snapshot.Projects[0].Services[0].ID] != StopOutcomeStopped {
		t.Errorf("results = %+v", results)
	}
	if calls := f.containerStopper.stopCalls(); len(calls) != 1 || calls[0].id != "c1" || calls[0].timeout != DefaultContainerStopTimeout {
		t.Errorf("container stops = %+v", calls)
	}
	if terminated, killed := f.terminator.calls(); !slices.Equal(terminated, []int{100}) || len(killed) != 0 {
		t.Errorf("terminated %v killed %v, want only the native pid 100", terminated, killed)
	}

	// Unknown ids are reported and nothing is signalled.
	results = f.monitor.StopServices(context.Background(), []ServiceID{{PID: 4242, Port: 1}})
	if results[ServiceID{PID: 4242, Port: 1}] != StopOutcomeNotFound || len(f.containerStopper.stopCalls()) != 1 {
		t.Errorf("unknown id: %+v", results)
	}

	// A failing docker stop is reported as such, with its error.
	f.containerStopper.err = errors.New("daemon is not running")
	results = f.monitor.StopServices(context.Background(), []ServiceID{db.ID})
	if results[db.ID] != StopOutcomeFailed || f.monitor.StopError(db.ID) == nil {
		t.Errorf("failed stop = %+v err %v", results, f.monitor.StopError(db.ID))
	}
}

func TestMonitorIgnoredContainer(t *testing.T) {
	f := newTestMonitor(t,
		[]recordSpec{{pid: 900, ppid: 1, comm: "OrbStack Helper", exe: "/Applications/OrbStack.app/Contents/MacOS/xbin/OrbStack Helper", start: 300}},
		nil,
		[]PortBinding{
			{PID: 900, Port: 5432, Address: "*"},
			{PID: 900, Port: 6379, Address: "*"},
		},
	)
	f.containers.containers = []Container{
		{ID: "c1", Name: "shop-db", Image: "postgres:16", State: "running", StartedAt: dockerStarted,
			Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 5432, ContainerPort: 5432, Proto: "tcp"}}},
		{ID: "c2", Name: "cache", Image: "redis:7", State: "running", StartedAt: dockerStarted,
			Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 6379, ContainerPort: 6379, Proto: "tcp"}}},
	}
	if n := f.runOnce(t).VisibleServiceCount(); n != 2 {
		t.Fatalf("visible = %d, want 2", n)
	}
	f.store.IgnoreContainer("shop-db")
	if snapshot := f.runOnce(t); snapshot.VisibleServiceCount() != 1 || snapshot.Unclassified[0].Port != 6379 {
		t.Errorf("ignored container still listed: %+v", snapshot.Unclassified)
	}
	f.store.UnignoreContainer("shop-db")
	if n := f.runOnce(t).VisibleServiceCount(); n != 2 {
		t.Errorf("visible = %d after restoring, want 2", n)
	}
}

// A stack started with compose from a directory that exists on disk groups
// with that directory's project.
func TestMonitorComposeStackJoinsItsProject(t *testing.T) {
	temp := t.TempDir()
	stack := mkdirTest(t, temp, "shop")
	touchTestFile(t, stack, "compose.yaml")
	f := newTestMonitor(t,
		[]recordSpec{{pid: 900, ppid: 1, comm: "OrbStack Helper", exe: "/Applications/OrbStack.app/Contents/MacOS/xbin/OrbStack Helper", start: 300}},
		nil,
		[]PortBinding{{PID: 900, Port: 5432, Address: "*"}},
	)
	f.containers.containers = []Container{
		{ID: "c1", Name: "shop-db", Image: "postgres:16", State: "running", ComposeProject: "shop", ComposeWorkDir: stack, StartedAt: dockerStarted,
			Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 5432, ContainerPort: 5432, Proto: "tcp"}}},
	}
	snapshot := f.runOnce(t)
	if len(snapshot.Projects) != 1 || snapshot.Projects[0].Name != "shop" || len(snapshot.Unclassified) != 0 {
		t.Fatalf("projects %+v unclassified %+v", snapshot.Projects, snapshot.Unclassified)
	}
	db := snapshot.Projects[0].Services[0]
	if db.Container == nil || db.RelativeDirectory != "" {
		t.Errorf("db = %+v", db)
	}
	// Ignoring the project hides its containers too.
	f.store.IgnoreProject(snapshot.Projects[0].Root)
	if n := f.runOnce(t).VisibleServiceCount(); n != 0 {
		t.Errorf("visible = %d after ignoring the project", n)
	}
}

func TestContainerIndexMatch(t *testing.T) {
	wildcard := Container{ID: "wild", Name: "a", Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 8080, ContainerPort: 80, Proto: "tcp"}}}
	loopback := Container{ID: "lo", Name: "b", Published: []PublishedPort{{HostIP: "127.0.0.1", HostPort: 8080, ContainerPort: 80, Proto: "tcp"}}}
	udpOnly := Container{ID: "udp", Name: "c", Published: []PublishedPort{{HostIP: "0.0.0.0", HostPort: 9000, ContainerPort: 90, Proto: "udp"}}}
	cases := []struct {
		name       string
		containers []Container
		binding    PortBinding
		want       string // container id, "" for none
	}{
		{"wildcard mapping claims every listener", []Container{wildcard}, PortBinding{Port: 8080, Address: "*"}, "wild"},
		{"wildcard mapping claims a loopback listener", []Container{wildcard}, PortBinding{Port: 8080, Address: "127.0.0.1"}, "wild"},
		{"loopback-only mapping claims a loopback listener", []Container{loopback}, PortBinding{Port: 8080, Address: "127.0.0.1"}, "lo"},
		{"loopback-only mapping leaves a wildcard listener native", []Container{loopback}, PortBinding{Port: 8080, Address: "*"}, ""},
		{"loopback-only mapping leaves [::1] to be checked by class", []Container{loopback}, PortBinding{Port: 8080, Address: "[::1]"}, "lo"},
		{"port not published", []Container{wildcard}, PortBinding{Port: 8081, Address: "*"}, ""},
		{"udp mapping does not count", []Container{udpOnly}, PortBinding{Port: 9000, Address: "*"}, ""},
		{"same port on two runtimes: the exact address wins", []Container{wildcard, loopback}, PortBinding{Port: 8080, Address: "127.0.0.1"}, "lo"},
		{"no containers at all", nil, PortBinding{Port: 8080, Address: "*"}, ""},
	}
	for _, c := range cases {
		index := indexPublishedPorts(c.containers)
		got := index.match(c.binding)
		gotID := ""
		if got != nil {
			gotID = got.ID
		}
		if gotID != c.want {
			t.Errorf("%s: match = %q, want %q", c.name, gotID, c.want)
		}
	}
}
