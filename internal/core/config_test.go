package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Port of ConfigStoreTests, plus the ignoredContainers key.

func TestConfigCreatesDefaultFileWhenMissing(t *testing.T) {
	temp := t.TempDir()
	path := filepath.Join(temp, "nested", "config.json")
	store, err := OpenConfigStore(path)
	if err != nil {
		t.Fatalf("OpenConfigStore: %v", err)
	}
	config := store.Current()
	defaultHotkey := config.Hotkey.KeyCode == DefaultOptionSpace.KeyCode && slices.Equal(config.Hotkey.Modifiers, DefaultOptionSpace.Modifiers)
	if config.Version != 1 || !defaultHotkey || config.LaunchAtLogin {
		t.Errorf("defaults = %+v", config)
	}
	if len(config.IgnoredContainers) != 0 {
		t.Errorf("IgnoredContainers = %#v, want none", config.IgnoredContainers)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("config file was not created: %v", err)
	}
	if store.PersistError() != nil {
		t.Errorf("PersistError = %v", store.PersistError())
	}
}

func TestConfigTolerantDecodeAndUnknownKeys(t *testing.T) {
	config, err := DecodeConfig([]byte(`{"version":1,"hotkey":{"keyCode":36,"modifiers":["shift","option","option"]},"futureField":123}`))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if config.Hotkey.KeyCode != 36 || !slices.Equal(config.Hotkey.Modifiers, []string{"option", "shift"}) {
		t.Errorf("hotkey = %+v", config.Hotkey)
	}
	if len(config.Ignored) != 0 || len(config.IgnoredProjects) != 0 || config.LaunchAtLogin {
		t.Errorf("missing keys must fall back to defaults: %+v", config)
	}
	if len(config.IgnoredContainers) != 0 {
		t.Errorf("IgnoredContainers = %#v", config.IgnoredContainers)
	}
	// A wrong type is an error, like the Swift decoder.
	if _, err := DecodeConfig([]byte(`{"version":1,"launchAtLogin":"yes"}`)); err == nil {
		t.Error("a wrongly typed value should not decode")
	}
	if _, err := DecodeConfig([]byte(`[1,2]`)); err == nil {
		t.Error("a JSON array is not a config")
	}
}

func TestConfigCorruptFileIsBackedUpAndRebuilt(t *testing.T) {
	temp := t.TempDir()
	path := filepath.Join(temp, "config.json")
	if err := os.WriteFile(path, []byte("not json at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _ = OpenConfigStore(path)

	entries, err := os.ReadDir(temp)
	if err != nil {
		t.Fatal(err)
	}
	backedUp := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "config.json.bak-") {
			backedUp = true
		}
	}
	if !backedUp {
		t.Errorf("the corrupt file was not backed up: %v", entries)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	config, err := DecodeConfig(data)
	if err != nil {
		t.Fatalf("rebuilt file does not decode: %v", err)
	}
	if config.Version != 1 || !slices.Equal(config.Hotkey.Modifiers, []string{"option"}) {
		t.Errorf("rebuilt = %+v", config)
	}
}

func TestConfigMutationsPersistAcrossReload(t *testing.T) {
	temp := t.TempDir()
	path := filepath.Join(temp, "config.json")
	store, _ := OpenConfigStore(path)
	root := filepath.Join(temp, "acme-web")
	cwd := filepath.Join(temp, "acme-web", "server")
	scratch := filepath.Join(temp, "scratch", "service")

	store.SetHotkey(HotKeySpec{KeyCode: 36, Modifiers: []string{"command", "shift"}})
	store.SetLaunchAtLogin(true)
	store.SetPrimaryOverride(root, "server", "node")
	store.IgnoreProject(filepath.Join(temp, "IgnoredProject"))
	store.IgnoreService(cwd, "node")
	store.AssignManual(scratch, root)
	store.RecordOpened(root, time.Unix(1_800_000_000, 0))
	store.SetAIProcessNames([]string{"  MyAgent ", "", "myagent", "other"})
	store.IgnoreContainer("shop-db")
	store.IgnoreContainer("shop-db") // deduplicated

	reloaded, err := OpenConfigStore(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	config := reloaded.Current()
	if config.Hotkey.KeyCode != 36 || !slices.Equal(config.Hotkey.Modifiers, []string{"shift", "command"}) {
		t.Errorf("hotkey = %+v", config.Hotkey)
	}
	if !config.LaunchAtLogin {
		t.Error("launchAtLogin was not persisted")
	}
	if override := config.PrimaryOverrideForProjectRoot(root); override == nil || override.ServiceDirectory != "server" {
		t.Errorf("primary override = %+v", override)
	}
	if !config.IsIgnoredProject(filepath.Join(temp, "IgnoredProject")) {
		t.Error("ignoredProjects was not persisted")
	}
	if !config.IsIgnored(cwd, "node") {
		t.Error("ignored was not persisted")
	}
	if config.ManualProjectRoot(cwd) != nil {
		t.Error("cwd must not have a manual assignment")
	}
	if got := config.ManualProjectRoot(scratch); got == nil || *got != StandardizedPath(root) {
		t.Errorf("manual assignment = %s", stringPtrValue(got))
	}
	if config.LastOpenedDateForProjectRoot(root) == nil {
		t.Error("lastOpened was not persisted")
	}
	if !slices.Equal(config.AIAgentProcessNames, []string{"MyAgent", "other"}) {
		t.Errorf("aiAgentProcessNames = %v", config.AIAgentProcessNames)
	}
	if !slices.Equal(config.IgnoredContainers, []string{"shop-db"}) {
		t.Errorf("IgnoredContainers = %v", config.IgnoredContainers)
	}

	reloaded.ClearPrimaryOverride(root)
	reloaded.UnignoreProject(filepath.Join(temp, "IgnoredProject"))
	reloaded.UnignoreService(cwd, "node")
	reloaded.UnassignManual(scratch)
	reloaded.UnignoreContainer("shop-db")
	after := reloaded.Current()
	if after.PrimaryOverrideForProjectRoot(root) != nil {
		t.Error("primary override still set")
	}
	if after.IsIgnoredProject(filepath.Join(temp, "IgnoredProject")) || after.IsIgnored(cwd, "node") {
		t.Error("still ignored after restoring")
	}
	if after.ManualProjectRoot(scratch) != nil {
		t.Error("manual assignment still set")
	}
	if len(after.IgnoredContainers) != 0 {
		t.Errorf("IgnoredContainers = %v after restoring", after.IgnoredContainers)
	}

	// Round-tripping the written bytes keeps everything, the new key included.
	again, err := OpenConfigStore(path)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if _, err := DecodeConfig(data); err != nil {
		t.Fatalf("written file does not decode: %v", err)
	}
	if len(again.Current().IgnoredContainers) != 0 {
		t.Error("IgnoredContainers came back after being cleared")
	}
}

// The new key is only written when needed, so the file the Swift app reads is
// unchanged as long as no container was ignored from the Go app.
func TestConfigOmitsIgnoredContainersWhenEmpty(t *testing.T) {
	data, err := DefaultConfig().Encoded()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "ignoredContainers") {
		t.Errorf("default config mentions ignoredContainers:\n%s", data)
	}
	config := DefaultConfig()
	config.IgnoredContainers = []string{"shop-db", "cache"}
	data, err = config.Encoded()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"ignoredContainers" : [`) {
		t.Errorf("ignoredContainers not written:\n%s", data)
	}
	decoded, err := DecodeConfig(data)
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if !slices.Equal(decoded.IgnoredContainers, []string{"shop-db", "cache"}) {
		t.Errorf("round trip = %v", decoded.IgnoredContainers)
	}
	if _, err := DecodeConfig([]byte(`{"version":1,"ignoredContainers":null}`)); err != nil {
		t.Errorf("null ignoredContainers should mean \"not set\": %v", err)
	}
	if _, err := DecodeConfig([]byte(`{"version":1,"ignoredContainers":"shop-db"}`)); err == nil {
		t.Error("a string is not a list of container names")
	}
}

func TestHotkeyDisplayString(t *testing.T) {
	if got := DefaultOptionSpace.DisplayString(); got != "⌥Space" {
		t.Errorf("default hotkey = %q, want ⌥Space", got)
	}
	if got := (HotKeySpec{KeyCode: 36, Modifiers: []string{"command", "shift"}}).DisplayString(); got != "⇧⌘↩" {
		t.Errorf("hotkey = %q, want ⇧⌘↩", got)
	}
}

func TestInMemoryConfigStore(t *testing.T) {
	store := NewInMemoryConfigStore()
	store.IgnoreContainer("shop-db")
	if store.Path() != "" {
		t.Errorf("Path = %q for an in-memory store", store.Path())
	}
	if !store.Current().IsIgnoredContainer("shop-db") {
		t.Error("IgnoreContainer had no effect")
	}
}

// Current hands out clones that keep the empty lists non-nil: the UI gets []
// (never null) for every list of a fresh config.
func TestConfigCurrentKeepsEmptyLists(t *testing.T) {
	store := NewInMemoryConfigStore()
	got := store.Current()
	if got.AIAgentProcessNames == nil || got.IgnoredProjects == nil || got.Ignored == nil || got.ManualAssignments == nil || got.IgnoredContainers == nil {
		t.Errorf("empty lists became nil: %+v", got)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"aiAgentProcessNames":null`) || strings.Contains(string(data), `"ignored":null`) {
		t.Errorf("json has null lists: %s", data)
	}
	// Mutating a clone must not touch the store's copy.
	got.AIAgentProcessNames = append(got.AIAgentProcessNames, "x")
	if len(store.Current().AIAgentProcessNames) != 0 {
		t.Error("clone shares its slice with the store")
	}
}
