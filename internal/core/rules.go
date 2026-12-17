package core

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// FrameworkRule describes how to recognise one development framework.
type FrameworkRule struct {
	Name string `json:"name"`
	// IsFrontend marks frontend dev servers, which win primary-entry selection.
	IsFrontend    bool     `json:"isFrontend"`
	CommandTokens []string `json:"commandTokens"`
	ResponseHints []string `json:"responseHints"`
	Dependencies  []string `json:"dependencies"`
}

// ClassifierRules is the rule set embedded as ClassifierRules.json. The JSON
// tags match the keys of the Swift ClassifierRules.
type ClassifierRules struct {
	ExcludedExecutablePrefixes []string          `json:"excludedExecutablePrefixes"`
	ExcludedHomePrefixes       []string          `json:"excludedHomePrefixes"`
	NonWebProcessNames         []string          `json:"nonWebProcessNames"`
	AIAgentProcessNames        []string          `json:"aiAgentProcessNames"`
	ProjectMarkers             []string          `json:"projectMarkers"`
	Frameworks                 []FrameworkRule   `json:"frameworks"`
	RuntimeNames               map[string]string `json:"runtimeNames"`
	MaxProjectRootLevels       int               `json:"maxProjectRootLevels"`
	MaxAncestorLevels          int               `json:"maxAncestorLevels"`
}

//go:embed ClassifierRules.json
var defaultRulesJSON []byte

var rulesKeys = []string{
	"excludedExecutablePrefixes", "excludedHomePrefixes", "nonWebProcessNames",
	"aiAgentProcessNames", "projectMarkers", "frameworks", "runtimeNames",
	"maxProjectRootLevels", "maxAncestorLevels",
}

var frameworkRuleKeys = []string{"name", "isFrontend", "commandTokens", "responseHints", "dependencies"}

// LoadDefaultRules decodes the embedded ClassifierRules.json.
func LoadDefaultRules() (ClassifierRules, error) {
	return DecodeRules(defaultRulesJSON)
}

// DecodeRules decodes a ClassifierRules document. As with Swift's synthesized
// Codable initializers, every key of the rule set and of every framework rule
// must be present and correctly typed.
func DecodeRules(data []byte) (ClassifierRules, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return ClassifierRules{}, fmt.Errorf("classifier rules: %w", err)
	}
	if raw == nil {
		return ClassifierRules{}, errors.New("classifier rules: expected a JSON object")
	}
	missing := func(keys []string, raw map[string]json.RawMessage) (string, bool) {
		for _, key := range keys {
			value, ok := raw[key]
			if !ok || string(value) == "null" {
				return key, true
			}
		}
		return "", false
	}
	if key, bad := missing(rulesKeys, raw); bad {
		return ClassifierRules{}, fmt.Errorf("classifier rules: missing key %q", key)
	}
	var frameworks []map[string]json.RawMessage
	if err := json.Unmarshal(raw["frameworks"], &frameworks); err != nil {
		return ClassifierRules{}, fmt.Errorf("classifier rules: frameworks: %w", err)
	}
	for i, framework := range frameworks {
		if key, bad := missing(frameworkRuleKeys, framework); bad {
			return ClassifierRules{}, fmt.Errorf("classifier rules: frameworks[%d]: missing key %q", i, key)
		}
	}
	var rules ClassifierRules
	if err := json.Unmarshal(data, &rules); err != nil {
		return ClassifierRules{}, fmt.Errorf("classifier rules: %w", err)
	}
	return rules, nil
}

// isZero reports whether no rules were supplied at all (zero value).
func (r ClassifierRules) isZero() bool {
	return len(r.ProjectMarkers) == 0 && len(r.Frameworks) == 0 && len(r.RuntimeNames) == 0
}

// BuiltInDefaultRules is the fallback compiled into the binary, identical to
// ClassifierRules.builtInDefault in Rules.swift (which is smaller than the
// JSON resource).
func BuiltInDefaultRules() ClassifierRules {
	return ClassifierRules{
		ExcludedExecutablePrefixes: []string{
			"/System/", "/Applications/", "/Library/", "/usr/libexec/", "/usr/sbin/", "/sbin/",
		},
		ExcludedHomePrefixes: []string{"Library/"},
		NonWebProcessNames:   []string{"postgres", "postmaster", "redis-server", "mysqld", "mariadbd", "mongod", "memcached"},
		AIAgentProcessNames:  []string{"zcode-cli", "opencode", "claude", "codex", "cursor-agent"},
		ProjectMarkers: []string{
			"package.json", "go.mod", "pyproject.toml", "requirements.txt", "Cargo.toml",
			"pom.xml", "composer.json", "Gemfile", "Package.swift",
			"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml",
		},
		Frameworks: []FrameworkRule{
			{Name: "Vite", IsFrontend: true, CommandTokens: []string{"vite"}, ResponseHints: []string{"/@vite/client"}, Dependencies: []string{"vite"}},
			{Name: "Next.js", IsFrontend: true, CommandTokens: []string{"next"}, ResponseHints: []string{"__next"}, Dependencies: []string{"next"}},
			{Name: "Nuxt", IsFrontend: true, CommandTokens: []string{"nuxt"}, ResponseHints: []string{"__nuxt"}, Dependencies: []string{"nuxt"}},
			{Name: "Astro", IsFrontend: true, CommandTokens: []string{"astro"}, ResponseHints: []string{"astro-island"}, Dependencies: []string{"astro"}},
			{Name: "SvelteKit", IsFrontend: true, CommandTokens: []string{"svelte-kit"}, ResponseHints: []string{"__sveltekit"}, Dependencies: []string{"@sveltejs/kit"}},
		},
		RuntimeNames: map[string]string{
			"node": "Node", "bun": "Bun", "deno": "Deno", "python": "Python", "python3": "Python",
			"ruby": "Ruby", "php": "PHP", "java": "Java", "go": "Go",
		},
		MaxProjectRootLevels: 6,
		MaxAncestorLevels:    16,
	}
}

// lowerSet returns the lower-cased copy of names (order kept, no dedupe).
func lowerAll(names []string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = strings.ToLower(name)
	}
	return out
}

// sortedKeys returns the keys of a string map in ascending order, so that
// iteration is deterministic (Go map order is random; Swift's is unordered too).
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
