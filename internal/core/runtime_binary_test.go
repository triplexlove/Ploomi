package core

import (
	"os"
	"path/filepath"
	"testing"
)

// The test binary is itself a Go program; the system tools and a text file are not.
func TestCompiledRuntime(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if got := CompiledRuntime(self); got != "go" {
		t.Errorf("CompiledRuntime(test binary) = %q, want go", got)
	}
	if got := CompiledRuntime(filepath.Join(temporaryDirectory(), "ls")); got != "" {
		t.Errorf("CompiledRuntime(ls) = %q, want \"\"", got)
	}
	rules := writeTestFile(t, t.TempDir(), "notes.json", "{}")
	if got := CompiledRuntime(rules); got != "" {
		t.Errorf("CompiledRuntime(text file) = %q, want \"\"", got)
	}
	for _, missing := range []string{"", filepath.Join(t.TempDir(), "nope"), t.TempDir()} {
		if got := CompiledRuntime(missing); got != "" {
			t.Errorf("CompiledRuntime(%q) = %q, want \"\"", missing, got)
		}
	}
}

func temporaryDirectory() string {
	dir := os.Getenv("TMPDIR")
	if dir == "" {
		dir = "/tmp"
	}
	return dir
}

// A compiled Go program named after its project gets the Go logo.
func TestMonitorCompiledGoBinary(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	touchTestFile(t, temp, "dy-spike/gosrv/compose.yaml")
	f := newTestMonitor(t,
		[]recordSpec{{pid: 500, ppid: 1, comm: "gosrv", exe: self, cwd: filepath.Join(temp, "dy-spike", "gosrv"), start: 77, args: []string{self, "--port", "1088"}}},
		map[uint16]ProbeInfo{1088: responding("http", 404, true, "<html>")},
		[]PortBinding{{PID: 500, Port: 1088, Address: "*"}},
	)
	snapshot := f.runOnce(t)
	if len(snapshot.Projects) != 1 || len(snapshot.Projects[0].Services) != 1 {
		t.Fatalf("snapshot = %+v", snapshot.Projects)
	}
	svc := snapshot.Projects[0].Services[0]
	if svc.Runtime != "go" || svc.ProjectRoot == nil || *svc.ProjectRoot != StandardizedPath(filepath.Join(temp, "dy-spike", "gosrv")) {
		t.Errorf("service = runtime %q root %s", svc.Runtime, stringPtrValue(svc.ProjectRoot))
	}
	// 404 is a response: the service is running, not abnormal.
	if svc.Status != StatusNormal || svc.Probe.StatusCode != 404 {
		t.Errorf("status = %s (%d)", svc.Status, svc.Probe.StatusCode)
	}
}
