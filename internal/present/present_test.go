package present

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"ploomi/internal/core"
)

func strPtr(s string) *string { return &s }

func started(seconds uint64) core.ProcessStartTime {
	return core.ProcessStartTime{Seconds: seconds, Microseconds: 123456}
}

func nativeService(pid int, port uint16, start uint64, root string) core.Service {
	svc := core.Service{
		ID:                core.ServiceID{PID: pid, Port: port, StartTime: started(start)},
		Port:              port,
		Host:              "localhost",
		Scheme:            "http",
		PID:               pid,
		ExecutableName:    "node",
		ExecutablePath:    "/opt/homebrew/bin/node",
		WorkingDirectory:  "/Users/test/Desktop/develop/web",
		ProjectRoot:       strPtr(root),
		RelativeDirectory: "web",
		Label:             "web · Vite",
		Runtime:           "node",
		Ownership:         core.Ownership{Kind: core.OwnershipAI, Agent: "zcode-cli"},
		Status:            core.StatusNormal,
		Arguments:         []string{"/opt/homebrew/bin/node", "vite"},
		StartTime:         started(start),
		StartedAt:         time.Date(2026, 12, 17, 1, 2, 3, 0, time.UTC),
		Probe:             core.ProbeInfo{Responded: true, Scheme: "http", StatusCode: 200, ContentType: "text/html; charset=utf-8", LatencyMs: 38, IsHTML: true},
	}
	if root == "" {
		svc.ProjectRoot = nil
		svc.RelativeDirectory = ""
	}
	return svc
}

func containerService(pid int, port uint16, id, name string) core.Service {
	container := &core.Container{
		ID: id, Name: name, Image: "postgres:16", State: "running",
		StartedAt: time.Date(2026, 12, 17, 5, 0, 0, 0, time.UTC),
		Published: []core.PublishedPort{
			{HostIP: "0.0.0.0", HostPort: port, ContainerPort: port, Proto: "tcp"},
			{HostIP: "0.0.0.0", HostPort: port + 1, ContainerPort: port + 1, Proto: "udp"},
		},
	}
	return core.Service{
		ID:        core.ServiceID{PID: pid, Port: port, StartTime: started(7)},
		Port:      port,
		Host:      "localhost",
		Scheme:    "http",
		PID:       pid,
		Label:     name,
		Runtime:   "docker",
		Ownership: core.Ownership{Kind: core.OwnershipDocker},
		Status:    core.StatusNormal,
		StartedAt: container.StartedAt,
		Container: container,
	}
}

func TestParseIDRoundTrip(t *testing.T) {
	id := core.ServiceID{PID: 4821, Port: 5173, StartTime: core.ProcessStartTime{Seconds: 1734300123, Microseconds: 123456}}
	got, ok := ParseID(id.String())
	if !ok || got != id {
		t.Errorf("ParseID(%q) = %+v %v", id.String(), got, ok)
	}
	// Microseconds may be written without fraction by hand; the pid may be anything Atoi takes.
	if got, ok := ParseID("1-80-100"); !ok || got != (core.ServiceID{PID: 1, Port: 80, StartTime: core.ProcessStartTime{Seconds: 100}}) {
		t.Errorf("ParseID(1-80-100) = %+v %v", got, ok)
	}
	for _, bad := range []string{"", "4821", "4821-5173", "a-5173-1.2", "4821-70000-1.2", "4821-5173-x.2", "4821-5173-1.y", "-5173-1.2", "4821--1.2"} {
		if got, ok := ParseID(bad); ok {
			t.Errorf("ParseID(%q) accepted: %+v", bad, got)
		}
	}
}

func TestAbbrevAndTemporary(t *testing.T) {
	home := "/Users/test"
	cases := map[string]string{
		"/Users/test":                   "~",
		"/Users/test/Desktop/develop/x": "~/Desktop/develop/x",
		"/Users/test2/x":                "/Users/test2/x",
		"/private/tmp/x":                "/private/tmp/x",
		"":                              "",
	}
	for in, want := range cases {
		if got := Abbrev(in, home); got != want {
			t.Errorf("Abbrev(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Abbrev("/Users/test/x", ""); got != "/Users/test/x" {
		t.Errorf("without a home the path stays: %q", got)
	}

	temporary := []string{"/tmp/x", "/private/tmp/x/y", "/private/var/folders/ab/T/x"}
	for _, root := range temporary {
		if !IsTemporary(root) {
			t.Errorf("%s should be temporary", root)
		}
	}
	plain := []string{"/tmp", "/private/tmp", "/Users/test/Desktop/develop/x", "/tmpx", ""}
	for _, root := range plain {
		if IsTemporary(root) {
			t.Errorf("%q should not be temporary", root)
		}
	}
}

func TestCommandLine(t *testing.T) {
	if got := CommandLine([]string{"/opt/homebrew/bin/node", "vite", "--port", "5173"}, "node"); got != "node vite --port 5173" {
		t.Errorf("CommandLine = %q", got)
	}
	long := strings.Repeat("a", 100)
	if got := CommandLine([]string{"x", long}, "node"); !strings.HasSuffix(got, "…") || len(got) > 90 {
		t.Errorf("long argument not truncated: %q", got)
	}
	// Truncation must not cut inside a multi-byte character.
	cjk := strings.Repeat("服务", 100)
	got := CommandLine([]string{"x", cjk}, "node")
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Errorf("truncated command line is not valid UTF-8 or has no ellipsis: %q", got)
	}
}

func findVM(list []Project, id string) (Project, bool) {
	for _, p := range list {
		if p.ID == id {
			return p, true
		}
	}
	return Project{}, false
}

func TestBuild(t *testing.T) {
	home := "/Users/test"
	web2 := nativeService(100, 5174, 500, "/Users/test/Desktop/develop/Alpha")
	web2.ID = core.ServiceID{PID: 100, Port: 5174, StartTime: started(500)}
	web2.Label, web2.IsPrimary = "web · Vite", false
	api := nativeService(101, 8787, 400, "/Users/test/Desktop/develop/Alpha")
	api.ID = core.ServiceID{PID: 101, Port: 8787, StartTime: started(400)}
	api.Label, api.Framework = "api · Node", strPtr("Node")
	// A container that core filed under a project because of its compose directory.
	inProject := containerService(900, 5432, "c1", "alpha-db")
	inProject.ProjectRoot, inProject.RelativeDirectory = strPtr("/Users/test/Desktop/develop/Alpha"), ""

	loose := nativeService(200, 3000, 300, "")
	loose.ID = core.ServiceID{PID: 200, Port: 3000, StartTime: started(300)}
	loose.Label, loose.Runtime, loose.Ownership = "opencode", "", core.Ownership{Kind: core.OwnershipOrphan}
	loose.WorkingDirectory, loose.StartedAt = home, time.Time{}
	loose.Status = core.StatusAbnormal
	loose.Probe = core.ProbeInfo{Responded: false, StatusCode: 502, ContentType: "text/html", LatencyMs: -1}
	looseIsPrimary := nativeService(100, 5173, 500, "/Users/test/Desktop/develop/Alpha")
	looseIsPrimary.ID, looseIsPrimary.IsPrimary = core.ServiceID{PID: 100, Port: 5173, StartTime: started(500)}, true

	snapshot := core.Snapshot{
		Projects: []core.Project{
			{Root: "/Users/test/Desktop/develop/Alpha", Name: "Alpha", DisplayName: "shop/Alpha", Services: []core.Service{looseIsPrimary, web2, api, inProject}},
			// Only containers left: the project disappears.
			{Root: "/Users/test/Desktop/develop/Stack", Name: "Stack", Services: []core.Service{containerService(901, 6379, "c2", "cache")}},
		},
		Unclassified: []core.Service{
			containerService(902, 8080, "c3", "web"),
			containerService(902, 8081, "c3", "web"),
			loose,
		},
		ScanState:   core.ScanState{Failed: true, Message: "lsof 超时", Since: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)},
		GeneratedAt: time.Date(2026, 12, 17, 9, 0, 5, 0, time.UTC),
	}
	stoppingID := web2.ID
	got := Build(snapshot, map[core.ServiceID]bool{stoppingID: true}, home)

	if got.Scan.Failed != true || got.Scan.Message != "lsof 超时" || !got.Scan.Since.Equal(snapshot.ScanState.Since) {
		t.Errorf("scan = %+v", got.Scan)
	}
	if len(got.Stopping) != 1 || got.Stopping[0] != stoppingID.String() {
		t.Errorf("stopping = %v", got.Stopping)
	}
	// Real projects by name, then Docker, then unassigned; the container-only project is gone.
	if len(got.Projects) != 3 {
		t.Fatalf("projects = %+v", got.Projects)
	}
	if got.Projects[0].ID != "/Users/test/Desktop/develop/Alpha" || got.Projects[1].ID != DockerID || got.Projects[2].ID != UnassignedID {
		t.Errorf("order = %s, %s, %s", got.Projects[0].ID, got.Projects[1].ID, got.Projects[2].ID)
	}

	alpha := got.Projects[0]
	if alpha.Name != "shop/Alpha" || alpha.Kind != KindProject || alpha.Temporary || alpha.Path != "/Users/test/Desktop/develop/Alpha" || alpha.Dir != "~/Desktop/develop/Alpha" {
		t.Errorf("alpha = %+v", alpha)
	}
	// The primary port and the other port of the same process share one row; the other process is its own row.
	if len(alpha.Services) != 2 {
		t.Fatalf("alpha services = %+v", alpha.Services)
	}
	web, backend := alpha.Services[0], alpha.Services[1]
	if !web.Primary || len(web.IDs) != 2 || len(web.Ports) != 2 || web.Ports[0] != 5173 || web.Ports[1] != 5174 {
		t.Errorf("web row = primary %v ids %v ports %v", web.Primary, web.IDs, len(web.Ports))
	}
	for i, id := range web.IDs {
		if _, ok := ParseID(id); !ok {
			t.Errorf("ids[%d] = %q does not parse", i, id)
		}
	}
	if web.Status != StatusRunning || web.Error != "" || web.Owner != "ai" || web.Agent != "zcode-cli" || web.Runtime != "node" || web.PID != 100 || web.Exe != "node" {
		t.Errorf("web = %+v", web)
	}
	if web.Dir != "~/Desktop/develop/web" || web.StartedAt != "2026-12-17T01:02:03Z" || web.URL != "http://localhost:5173/" || web.Cmd != "node vite" {
		t.Errorf("web = dir %q started %q url %q cmd %q", web.Dir, web.StartedAt, web.URL, web.Cmd)
	}
	if want := (HTTPInfo{Probed: true, Status: 200, ContentType: "text/html", LatencyMs: 38, HTML: true}); web.HTTP != want {
		t.Errorf("http = %+v, want %+v", web.HTTP, want)
	}
	if backend.Primary || backend.Ports[0] != 8787 || backend.Label != "api · Node" {
		t.Errorf("backend = %+v", backend)
	}

	docker, _ := findVM(got.Projects, DockerID)
	if docker.Name != "Docker" || docker.Kind != KindDocker || docker.Path != "正在运行的容器" || len(docker.Services) != 3 {
		t.Fatalf("docker = %+v", docker.Services)
	}
	// Rows sort by port; two ports of one container share a row.
	if docker.Services[0].Container.Name != "alpha-db" || docker.Services[1].Container.Name != "cache" {
		t.Errorf("docker order = %s, %s", docker.Services[0].Container.Name, docker.Services[1].Container.Name)
	}
	webContainer := docker.Services[2]
	if webContainer.Container.ID != "c3" || len(webContainer.Ports) != 2 || webContainer.Owner != "docker" || webContainer.Runtime != "docker" || webContainer.Status != StatusRunning {
		t.Errorf("web container = %+v", webContainer)
	}
	if webContainer.Cmd != "postgres:16" || webContainer.Container.Image != "postgres:16" || webContainer.Container.Mapping != "容器 8080 → 主机 8080、容器 8081/udp → 主机 8081" {
		t.Errorf("web container = cmd %q container %+v", webContainer.Cmd, webContainer.Container)
	}

	unassigned := got.Projects[2]
	if unassigned.Kind != KindUnassigned || len(unassigned.Services) != 1 {
		t.Fatalf("unassigned = %+v", unassigned.Services)
	}
	lost := unassigned.Services[0]
	// An abnormal service without a response: probed, status 0, timed out; unknown runtime becomes "other".
	if lost.Status != StatusError || lost.Error != "超时" || lost.Runtime != RuntimeOther || lost.HTTP != (HTTPInfo{Probed: true, ContentType: "text/html", LatencyMs: -1}) {
		t.Errorf("lost = status %s error %q runtime %q http %+v", lost.Status, lost.Error, lost.Runtime, lost.HTTP)
	}
	if lost.StartedAt != "" || lost.Dir != "~" || lost.URL != "http://localhost:3000/" {
		t.Errorf("lost = started %q dir %q url %q", lost.StartedAt, lost.Dir, lost.URL)
	}
}

func TestBuildEmpty(t *testing.T) {
	got := Build(core.EmptySnapshot(time.Now()), nil, "/Users/test")
	if got.Projects == nil || len(got.Projects) != 0 || got.Stopping == nil || len(got.Stopping) != 0 {
		t.Errorf("empty snapshot should give empty lists, got %+v", got)
	}
	// The frontend relies on lists (not null) and on these key names.
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"projects":[],"generatedAt":"`
	if !strings.HasPrefix(string(data), want) {
		t.Errorf("json = %s", data)
	}
	for _, key := range []string{`"scan":{"failed":false,"message":"","since":"0001-01-01T00:00:00Z"}`, `"stopping":[]`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("json lacks %s: %s", key, data)
		}
	}
}

func TestRowStatus(t *testing.T) {
	normal := nativeService(1, 1, 1, "/p")
	starting := nativeService(1, 2, 1, "/p")
	starting.Status = core.StatusStarting
	abnormal := nativeService(1, 3, 1, "/p")
	abnormal.Status, abnormal.Probe = core.StatusAbnormal, core.ProbeInfo{Responded: true, StatusCode: 503}

	if status, msg := rowStatus([]core.Service{normal}); status != StatusRunning || msg != "" {
		t.Errorf("normal = %s %q", status, msg)
	}
	if status, msg := rowStatus([]core.Service{normal, starting}); status != StatusStarting || msg != "" {
		t.Errorf("starting = %s %q", status, msg)
	}
	if status, msg := rowStatus([]core.Service{starting, abnormal}); status != StatusError || msg != "503" {
		t.Errorf("abnormal = %s %q", status, msg)
	}
	if status, _ := rowStatus([]core.Service{abnormal, starting}); status != StatusError {
		t.Errorf("abnormal first = %s", status)
	}
	// Without a status code the label says why: refused ("无响应") or timed out ("超时").
	refused := nativeService(1, 4, 1, "/p")
	refused.Status, refused.Probe = core.StatusAbnormal, core.ProbeInfo{}
	if got := errorLabel(refused); got != "无响应" {
		t.Errorf("refused = %q", got)
	}
	if got := errorLabel(lostService()); got != "超时" {
		t.Errorf("timed out = %q", got)
	}
	// A service that has not answered yet is not "probed".
	pending := nativeService(1, 5, 1, "/p")
	pending.Status, pending.Probe = core.StatusStarting, core.ProbeInfo{}
	if h := httpInfo(pending); h.Probed {
		t.Errorf("pending = %+v", h)
	}
}

func lostService() core.Service {
	svc := nativeService(1, 6, 1, "/p")
	svc.Status, svc.Probe = core.StatusAbnormal, core.ProbeInfo{LatencyMs: -1}
	return svc
}
