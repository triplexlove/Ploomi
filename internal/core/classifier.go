package core

import "strings"

// Classifier applies the exclusion rules: processes living in App bundles or
// system directories never make it into the list.
type Classifier struct {
	Rules ClassifierRules
	// homePath is the standardized home directory ("" when unknown).
	homePath string
}

// NewClassifier builds a classifier. homePath may be "" when the home
// directory is unknown.
func NewClassifier(rules ClassifierRules, homePath string) Classifier {
	return Classifier{Rules: rules, homePath: StandardizedPath(homePath)}
}

// bundleMarkers mark App-bundle paths, including the intermediate paths the
// system clones for code signing.
var bundleMarkers = []string{".code_sign_clone", ".app/Contents/", ".app.bundle/Contents/"}

// IsExcludedProcess is the second gate: it excludes processes running from
// App bundles and system directories.
func (c Classifier) IsExcludedProcess(record *ProcessRecord) bool {
	if record == nil {
		return false
	}
	exe := record.ExecutablePath
	if exe != "" && c.IsExcludedPath(exe) {
		return true
	}
	for _, marker := range bundleMarkers {
		if strings.Contains(exe, marker) {
			return true
		}
	}
	// argv[0] often keeps the original executable path (e.g. /Applications/Google Chrome.app/...).
	if len(record.Arguments) > 0 {
		argv0 := record.Arguments[0]
		if c.IsExcludedPath(argv0) {
			return true
		}
		for _, marker := range bundleMarkers {
			if strings.Contains(argv0, marker) {
				return true
			}
		}
	}
	// Some protected processes hide their executable path: fall back to the working directory.
	if exe == "" && record.WorkingDirectory != "" {
		return c.IsExcludedPath(record.WorkingDirectory)
	}
	return false
}

// IsExcludedPath is the prefix-only variant, convenient for unit tests.
func (c Classifier) IsExcludedPath(path string) bool {
	if path == "" {
		return false
	}
	for _, prefix := range c.Rules.ExcludedExecutablePrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	for _, relative := range c.Rules.ExcludedHomePrefixes {
		full := c.homePath + "/" + relative
		if strings.HasSuffix(c.homePath, "/") {
			full = c.homePath + relative
		}
		if strings.HasPrefix(path, full) {
			return true
		}
	}
	return false
}

// IsKnownNonWebProcess reports whether the process is a known non-web service
// (database, cache); those are skipped without probing.
func (c Classifier) IsKnownNonWebProcess(executableName string) bool {
	lower := strings.ToLower(executableName)
	for _, name := range c.Rules.NonWebProcessNames {
		if name == lower {
			return true
		}
	}
	return false
}
