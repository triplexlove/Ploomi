package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Labeler produces service labels and recognises frameworks.
type Labeler struct {
	Rules ClassifierRules
}

func NewLabeler(rules ClassifierRules) Labeler {
	return Labeler{Rules: rules}
}

// scriptSuffixes mark a process that runs a local custom script; such a
// process must not inherit the frontend framework of its project.
var scriptSuffixes = []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".jsx", ".tsx", ".py", ".rb", ".php"}

// runtimePrefixKeys are the runtimeNames keys that also match by prefix
// ("python3.12" -> Python). Other keys only match exactly.
var runtimePrefixKeys = map[string]bool{"python": true, "python3": true, "node": true, "ruby": true, "php": true}

// DetectFramework recognises the development framework of a process using
// three tiers of signals: process command line, HTTP response signature
// (probe may be nil), then dependency declarations in the working directory.
// It returns nil when nothing matches.
func (l Labeler) DetectFramework(record *ProcessRecord, probe *ProbeInfo) *string {
	var rec ProcessRecord
	if record != nil {
		rec = *record
	}
	exeLower := strings.ToLower(rec.ExecutableName())

	// 1. Command line
	args := lowerAll(rec.Arguments)
	for i := range l.Rules.Frameworks {
		rule := &l.Rules.Frameworks[i]
		tokens := lowerAll(rule.CommandTokens)
		if len(tokens) == 0 {
			continue
		}
		if containsString(tokens, exeLower) {
			return stringPtr(rule.Name)
		}
		for _, arg := range args {
			for _, part := range splitPathComponents(arg) {
				if containsString(tokens, part) {
					return stringPtr(rule.Name)
				}
			}
		}
	}

	// 2. HTTP response signature
	if probe != nil && probe.Responded {
		lower := strings.ToLower(probe.signature)
		for i := range l.Rules.Frameworks {
			rule := &l.Rules.Frameworks[i]
			for _, hint := range rule.ResponseHints {
				if hint != "" && strings.Contains(lower, strings.ToLower(hint)) {
					return stringPtr(rule.Name)
				}
			}
		}
	}

	// 3. Dependency declarations. Skipped when the process explicitly runs a
	// local custom script, so a backend is not labelled with the frontend
	// framework declared in the same project.
	hasCustomScript := false
	if len(rec.Arguments) > 1 {
		for _, argument := range rec.Arguments[1:] {
			lower := strings.ToLower(argument)
			if strings.Contains(lower, "node_modules/") {
				continue
			}
			base := lastPathComponent(lower)
			for _, suffix := range scriptSuffixes {
				if strings.HasSuffix(base, suffix) {
					hasCustomScript = true
					break
				}
			}
			if hasCustomScript {
				break
			}
		}
	}
	if !hasCustomScript && rec.WorkingDirectory != "" {
		if deps := DependencyNames(rec.WorkingDirectory); deps != nil {
			lower := make(map[string]bool, len(deps))
			for _, dep := range deps {
				lower[strings.ToLower(dep)] = true
			}
			for i := range l.Rules.Frameworks {
				rule := &l.Rules.Frameworks[i]
				for _, dep := range rule.Dependencies {
					if lower[strings.ToLower(dep)] {
						return stringPtr(rule.Name)
					}
				}
			}
		}
	}

	return nil
}

// RuntimeName returns the display name of the runtime an executable belongs
// to ("node" -> "Node", "python3.12" -> "Python"), or nil when unknown.
func (l Labeler) RuntimeName(executableName string) *string {
	lower := strings.ToLower(executableName)
	if value, ok := l.Rules.RuntimeNames[lower]; ok {
		return stringPtr(value)
	}
	for _, key := range sortedKeys(l.Rules.RuntimeNames) {
		lowerKey := strings.ToLower(key)
		if runtimePrefixKeys[lowerKey] && strings.HasPrefix(lower, lowerKey) {
			return stringPtr(l.Rules.RuntimeNames[key])
		}
	}
	return nil
}

// RuntimeKey returns the canonical lower-cased runtime key of an executable
// name ("Node" -> "node", "PHP" -> "php"), or "" when the runtime is unknown.
func (l Labeler) RuntimeKey(executableName string) string {
	if name := l.RuntimeName(executableName); name != nil {
		return strings.ToLower(*name)
	}
	return ""
}

// Label builds the service label: "<relativeDirectory> · <name>" where name
// is the framework, else the runtime display name, else the executable name.
func (l Labeler) Label(relativeDirectory string, executableName string, framework *string) string {
	name := executableName
	if runtime := l.RuntimeName(executableName); runtime != nil {
		name = *runtime
	}
	if framework != nil {
		name = *framework
	}
	if relativeDirectory == "" {
		return name
	}
	return relativeDirectory + " · " + name
}

// dependencyKeys are the package.json sections that declare dependencies.
var dependencyKeys = []string{"dependencies", "devDependencies", "peerDependencies", "optionalDependencies"}

// DependencyNames reads the dependency names declared in <directory>/package.json.
// It returns nil when the file is missing or is not a JSON object.
func DependencyNames(directory string) []string {
	if directory == "" {
		return nil
	}
	data, err := os.ReadFile(filepath.Join(directory, "package.json"))
	if err != nil {
		return nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(data, &object) != nil || object == nil {
		return nil
	}
	var names []string
	for _, key := range dependencyKeys {
		var dict map[string]json.RawMessage
		if json.Unmarshal(object[key], &dict) == nil && dict != nil {
			names = append(names, sortedKeys(dict)...)
		}
	}
	return names
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// splitPathComponents splits on "/" and omits empty components, like
// String.split(separator: "/").
func splitPathComponents(p string) []string {
	parts := strings.Split(p, "/")
	out := parts[:0]
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func stringPtr(s string) *string { return &s }
