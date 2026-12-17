package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Port of ClassifierTests.

func TestClassifierExcludedPathPrefixes(t *testing.T) {
	classifier := NewClassifier(BuiltInDefaultRules(), "/Users/test")
	excluded := []string{
		"/System/Library/CoreServices/ControlCenter",
		"/Applications/WeChat.app/Contents/MacOS/WeChat",
		"/Library/Apple/something",
		"/Users/test/Library/Containers/x",
		"/usr/libexec/rapportd",
		"/usr/sbin/lsof",
		"/sbin/launchd",
	}
	for _, path := range excluded {
		if !classifier.IsExcludedPath(path) {
			t.Errorf("IsExcludedPath(%q) = false, want true", path)
		}
	}
	kept := []string{
		"/opt/homebrew/bin/node",
		"/Users/test/.nvm/versions/node/v24/bin/node",
	}
	for _, path := range kept {
		if classifier.IsExcludedPath(path) {
			t.Errorf("IsExcludedPath(%q) = true, want false", path)
		}
	}
}

func TestClassifierExcludedByRecordFallbacks(t *testing.T) {
	classifier := NewClassifier(BuiltInDefaultRules(), "/Users/test")

	// Intermediate code_sign_clone path.
	chrome := testRecord(recordSpec{
		pid:  10,
		comm: "Google Chrome",
		exe:  "/private/var/folders/xx/X/com.google.Chrome.code_sign_clone/code_sign_clone.abc/Google Chrome.app.bundle/Contents/MacOS/Google Chrome",
	})
	if !classifier.IsExcludedProcess(chrome) {
		t.Error("code_sign_clone path should be excluded")
	}

	// argv[0] keeps the original App path.
	cloned := testRecord(recordSpec{
		pid:  11,
		exe:  "/private/var/folders/xx/code_sign_clone/tool",
		args: []string{"/Applications/SomeApp.app/Contents/MacOS/SomeApp"},
	})
	if !classifier.IsExcludedProcess(cloned) {
		t.Error("argv[0] under /Applications should be excluded")
	}

	// Executable path unreadable: the working directory decides.
	protected := testRecord(recordSpec{
		pid: 12,
		exe: "",
		cwd: "/Users/test/Library/Containers/com.example.app/Data",
	})
	protected.ExecutablePath = "" // recordSpec 给空 exe 填了默认值，这里要的正是“读不到可执行文件路径”
	if !classifier.IsExcludedProcess(protected) {
		t.Error("working directory under ~/Library should be excluded")
	}

	normal := testRecord(recordSpec{
		pid: 13,
		exe: "/opt/homebrew/bin/node",
		cwd: "/Users/test/Desktop/develop/acme-web",
	})
	if classifier.IsExcludedProcess(normal) {
		t.Error("homebrew node in a project should not be excluded")
	}
	if classifier.IsExcludedProcess(nil) {
		t.Error("nil record should not be excluded")
	}
}

func TestClassifierNonWebProcessNames(t *testing.T) {
	classifier := NewClassifier(BuiltInDefaultRules(), "/Users/test")
	for _, name := range []string{"postgres", "redis-server", "Postgres"} {
		if !classifier.IsKnownNonWebProcess(name) {
			t.Errorf("IsKnownNonWebProcess(%q) = false, want true", name)
		}
	}
	if classifier.IsKnownNonWebProcess("node") {
		t.Error("node should not be a known non-web process")
	}
}

// Port of LabelerTests.

func TestLabelerCommandLineDetection(t *testing.T) {
	labeler := NewLabeler(BuiltInDefaultRules())
	record := testRecord(recordSpec{
		pid:  1,
		exe:  "/opt/homebrew/bin/node",
		args: []string{"/opt/homebrew/bin/node", "/project/node_modules/vite/bin/vite.js", "--port", "5173"},
	})
	if got := labeler.DetectFramework(record, nil); got == nil || *got != "Vite" {
		t.Errorf("DetectFramework(command line) = %v, want Vite", got)
	}
}

func TestLabelerProbeHintDetection(t *testing.T) {
	labeler := NewLabeler(BuiltInDefaultRules())
	record := testRecord(recordSpec{pid: 1, exe: "/opt/homebrew/bin/node"})
	outcome := responding("http", 200, true, "<script src=\"/@vite/client\">")
	if got := labeler.DetectFramework(record, &outcome); got == nil || *got != "Vite" {
		t.Errorf("DetectFramework(probe hint) = %v, want Vite", got)
	}
	// A probe that did not answer carries no signature.
	silent := timedOut()
	if got := labeler.DetectFramework(record, &silent); got != nil {
		t.Errorf("DetectFramework(timed out) = %v, want nil", *got)
	}
}

func TestLabelerDependencyDetectionAndCustomScriptGuard(t *testing.T) {
	labeler := NewLabeler(BuiltInDefaultRules())
	temp := t.TempDir()
	writeTestFile(t, temp, "package.json", `{"dependencies":{"vite":"^5.0.0"}}`)

	bare := testRecord(recordSpec{pid: 1, exe: "/opt/homebrew/bin/node", cwd: temp})
	if got := labeler.DetectFramework(bare, nil); got == nil || *got != "Vite" {
		t.Errorf("DetectFramework(dependency) = %v, want Vite", got)
	}

	serverScript := testRecord(recordSpec{
		pid:  1,
		exe:  "/opt/homebrew/bin/node",
		cwd:  temp,
		args: []string{"/opt/homebrew/bin/node", "server/http.mjs"},
	})
	if got := labeler.DetectFramework(serverScript, nil); got != nil {
		t.Errorf("DetectFramework(custom script) = %q, want nil", *got)
	}

	// A script inside node_modules is not a custom script.
	packaged := testRecord(recordSpec{
		pid:  1,
		exe:  "/opt/homebrew/bin/node",
		cwd:  temp,
		args: []string{"/opt/homebrew/bin/node", "/x/node_modules/foo/bin/foo.js"},
	})
	if got := labeler.DetectFramework(packaged, nil); got == nil || *got != "Vite" {
		t.Errorf("DetectFramework(node_modules script) = %v, want Vite", got)
	}

	if got := labeler.DetectFramework(nil, nil); got != nil {
		t.Errorf("DetectFramework(nil record) = %q, want nil", *got)
	}
}

func TestLabelerLabelFormatAndRuntimeFallback(t *testing.T) {
	labeler := NewLabeler(BuiltInDefaultRules())
	framework := "Vite"
	if got := labeler.Label("web", "node", &framework); got != "web · Vite" {
		t.Errorf(`Label(web, node, Vite) = %q, want "web · Vite"`, got)
	}
	if got := labeler.Label("", "node", nil); got != "Node" {
		t.Errorf(`Label("", node, nil) = %q, want "Node"`, got)
	}
	if got := labeler.Label("", "python3.12", nil); got != "Python" {
		t.Errorf(`Label("", python3.12, nil) = %q, want "Python"`, got)
	}
	if got := labeler.Label("", "gosrv", nil); got != "gosrv" {
		t.Errorf(`Label("", gosrv, nil) = %q, want "gosrv"`, got)
	}
}

// Runtime key (new behaviour).

func TestLabelerRuntimeKey(t *testing.T) {
	labeler := NewLabeler(BuiltInDefaultRules())
	cases := map[string]string{
		"node":       "node",
		"Node":       "node",
		"nodejs":     "node", // prefix rule
		"bun":        "bun",
		"Bun":        "bun",
		"deno":       "deno",
		"python":     "python",
		"python3":    "python",
		"python3.12": "python", // prefix rule
		"Python":     "python",
		"ruby":       "ruby",
		"php":        "php",
		"PHP":        "php",
		"java":       "java",
		"Java":       "java",
		"go":         "go",
		"gopls":      "", // "go" is not a prefix key
		"java17":     "", // "java" is not a prefix key
		"gosrv":      "",
		"":           "",
	}
	for exe, want := range cases {
		if got := labeler.RuntimeKey(exe); got != want {
			t.Errorf("RuntimeKey(%q) = %q, want %q", exe, got, want)
		}
	}
}

// Rules loading.

func TestLoadDefaultRules(t *testing.T) {
	rules, err := LoadDefaultRules()
	if err != nil {
		t.Fatalf("LoadDefaultRules: %v", err)
	}
	for _, key := range []string{"node", "bun", "deno", "python", "python3", "ruby", "php", "java", "go"} {
		if _, ok := rules.RuntimeNames[key]; !ok {
			t.Errorf("runtimeNames lacks %q", key)
		}
	}
	if len(rules.Frameworks) != 7 || len(rules.ProjectMarkers) != 18 {
		t.Errorf("embedded rules differ from ClassifierRules.json: %d frameworks, %d markers", len(rules.Frameworks), len(rules.ProjectMarkers))
	}
	if rules.MaxProjectRootLevels != 6 || rules.MaxAncestorLevels != 16 {
		t.Errorf("unexpected limits: %+v", rules)
	}
	if got := NewLabeler(rules).DetectFramework(testRecord(recordSpec{args: []string{"x", "node_modules/react-scripts/scripts/start.js"}}), nil); got == nil || *got != "Create React App" {
		t.Errorf("embedded rules should know Create React App via react-scripts, got %v", got)
	}
	if got := NewLabeler(rules).RuntimeKey("python3.12"); got != "python" {
		t.Errorf("RuntimeKey(python3.12) = %q, want python", got)
	}
}

func TestDecodeRulesRequiresEveryKey(t *testing.T) {
	full, err := json.Marshal(BuiltInDefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeRules(full); err != nil {
		t.Fatalf("DecodeRules(built-in default): %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(full, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range rulesKeys {
		partial := make(map[string]json.RawMessage, len(raw))
		for k, v := range raw {
			if k != key {
				partial[k] = v
			}
		}
		data, _ := json.Marshal(partial)
		if _, err := DecodeRules(data); err == nil {
			t.Errorf("DecodeRules without %q succeeded, want error", key)
		}
	}
	if _, err := DecodeRules([]byte(`[]`)); err == nil {
		t.Error("DecodeRules([]) succeeded, want error")
	}
	if _, err := DecodeRules([]byte(`not json`)); err == nil {
		t.Error("DecodeRules(garbage) succeeded, want error")
	}
}

// testRecord builds a record from a spec.
func testRecord(spec recordSpec) *ProcessRecord { return spec.build() }

func writeTestFile(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func touchTestFile(t *testing.T, dir, name string) string {
	t.Helper()
	return writeTestFile(t, dir, name, "")
}

func mkdirTest(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func stringPtrValue(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func hasPrefixAny(s string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
