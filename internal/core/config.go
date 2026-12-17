package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// HotKeySpec describes a keyboard shortcut with macOS virtual key codes.
type HotKeySpec struct {
	KeyCode   uint32   `json:"keyCode"`
	Modifiers []string `json:"modifiers"`
}

// DefaultOptionSpace is the default hotkey: Option+Space.
var DefaultOptionSpace = HotKeySpec{KeyCode: 49, Modifiers: []string{"option"}}

// KnownModifiers lists the modifier names a hotkey may use, in display order.
var KnownModifiers = []string{"control", "option", "shift", "command"}

var knownModifierSet = func() map[string]bool {
	set := map[string]bool{}
	for _, modifier := range KnownModifiers {
		set[modifier] = true
	}
	return set
}()

var modifierSymbols = map[string]string{"control": "⌃", "option": "⌥", "shift": "⇧", "command": "⌘"}

// Normalized lower-cases the modifiers, drops unknown ones, removes
// duplicates and orders them control, option, shift, command.
func (h HotKeySpec) Normalized() HotKeySpec {
	unique := map[string]bool{}
	for _, modifier := range h.Modifiers {
		lower := strings.ToLower(modifier)
		if knownModifierSet[lower] {
			unique[lower] = true
		}
	}
	sorted := []string{}
	for _, modifier := range KnownModifiers {
		if unique[modifier] {
			sorted = append(sorted, modifier)
		}
	}
	return HotKeySpec{KeyCode: h.KeyCode, Modifiers: sorted}
}

// DisplayString renders the hotkey with modifier symbols, e.g. "⌥Space".
func (h HotKeySpec) DisplayString() string {
	normalized := h.Normalized()
	text := ""
	for _, modifier := range normalized.Modifiers {
		text += modifierSymbols[modifier]
	}
	return text + KeyName(h.KeyCode)
}

var specialKeyNames = map[uint32]string{
	36: "↩", 48: "⇥", 49: "Space", 51: "⌫", 53: "⎋", 71: "⌧", 76: "⌤",
	115: "↖", 116: "⇞", 117: "⌦", 119: "↘", 121: "⇟",
	123: "←", 124: "→", 125: "↓", 126: "↑",
	122: "F1", 120: "F2", 99: "F3", 118: "F4", 96: "F5", 97: "F6",
	98: "F7", 100: "F8", 101: "F9", 109: "F10", 103: "F11", 111: "F12",
}

var letterKeyNames = map[uint32]string{
	0: "A", 1: "S", 2: "D", 3: "F", 4: "H", 5: "G", 6: "Z", 7: "X", 8: "C", 9: "V",
	11: "B", 12: "Q", 13: "W", 14: "E", 15: "R", 16: "Y", 17: "T",
	31: "O", 32: "U", 34: "I", 35: "P", 37: "L", 38: "J", 40: "K",
	45: "N", 46: "M",
}

var digitKeyNames = map[uint32]string{
	18: "1", 19: "2", 20: "3", 21: "4", 23: "5", 22: "6", 26: "7", 28: "8", 25: "9", 29: "0",
}

// KeyName returns the name of a virtual key code, e.g. "Space", "A", "F5" or
// "Key99" for unknown codes.
func KeyName(keyCode uint32) string {
	if name, ok := specialKeyNames[keyCode]; ok {
		return name
	}
	if name, ok := letterKeyNames[keyCode]; ok {
		return name
	}
	if name, ok := digitKeyNames[keyCode]; ok {
		return name
	}
	return "Key" + strconv.FormatUint(uint64(keyCode), 10)
}

// PrimaryOverride is a manual "primary entry" choice inside one project.
type PrimaryOverride struct {
	ServiceDirectory string `json:"serviceDirectory"`
	ExecutableName   string `json:"executableName"`
}

// IgnoredService is a service the user hid from the list.
type IgnoredService struct {
	ServiceDirectory string `json:"serviceDirectory"`
	ExecutableName   string `json:"executableName"`
	IgnoredAt        string `json:"ignoredAt"`
}

// ManualAssignment assigns the services of one directory to a project root.
type ManualAssignment struct {
	ServiceDirectory string `json:"serviceDirectory"`
	ProjectRoot      string `json:"projectRoot"`
}

// Config is the content of config.json. The JSON schema is the Swift
// PloomiConfig plus the optional "ignoredContainers" key (the Go desktop app
// hides Docker containers by name), so a config.json written by either app
// works in both.
type Config struct {
	Version               int                        `json:"version"`
	Hotkey                HotKeySpec                 `json:"hotkey"`
	LaunchAtLogin         bool                       `json:"launchAtLogin"`
	PrimaryEntryOverrides map[string]PrimaryOverride `json:"primaryEntryOverrides"`
	IgnoredProjects       []string                   `json:"ignoredProjects"`
	Ignored               []IgnoredService           `json:"ignored"`
	ManualAssignments     []ManualAssignment         `json:"manualAssignments"`
	LastOpened            map[string]string          `json:"lastOpened"`
	AIAgentProcessNames   []string                   `json:"aiAgentProcessNames"`
	// IgnoredContainers lists container names hidden from the list. The key is
	// only written when non-empty, so a file without ignored containers stays
	// byte-identical to what the Swift app writes.
	IgnoredContainers []string `json:"ignoredContainers,omitempty"`
}

// DefaultConfig returns the built-in defaults.
func DefaultConfig() Config {
	return Config{
		Version:               1,
		Hotkey:                HotKeySpec{KeyCode: DefaultOptionSpace.KeyCode, Modifiers: append([]string(nil), DefaultOptionSpace.Modifiers...)},
		LaunchAtLogin:         false,
		PrimaryEntryOverrides: map[string]PrimaryOverride{},
		IgnoredProjects:       []string{},
		Ignored:               []IgnoredService{},
		ManualAssignments:     []ManualAssignment{},
		LastOpened:            map[string]string{},
		AIAgentProcessNames:   []string{},
		IgnoredContainers:     []string{},
	}
}

// UnmarshalJSON decodes with the same tolerance as the Swift PloomiConfig:
// unknown keys are ignored, missing or null keys fall back to their default,
// a wrong type anywhere is an error.
func (c *Config) UnmarshalJSON(data []byte) error {
	decoded, err := DecodeConfig(data)
	if err != nil {
		return err
	}
	*c = decoded
	return nil
}

// DecodeConfig decodes a config.json document.
func DecodeConfig(data []byte) (Config, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	if raw == nil {
		return Config{}, errors.New("config: expected a JSON object")
	}

	cfg := DefaultConfig()
	// Keys in CodingKeys order; the first failure aborts the decode.
	if value, ok := raw["version"]; ok && !isJSONNull(value) {
		n, err := decodeJSONInt(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: version: %w", err)
		}
		cfg.Version = n
	}
	if value, ok := raw["hotkey"]; ok && !isJSONNull(value) {
		hotkey, err := decodeHotKeySpec(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: hotkey: %w", err)
		}
		cfg.Hotkey = hotkey.Normalized()
	}
	if value, ok := raw["launchAtLogin"]; ok && !isJSONNull(value) {
		if err := json.Unmarshal(value, &cfg.LaunchAtLogin); err != nil {
			return Config{}, fmt.Errorf("config: launchAtLogin: %w", err)
		}
	}
	if value, ok := raw["primaryEntryOverrides"]; ok && !isJSONNull(value) {
		overrides, err := decodePrimaryOverrides(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: primaryEntryOverrides: %w", err)
		}
		cfg.PrimaryEntryOverrides = overrides
	}
	if value, ok := raw["ignoredProjects"]; ok && !isJSONNull(value) {
		projects, err := decodeStringList(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: ignoredProjects: %w", err)
		}
		cfg.IgnoredProjects = projects
	}
	if value, ok := raw["ignored"]; ok && !isJSONNull(value) {
		ignored, err := decodeIgnoredServices(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: ignored: %w", err)
		}
		cfg.Ignored = ignored
	}
	if value, ok := raw["manualAssignments"]; ok && !isJSONNull(value) {
		assignments, err := decodeManualAssignments(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: manualAssignments: %w", err)
		}
		cfg.ManualAssignments = assignments
	}
	if value, ok := raw["lastOpened"]; ok && !isJSONNull(value) {
		opened, err := decodeStringMap(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: lastOpened: %w", err)
		}
		cfg.LastOpened = opened
	}
	if value, ok := raw["aiAgentProcessNames"]; ok && !isJSONNull(value) {
		names, err := decodeStringList(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: aiAgentProcessNames: %w", err)
		}
		cfg.AIAgentProcessNames = names
	}
	if value, ok := raw["ignoredContainers"]; ok && !isJSONNull(value) {
		names, err := decodeStringList(value)
		if err != nil {
			return Config{}, fmt.Errorf("config: ignoredContainers: %w", err)
		}
		cfg.IgnoredContainers = names
	}
	return cfg, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return string(bytes.TrimSpace(raw)) == "null"
}

// decodeRequiredObject decodes an object and makes sure every required key is present.
func decodeRequiredObject(raw json.RawMessage, keys ...string) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, errors.New("expected a JSON object")
	}
	for _, key := range keys {
		if _, ok := object[key]; !ok {
			return nil, fmt.Errorf("missing key %q", key)
		}
	}
	return object, nil
}

func decodeStringField(object map[string]json.RawMessage, key string) (string, error) {
	var value string
	if err := json.Unmarshal(object[key], &value); err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}
	return value, nil
}

func decodeStringList(raw json.RawMessage) ([]string, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	for i, item := range items {
		if isJSONNull(item) {
			return nil, fmt.Errorf("[%d]: expected a string, found null", i)
		}
		var value string
		if err := json.Unmarshal(item, &value); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out = append(out, value)
	}
	return out, nil
}

func decodeStringMap(raw json.RawMessage) (map[string]string, error) {
	object, err := decodeRequiredObject(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(object))
	for key, item := range object {
		if isJSONNull(item) {
			return nil, fmt.Errorf("%s: expected a string, found null", key)
		}
		var value string
		if err := json.Unmarshal(item, &value); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out[key] = value
	}
	return out, nil
}

// decodeJSONInt mirrors decoding an Int in Swift: 1, 1.0 and 1e2 are all 100-ish
// integral numbers; 1.5, strings and out-of-range values are errors.
func decodeJSONInt(raw json.RawMessage) (int, error) {
	text := strings.TrimSpace(string(raw))
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return int(n), nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || f != math.Trunc(f) || f < math.MinInt64 || f >= math.MaxInt64 {
		return 0, fmt.Errorf("expected an integer, found %s", text)
	}
	return int(f), nil
}

func decodeJSONUint32(raw json.RawMessage) (uint32, error) {
	text := strings.TrimSpace(string(raw))
	if n, err := strconv.ParseUint(text, 10, 32); err == nil {
		return uint32(n), nil
	}
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || f != math.Trunc(f) || f < 0 || f >= math.MaxUint32 {
		return 0, fmt.Errorf("expected an unsigned 32-bit integer, found %s", text)
	}
	return uint32(f), nil
}

func decodeHotKeySpec(raw json.RawMessage) (HotKeySpec, error) {
	object, err := decodeRequiredObject(raw, "keyCode", "modifiers")
	if err != nil {
		return HotKeySpec{}, err
	}
	keyCode, err := decodeJSONUint32(object["keyCode"])
	if err != nil {
		return HotKeySpec{}, fmt.Errorf("keyCode: %w", err)
	}
	modifiers, err := decodeStringList(object["modifiers"])
	if err != nil {
		return HotKeySpec{}, fmt.Errorf("modifiers: %w", err)
	}
	return HotKeySpec{KeyCode: keyCode, Modifiers: modifiers}, nil
}

func decodePrimaryOverrides(raw json.RawMessage) (map[string]PrimaryOverride, error) {
	object, err := decodeRequiredObject(raw)
	if err != nil {
		return nil, err
	}
	out := make(map[string]PrimaryOverride, len(object))
	for key, item := range object {
		fields, err := decodeRequiredObject(item, "serviceDirectory", "executableName")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		override := PrimaryOverride{}
		if override.ServiceDirectory, err = decodeStringField(fields, "serviceDirectory"); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if override.ExecutableName, err = decodeStringField(fields, "executableName"); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		out[key] = override
	}
	return out, nil
}

func decodeIgnoredServices(raw json.RawMessage) ([]IgnoredService, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]IgnoredService, 0, len(items))
	for i, item := range items {
		object, err := decodeRequiredObject(item, "serviceDirectory", "executableName", "ignoredAt")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		var service IgnoredService
		if service.ServiceDirectory, err = decodeStringField(object, "serviceDirectory"); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		if service.ExecutableName, err = decodeStringField(object, "executableName"); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		if service.IgnoredAt, err = decodeStringField(object, "ignoredAt"); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out = append(out, service)
	}
	return out, nil
}

func decodeManualAssignments(raw json.RawMessage) ([]ManualAssignment, error) {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]ManualAssignment, 0, len(items))
	for i, item := range items {
		object, err := decodeRequiredObject(item, "serviceDirectory", "projectRoot")
		if err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		var assignment ManualAssignment
		if assignment.ServiceDirectory, err = decodeStringField(object, "serviceDirectory"); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		if assignment.ProjectRoot, err = decodeStringField(object, "projectRoot"); err != nil {
			return nil, fmt.Errorf("[%d]: %w", i, err)
		}
		out = append(out, assignment)
	}
	return out, nil
}

// Encoded serializes the config exactly like the Swift JSONEncoder with
// [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes], so the file is
// byte-identical no matter which app wrote it.
func (c Config) Encoded() ([]byte, error) {
	stringList := func(items []string) []any {
		out := make([]any, 0, len(items))
		for _, item := range items {
			out = append(out, item)
		}
		return out
	}
	overrides := map[string]any{}
	for key, override := range c.PrimaryEntryOverrides {
		overrides[key] = map[string]any{
			"executableName":   override.ExecutableName,
			"serviceDirectory": override.ServiceDirectory,
		}
	}
	ignored := make([]any, 0, len(c.Ignored))
	for _, service := range c.Ignored {
		ignored = append(ignored, map[string]any{
			"executableName":   service.ExecutableName,
			"ignoredAt":        service.IgnoredAt,
			"serviceDirectory": service.ServiceDirectory,
		})
	}
	assignments := make([]any, 0, len(c.ManualAssignments))
	for _, assignment := range c.ManualAssignments {
		assignments = append(assignments, map[string]any{
			"projectRoot":      assignment.ProjectRoot,
			"serviceDirectory": assignment.ServiceDirectory,
		})
	}
	lastOpened := map[string]any{}
	for key, value := range c.LastOpened {
		lastOpened[key] = value
	}
	tree := map[string]any{
		"version":               c.Version,
		"hotkey":                map[string]any{"keyCode": c.Hotkey.KeyCode, "modifiers": stringList(c.Hotkey.Modifiers)},
		"launchAtLogin":         c.LaunchAtLogin,
		"primaryEntryOverrides": overrides,
		"ignoredProjects":       stringList(c.IgnoredProjects),
		"ignored":               ignored,
		"manualAssignments":     assignments,
		"lastOpened":            lastOpened,
		"aiAgentProcessNames":   stringList(c.AIAgentProcessNames),
	}
	if len(c.IgnoredContainers) > 0 {
		tree["ignoredContainers"] = stringList(c.IgnoredContainers)
	}
	var b strings.Builder
	writeJSONValue(&b, tree, 0)
	return []byte(b.String()), nil
}

// writeJSONValue writes value with Swift-JSONEncoder pretty-printing: two-space
// indentation, `"key" : value`, sorted keys, and an empty container printed
// as "[\n<indent>]" / "{\n<indent>}". indent is the indentation of the value's
// closing bracket.
func writeJSONValue(b *strings.Builder, value any, indent int) {
	writeIndent := func(n int) {
		for i := 0; i < n; i++ {
			b.WriteByte(' ')
		}
	}
	switch v := value.(type) {
	case nil:
		b.WriteString("null")
	case string:
		writeJSONString(b, v)
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int:
		b.WriteString(strconv.Itoa(v))
	case uint32:
		b.WriteString(strconv.FormatUint(uint64(v), 10))
	case []any:
		if len(v) == 0 {
			b.WriteString("[\n")
			writeIndent(indent)
			b.WriteString("]")
			return
		}
		b.WriteString("[\n")
		for i, item := range v {
			writeIndent(indent + 2)
			writeJSONValue(b, item, indent+2)
			if i < len(v)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		writeIndent(indent)
		b.WriteString("]")
	case map[string]any:
		if len(v) == 0 {
			b.WriteString("{\n")
			writeIndent(indent)
			b.WriteString("}")
			return
		}
		b.WriteString("{\n")
		keys := sortedKeys(v)
		for i, key := range keys {
			writeIndent(indent + 2)
			writeJSONString(b, key)
			b.WriteString(" : ")
			writeJSONValue(b, v[key], indent+2)
			if i < len(keys)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		writeIndent(indent)
		b.WriteString("}")
	default:
		// Unknown types cannot occur in the config tree; write null rather than panic.
		b.WriteString("null")
	}
}

var jsonEscapes = map[byte]string{
	'"':  `\"`,
	'\\': `\\`,
	'\b': `\b`,
	'\f': `\f`,
	'\n': `\n`,
	'\r': `\r`,
	'\t': `\t`,
}

// writeJSONString writes a JSON string without escaping "<", ">" and "&",
// matching Foundation (and without escaping "/").
func writeJSONString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if escape, ok := jsonEscapes[c]; ok {
			b.WriteString(escape)
		} else if c < 0x20 {
			b.WriteString(fmt.Sprintf(`\u%04x`, c))
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}

// Timestamps are stored as ISO 8601 with second precision in UTC.

// FormatTimestamp formats a time like Date.ISO8601Format(), e.g. "2026-12-17T02:30:00Z".
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// ParseTimestamp parses an ISO 8601 internet date-time (fractional seconds
// and numeric offsets accepted) and reports whether it succeeded.
func ParseTimestamp(s string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

// Matching rules.

// IsIgnored reports whether the service (working directory + executable name)
// was ignored by the user.
func (c Config) IsIgnored(workingDirectory, executableName string) bool {
	dir := StandardizedPath(workingDirectory)
	for _, service := range c.Ignored {
		if StandardizedPath(service.ServiceDirectory) == dir && service.ExecutableName == executableName {
			return true
		}
	}
	return false
}

// IsIgnoredProject reports whether the project root was ignored by the user.
func (c Config) IsIgnoredProject(root string) bool {
	normalized := StandardizedPath(root)
	for _, project := range c.IgnoredProjects {
		if StandardizedPath(project) == normalized {
			return true
		}
	}
	return false
}

// IsIgnoredContainer reports whether the container (by name) was ignored by
// the user.
func (c Config) IsIgnoredContainer(name string) bool {
	name = trimWhitespace(name)
	for _, ignored := range c.IgnoredContainers {
		if ignored == name {
			return true
		}
	}
	return false
}

// ManualProjectRoot returns the project root manually assigned to the
// working directory, or nil.
func (c Config) ManualProjectRoot(workingDirectory string) *string {
	dir := StandardizedPath(workingDirectory)
	for i := len(c.ManualAssignments) - 1; i >= 0; i-- {
		if StandardizedPath(c.ManualAssignments[i].ServiceDirectory) == dir {
			root := StandardizedPath(c.ManualAssignments[i].ProjectRoot)
			return &root
		}
	}
	return nil
}

// PrimaryOverrideForProjectRoot returns the manual primary-entry override of a
// project, or nil.
func (c Config) PrimaryOverrideForProjectRoot(root string) *PrimaryOverride {
	normalized := StandardizedPath(root)
	if override, ok := c.PrimaryEntryOverrides[normalized]; ok {
		value := override
		return &value
	}
	for key := range c.PrimaryEntryOverrides {
		if StandardizedPath(key) == normalized {
			value := c.PrimaryEntryOverrides[key]
			return &value
		}
	}
	return nil
}

// LastOpenedDateForProjectRoot returns when the project was last opened from
// Ploomi, or nil.
func (c Config) LastOpenedDateForProjectRoot(root string) *time.Time {
	normalized := StandardizedPath(root)
	if value, ok := c.LastOpened[normalized]; ok {
		if t, ok := ParseTimestamp(value); ok {
			return &t
		}
		return nil
	}
	for key, value := range c.LastOpened {
		if StandardizedPath(key) == normalized {
			if t, ok := ParseTimestamp(value); ok {
				return &t
			}
			return nil
		}
	}
	return nil
}

// clone returns a copy that shares no maps or slices with c.
func (c Config) clone() Config {
	out := c
	// slices.Clone 和 maps.Clone 会保留“非 nil 的空列表/空 map”，
	// 这样 Current() 拿到的和原来的配置一样不会在 JSON 里变成 null。
	out.Hotkey.Modifiers = slices.Clone(c.Hotkey.Modifiers)
	out.PrimaryEntryOverrides = maps.Clone(c.PrimaryEntryOverrides)
	out.IgnoredProjects = slices.Clone(c.IgnoredProjects)
	out.Ignored = slices.Clone(c.Ignored)
	out.ManualAssignments = slices.Clone(c.ManualAssignments)
	out.LastOpened = maps.Clone(c.LastOpened)
	out.AIAgentProcessNames = slices.Clone(c.AIAgentProcessNames)
	out.IgnoredContainers = slices.Clone(c.IgnoredContainers)
	return out
}

// ConfigStore reads and writes config.json. A corrupt file is renamed to a
// backup and rebuilt from defaults; every change is written atomically. All
// methods are safe for concurrent use.
type ConfigStore struct {
	mu           sync.Mutex
	path         string // "" means in-memory only
	config       Config
	now          func() time.Time
	persistError error
}

// ConfigFileName is the file name inside the config directory.
const ConfigFileName = "config.json"

// DefaultConfigPath returns the path of config.json:
// $PLOOMI_CONFIG_DIR/config.json when that variable is set (and non-empty),
// otherwise ~/Library/Application Support/Ploomi/config.json.
func DefaultConfigPath() string {
	if dir := strings.TrimSpace(os.Getenv("PLOOMI_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, ConfigFileName)
	}
	home := homeDirectory()
	if home == "" {
		home = "/"
	}
	return filepath.Join(home, "Library", "Application Support", "Ploomi", ConfigFileName)
}

// OpenConfigStore loads the config at path, creating it when missing and
// recovering from a corrupt file (see ConfigStore). An error is returned only
// when the file could not be created or written; the returned store is still
// usable in that case. An empty path opens an in-memory store.
func OpenConfigStore(path string) (*ConfigStore, error) {
	store := &ConfigStore{path: path, config: DefaultConfig(), now: time.Now}
	if path != "" {
		config, err := loadOrCreateConfig(path, store.now)
		store.config = config
		if err != nil {
			store.persistError = err
		}
		return store, err
	}
	return store, nil
}

// NewInMemoryConfigStore returns a store that never touches the disk.
func NewInMemoryConfigStore() *ConfigStore {
	store, _ := OpenConfigStore("")
	return store
}

// Path returns the file backing the store ("" for an in-memory store).
func (s *ConfigStore) Path() string {
	return s.path
}

func loadOrCreateConfig(path string, now func() time.Time) (Config, error) {
	if !fileExists(path) {
		fresh := DefaultConfig()
		return fresh, writeConfigFile(fresh, path)
	}
	if data, err := os.ReadFile(path); err == nil {
		if config, err := DecodeConfig(data); err == nil {
			return config, nil
		}
	}
	// Unreadable, invalid JSON or a wrong field type: back it up and rebuild.
	backupConfigFile(path, now())
	fresh := DefaultConfig()
	return fresh, writeConfigFile(fresh, path)
}

// backupConfigFile renames config.json to config.json.bak-<timestamp>.
func backupConfigFile(path string, now time.Time) {
	stamp := strings.ReplaceAll(FormatTimestamp(now), ":", "-")
	_ = os.Rename(path, filepath.Join(filepath.Dir(path), ConfigFileName+".bak-"+stamp))
}

// writeConfigFile creates the directory and writes the config atomically.
func writeConfigFile(config Config, path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	data, err := config.Encoded()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+ConfigFileName+"-*.tmp")
	if err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return fmt.Errorf("write config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

// Current returns a copy of the configuration.
func (s *ConfigStore) Current() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.config.clone()
}

// PersistError returns the error of the most recent failed write, if any.
func (s *ConfigStore) PersistError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistError
}

func (s *ConfigStore) persistLocked() {
	if s.path == "" {
		return
	}
	s.persistError = writeConfigFile(s.config, s.path)
}

func (s *ConfigStore) update(mutate func(config *Config)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mutate(&s.config)
	s.persistLocked()
}

// SetHotkey stores the normalized hotkey.
func (s *ConfigStore) SetHotkey(spec HotKeySpec) {
	s.update(func(config *Config) {
		config.Hotkey = spec.Normalized()
	})
}

// SetLaunchAtLogin records whether the app should launch at login.
func (s *ConfigStore) SetLaunchAtLogin(enabled bool) {
	s.update(func(config *Config) {
		config.LaunchAtLogin = enabled
	})
}

// SetPrimaryOverride records the manual primary entry of a project.
func (s *ConfigStore) SetPrimaryOverride(projectRoot, serviceDirectory, executableName string) {
	root := StandardizedPath(projectRoot)
	s.update(func(config *Config) {
		config.PrimaryEntryOverrides[root] = PrimaryOverride{
			ServiceDirectory: serviceDirectory,
			ExecutableName:   executableName,
		}
	})
}

// ClearPrimaryOverride removes the manual primary entry of a project.
func (s *ConfigStore) ClearPrimaryOverride(projectRoot string) {
	root := StandardizedPath(projectRoot)
	s.update(func(config *Config) {
		for key := range config.PrimaryEntryOverrides {
			if StandardizedPath(key) == root {
				delete(config.PrimaryEntryOverrides, key)
			}
		}
	})
}

// IgnoreService hides a service (working directory + executable name).
func (s *ConfigStore) IgnoreService(serviceDirectory, executableName string) {
	dir := StandardizedPath(serviceDirectory)
	s.update(func(config *Config) {
		for _, service := range config.Ignored {
			if StandardizedPath(service.ServiceDirectory) == dir && service.ExecutableName == executableName {
				return
			}
		}
		config.Ignored = append(config.Ignored, IgnoredService{
			ServiceDirectory: dir,
			ExecutableName:   executableName,
			IgnoredAt:        FormatTimestamp(s.now()),
		})
	})
}

// UnignoreService stops hiding a service.
func (s *ConfigStore) UnignoreService(serviceDirectory, executableName string) {
	dir := StandardizedPath(serviceDirectory)
	s.update(func(config *Config) {
		kept := config.Ignored[:0]
		for _, service := range config.Ignored {
			if StandardizedPath(service.ServiceDirectory) == dir && service.ExecutableName == executableName {
				continue
			}
			kept = append(kept, service)
		}
		config.Ignored = kept
	})
}

// IgnoreProject hides every service of a project.
func (s *ConfigStore) IgnoreProject(root string) {
	normalized := StandardizedPath(root)
	s.update(func(config *Config) {
		for _, project := range config.IgnoredProjects {
			if StandardizedPath(project) == normalized {
				return
			}
		}
		config.IgnoredProjects = append(config.IgnoredProjects, normalized)
	})
}

// UnignoreProject stops hiding a project.
func (s *ConfigStore) UnignoreProject(root string) {
	normalized := StandardizedPath(root)
	s.update(func(config *Config) {
		kept := config.IgnoredProjects[:0]
		for _, project := range config.IgnoredProjects {
			if StandardizedPath(project) == normalized {
				continue
			}
			kept = append(kept, project)
		}
		config.IgnoredProjects = kept
	})
}

// IgnoreContainer hides a container by name.
func (s *ConfigStore) IgnoreContainer(name string) {
	name = trimWhitespace(name)
	if name == "" {
		return
	}
	s.update(func(config *Config) {
		if config.IsIgnoredContainer(name) {
			return
		}
		config.IgnoredContainers = append(config.IgnoredContainers, name)
	})
}

// UnignoreContainer stops hiding a container.
func (s *ConfigStore) UnignoreContainer(name string) {
	name = trimWhitespace(name)
	s.update(func(config *Config) {
		kept := config.IgnoredContainers[:0]
		for _, ignored := range config.IgnoredContainers {
			if ignored == name {
				continue
			}
			kept = append(kept, ignored)
		}
		config.IgnoredContainers = kept
	})
}

// AssignManual assigns the services of a directory to a project root,
// replacing an earlier assignment for that directory.
func (s *ConfigStore) AssignManual(serviceDirectory, projectRoot string) {
	dir := StandardizedPath(serviceDirectory)
	root := StandardizedPath(projectRoot)
	s.update(func(config *Config) {
		kept := config.ManualAssignments[:0]
		for _, assignment := range config.ManualAssignments {
			if StandardizedPath(assignment.ServiceDirectory) == dir {
				continue
			}
			kept = append(kept, assignment)
		}
		config.ManualAssignments = append(kept, ManualAssignment{ServiceDirectory: dir, ProjectRoot: root})
	})
}

// UnassignManual removes the manual assignment of a directory.
func (s *ConfigStore) UnassignManual(serviceDirectory string) {
	dir := StandardizedPath(serviceDirectory)
	s.update(func(config *Config) {
		kept := config.ManualAssignments[:0]
		for _, assignment := range config.ManualAssignments {
			if StandardizedPath(assignment.ServiceDirectory) == dir {
				continue
			}
			kept = append(kept, assignment)
		}
		config.ManualAssignments = kept
	})
}

// RecordOpened records that a project was opened. A zero date means now.
func (s *ConfigStore) RecordOpened(projectRoot string, date time.Time) {
	root := StandardizedPath(projectRoot)
	s.mu.Lock()
	defer s.mu.Unlock()
	if date.IsZero() {
		date = s.now()
	}
	s.config.LastOpened[root] = FormatTimestamp(date)
	s.persistLocked()
}

// SetAIProcessNames replaces the additional AI agent process names: trimmed,
// without empties, deduplicated case-insensitively (first spelling kept).
func (s *ConfigStore) SetAIProcessNames(names []string) {
	s.update(func(config *Config) {
		seen := map[string]bool{}
		cleaned := []string{}
		for _, raw := range names {
			name := trimWhitespaceAndNewlines(raw)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if !seen[key] {
				seen[key] = true
				cleaned = append(cleaned, name)
			}
		}
		config.AIAgentProcessNames = cleaned
	})
}
