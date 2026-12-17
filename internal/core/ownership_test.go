package core

import "testing"

// Port of OwnershipResolverTests.

func TestOwnershipOrphan(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 1, comm: "node"})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), nil)
	if got := resolver.Ownership(100); got != (Ownership{Kind: OwnershipOrphan}) {
		t.Errorf("Ownership = %+v, want orphan", got)
	}
}

func TestOwnershipAISessionMatchedByArgv0(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 200, comm: "node"})
	inspector.add(recordSpec{
		pid:  200,
		ppid: 300,
		comm: "ZCode Helper",
		exe:  "/Applications/ZCode.app/Contents/Frameworks/ZCode Helper.app/Contents/MacOS/ZCode Helper",
		args: []string{"zcode-cli", "HOME=/Users/test"},
	})
	inspector.add(recordSpec{pid: 300, ppid: 1, comm: "ZCode"})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), nil)
	if got := resolver.Ownership(100); got != (Ownership{Kind: OwnershipAI, Agent: "zcode-cli"}) {
		t.Errorf("Ownership = %+v, want AI session zcode-cli", got)
	}
}

func TestOwnershipAISessionWinsOverTerminal(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 200, comm: "node"})
	inspector.add(recordSpec{pid: 200, ppid: 300, comm: "claude", tty: 123})
	inspector.add(recordSpec{pid: 300, ppid: 1, comm: "zsh", tty: 123})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), nil)
	if got := resolver.Ownership(100); got != (Ownership{Kind: OwnershipAI, Agent: "claude"}) {
		t.Errorf("Ownership = %+v, want AI session claude", got)
	}
}

func TestOwnershipTerminal(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 200, comm: "node"})
	inspector.add(recordSpec{pid: 200, ppid: 1, comm: "zsh", tty: 0x1000})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), nil)
	if got := resolver.Ownership(100); got != (Ownership{Kind: OwnershipTerminal}) {
		t.Errorf("Ownership = %+v, want terminal", got)
	}
}

func TestOwnershipBackgroundProcess(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 200, comm: "node"})
	inspector.add(recordSpec{pid: 200, ppid: 1, comm: "launchd-ish"})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), nil)
	if got := resolver.Ownership(100); got != (Ownership{Kind: OwnershipBackground}) {
		t.Errorf("Ownership = %+v, want background", got)
	}
}

func TestOwnershipExtraAgentNames(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 200, comm: "node"})
	inspector.add(recordSpec{pid: 200, ppid: 1, comm: "my-agent"})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), []string{" My-Agent ", "", "\t"})
	if got := resolver.Ownership(100); got != (Ownership{Kind: OwnershipAI, Agent: "my-agent"}) {
		t.Errorf("Ownership = %+v, want AI session my-agent", got)
	}
}

func TestOwnershipEdgeCases(t *testing.T) {
	inspector := newFakeInspector()
	inspector.add(recordSpec{pid: 100, ppid: 200, comm: "node"})
	// Parent chain that loops on itself must terminate and stay background.
	inspector.add(recordSpec{pid: 200, ppid: 200, comm: "self"})
	// Missing parent record -> background.
	inspector.add(recordSpec{pid: 300, ppid: 999, comm: "node"})
	// A record without pid 100.
	inspector.add(recordSpec{pid: 400, ppid: 1, comm: "node"})
	resolver := NewOwnershipResolver(inspector, BuiltInDefaultRules(), nil)
	for _, pid := range []int{100, 300, 400, 12345} {
		if got := resolver.Ownership(pid); got != (Ownership{Kind: OwnershipBackground}) && pid != 400 {
			t.Errorf("Ownership(%d) = %+v, want background", pid, got)
		}
	}
	if got := resolver.Ownership(400); got != (Ownership{Kind: OwnershipOrphan}) {
		t.Errorf("Ownership(400) = %+v, want orphan", got)
	}
}

// Port of PrimaryEntryTests.

func primaryTestService(port uint16, framework string, isHTML bool, rel string, exe string) Service {
	frameworkPtr := (*string)(nil)
	if framework != "" {
		frameworkPtr = &framework
	}
	start := ProcessStartTime{Seconds: 1}
	return Service{
		ID:                ServiceID{PID: 100, Port: port, StartTime: start},
		Port:              port,
		Host:              "localhost",
		Scheme:            "http",
		PID:               100,
		StartTime:         start,
		StartedAt:         start.Time(),
		ExecutableName:    exe,
		ExecutablePath:    "/opt/homebrew/bin/" + exe,
		WorkingDirectory:  "/p",
		ProjectRoot:       stringPtr("/p"),
		RelativeDirectory: rel,
		Framework:         frameworkPtr,
		Label:             "x",
		Ownership:         Ownership{Kind: OwnershipBackground},
		Status:            StatusNormal,
		IsHTML:            isHTML,
	}
}

func TestPrimaryEntryFrontendFrameworkFirst(t *testing.T) {
	resolver := NewPrimaryEntryResolver(BuiltInDefaultRules())
	services := []Service{primaryTestService(8080, "", false, "", "node"), primaryTestService(5173, "Vite", false, "", "node")}
	if got := resolver.PrimaryServiceID(services, nil); got == nil || got.Port != 5173 {
		t.Errorf("PrimaryServiceID = %v, want port 5173", got)
	}
}

func TestPrimaryEntryHTMLBeforeLowestPort(t *testing.T) {
	resolver := NewPrimaryEntryResolver(BuiltInDefaultRules())
	services := []Service{primaryTestService(3000, "", false, "", "node"), primaryTestService(8080, "", true, "", "node")}
	if got := resolver.PrimaryServiceID(services, nil); got == nil || got.Port != 8080 {
		t.Errorf("PrimaryServiceID = %v, want port 8080", got)
	}
}

func TestPrimaryEntryLowestPortFallback(t *testing.T) {
	resolver := NewPrimaryEntryResolver(BuiltInDefaultRules())
	services := []Service{primaryTestService(8080, "", false, "", "node"), primaryTestService(3000, "", false, "", "node")}
	if got := resolver.PrimaryServiceID(services, nil); got == nil || got.Port != 3000 {
		t.Errorf("PrimaryServiceID = %v, want port 3000", got)
	}
	if got := resolver.PrimaryServiceID(nil, nil); got != nil {
		t.Error("PrimaryServiceID(empty) should be nil")
	}
}

func TestPrimaryEntryManualOverrideAndUnmatchedFallback(t *testing.T) {
	resolver := NewPrimaryEntryResolver(BuiltInDefaultRules())
	services := []Service{
		primaryTestService(5173, "Vite", false, "web", "node"),
		primaryTestService(8787, "", false, "server", "node"),
	}
	override := PrimaryOverride{ServiceDirectory: "server", ExecutableName: "node"}
	if got := resolver.PrimaryServiceID(services, &override); got == nil || got.Port != 8787 {
		t.Errorf("PrimaryServiceID(override) = %v, want port 8787", got)
	}
	missing := PrimaryOverride{ServiceDirectory: "api", ExecutableName: "node"}
	if got := resolver.PrimaryServiceID(services, &missing); got == nil || got.Port != 5173 {
		t.Errorf("PrimaryServiceID(unmatched override) = %v, want port 5173", got)
	}
}
