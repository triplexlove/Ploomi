package core

import "strings"

// ProjectResolver finds the project root of a working directory: manual
// assignment -> git root -> nearest marker directory -> the working directory
// itself. Boundary directories (home, /, /tmp) are never roots.
type ProjectResolver struct {
	Rules ClassifierRules
	// homePath is the standardized home directory ("" when unknown).
	homePath string
}

func NewProjectResolver(rules ClassifierRules, homePath string) ProjectResolver {
	return ProjectResolver{Rules: rules, homePath: StandardizedPath(homePath)}
}

// Resolve returns the project root of workingDirectory, or nil when it cannot
// be classified. manualAssignments may be nil; the last matching one wins.
func (r ProjectResolver) Resolve(workingDirectory string, manualAssignments []ManualAssignment) *string {
	if workingDirectory == "" {
		return nil
	}
	cwd := StandardizedPath(workingDirectory)

	for i := len(manualAssignments) - 1; i >= 0; i-- {
		if StandardizedPath(manualAssignments[i].ServiceDirectory) == cwd {
			root := StandardizedPath(manualAssignments[i].ProjectRoot)
			if r.IsExcludedRoot(root) {
				return nil
			}
			return &root
		}
	}

	maxLevels := max(0, r.Rules.MaxProjectRootLevels)

	// 1. git root
	if gitRoot, ok := findUp(cwd, maxLevels, func(dir string) bool {
		return fileExists(joinPath(dir, ".git"))
	}); ok {
		if r.IsExcludedRoot(gitRoot) {
			return nil
		}
		return &gitRoot
	}

	// 2. Nearest marker directory
	if markerRoot, ok := findUp(cwd, maxLevels, func(dir string) bool {
		for _, marker := range r.Rules.ProjectMarkers {
			if fileExists(joinPath(dir, marker)) {
				return true
			}
		}
		return false
	}); ok {
		if r.IsExcludedRoot(markerRoot) {
			return nil
		}
		return &markerRoot
	}

	// 3. The working directory itself (temporary project)
	if r.IsExcludedRoot(cwd) {
		return nil
	}
	return &cwd
}

// RelativeDirectory returns the path of workingDirectory inside projectRoot
// ("" when they are the same). When the working directory is not inside the
// root, only its last component is returned.
func (r ProjectResolver) RelativeDirectory(workingDirectory, projectRoot string) string {
	cwd := StandardizedPath(workingDirectory)
	root := StandardizedPath(projectRoot)
	if cwd == root {
		return ""
	}
	prefix := root
	if !strings.HasSuffix(root, "/") {
		prefix += "/"
	}
	if strings.HasPrefix(cwd, prefix) {
		return cwd[len(prefix):]
	}
	return lastPathComponent(cwd)
}

// IsExcludedRoot reports whether the path is a boundary directory that must
// never be a project root: /, the home directory, /tmp, /private/tmp, /private/var.
func (r ProjectResolver) IsExcludedRoot(path string) bool {
	p := StandardizedPath(path)
	excluded := []string{"/", r.homePath, "/tmp", "/private/tmp", "/private/var"}
	for _, candidate := range excluded {
		if StandardizedPath(candidate) == p {
			return true
		}
	}
	return false
}

// findUp walks from start towards "/" (at most maxLevels levels up) and
// returns the first directory for which check is true.
func findUp(start string, maxLevels int, check func(dir string) bool) (string, bool) {
	current := start
	level := 0
	for {
		if check(current) {
			return current, true
		}
		if current == "/" || level >= maxLevels {
			return "", false
		}
		parent := deletingLastPathComponent(current)
		if parent == current || parent == "" {
			return "", false
		}
		current = parent
		level++
	}
}

func joinPath(directory, component string) string {
	if strings.HasSuffix(directory, "/") {
		return directory + component
	}
	return directory + "/" + component
}
