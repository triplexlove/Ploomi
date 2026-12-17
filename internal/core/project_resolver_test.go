package core

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// Port of ProjectResolverTests.

func newTestResolver(t *testing.T) (ProjectResolver, string) {
	t.Helper()
	temp := t.TempDir()
	home := mkdirTest(t, temp, "home")
	return NewProjectResolver(BuiltInDefaultRules(), home), temp
}

func TestProjectResolverGitRootWins(t *testing.T) {
	resolver, temp := newTestResolver(t)
	// The git root has no marker at all; a package.json deeper down does not matter.
	mkdirTest(t, temp, "repo/.git")
	mkdirTest(t, temp, "repo/frontend/src")
	touchTestFile(t, temp, "repo/frontend/package.json")

	want := StandardizedPath(filepath.Join(temp, "repo"))
	if got := resolver.Resolve(filepath.Join(temp, "repo/frontend/src"), nil); got == nil || *got != want {
		t.Errorf("Resolve = %s, want %s", stringPtrValue(got), want)
	}
	if got := resolver.RelativeDirectory(filepath.Join(temp, "repo/frontend"), filepath.Join(temp, "repo")); got != "frontend" {
		t.Errorf("RelativeDirectory = %q, want frontend", got)
	}
}

func TestProjectResolverMarkerDirectoryWithoutGit(t *testing.T) {
	resolver, temp := newTestResolver(t)
	touchTestFile(t, temp, "acme-web/package.json")
	mkdirTest(t, temp, "acme-web/server")

	want := StandardizedPath(filepath.Join(temp, "acme-web"))
	if got := resolver.Resolve(filepath.Join(temp, "acme-web/server"), nil); got == nil || *got != want {
		t.Errorf("Resolve = %s, want %s", stringPtrValue(got), want)
	}
	if got := resolver.RelativeDirectory(filepath.Join(temp, "acme-web"), filepath.Join(temp, "acme-web")); got != "" {
		t.Errorf("RelativeDirectory = %q, want empty", got)
	}
}

func TestProjectResolverTemporaryProjectUsesWorkingDirectory(t *testing.T) {
	resolver, temp := newTestResolver(t)
	mkdirTest(t, temp, "tmp-project/src")
	want := StandardizedPath(filepath.Join(temp, "tmp-project/src"))
	if got := resolver.Resolve(filepath.Join(temp, "tmp-project/src"), nil); got == nil || *got != want {
		t.Errorf("Resolve = %s, want %s", stringPtrValue(got), want)
	}
}

func TestProjectResolverBoundaryDirectoriesNeverProjectRoots(t *testing.T) {
	resolver, temp := newTestResolver(t)
	// The home directory is never a project root, even without markers -> unclassified.
	for _, dir := range []string{filepath.Join(temp, "home"), "/", "/tmp", "/private/tmp", "/private/var"} {
		if got := resolver.Resolve(dir, nil); got != nil {
			t.Errorf("Resolve(%q) = %q, want nil", dir, *got)
		}
		if !resolver.IsExcludedRoot(dir) {
			t.Errorf("IsExcludedRoot(%q) = false, want true", dir)
		}
	}
	if got := resolver.Resolve("", nil); got != nil {
		t.Error("Resolve(\"\") should be nil")
	}
	if resolver.IsExcludedRoot(filepath.Join(temp, "home", "sub")) {
		t.Error("a directory below home must be allowed as a root")
	}
}

func TestProjectResolverManualAssignmentTakesPriority(t *testing.T) {
	resolver, temp := newTestResolver(t)
	mkdirTest(t, temp, "repo/.git")
	mkdirTest(t, temp, "scratch/service")
	want := StandardizedPath(filepath.Join(temp, "repo"))
	assignment := ManualAssignment{ServiceDirectory: filepath.Join(temp, "scratch/service"), ProjectRoot: filepath.Join(temp, "repo")}
	if got := resolver.Resolve(filepath.Join(temp, "scratch/service"), []ManualAssignment{assignment}); got == nil || *got != want {
		t.Errorf("Resolve(manual) = %s, want %s", stringPtrValue(got), want)
	}
	// The last matching assignment wins; an assignment to an excluded root stays unclassified.
	other := ManualAssignment{ServiceDirectory: filepath.Join(temp, "scratch/service"), ProjectRoot: filepath.Join(temp, "home")}
	if got := resolver.Resolve(filepath.Join(temp, "scratch/service"), []ManualAssignment{assignment, other}); got != nil {
		t.Errorf("Resolve(manual to home) = %q, want nil", *got)
	}
}

func TestProjectResolverRespectsLevelLimit(t *testing.T) {
	resolver, temp := newTestResolver(t)
	deep := mkdirTest(t, temp, "a/b/c/d/e/f/g/h")
	touchTestFile(t, temp, "a/.git")
	// cwd is 8 levels below the git root: more than maxProjectRootLevels (6).
	if got := resolver.Resolve(deep, nil); got == nil || *got != StandardizedPath(deep) {
		t.Errorf("Resolve(deep) = %s, want the working directory itself", stringPtrValue(got))
	}
}

// StandardizedPath mirrors URL(fileURLWithPath:).standardizedFileURL.

func TestStandardizedPath(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("mirrors Foundation's macOS path standardization")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	cwd, _ := os.Getwd()
	temp := t.TempDir()

	cases := []struct{ in, want string }{
		{"", ""},
		{"/a/./b", "/a/b"},
		{"/a/../b", "/b"},
		{"/a//b", "/a/b"},
		{"/a/b/", "/a/b"},
		{"/a/b///", "/a/b"},
		{"/", "/"},
		{"//", "/"},
		{"/a/..", "/"},
		{"/..", "/"},
		{"/a/../../b", "/b"},
		{"//tmp/x", "/tmp/x"},
		{"/private", "/private"},
		{"/private/", "/private"},
		{"/private/Users", "/private/Users"},
		{"/private/opt", "/private/opt"},
		{"/private/tmp2", "/private/tmp2"},
		{"/privateetc", "/privateetc"},
		// /private is stripped only in front of var/tmp/etc and only when the result exists.
		{"/private/tmp", "/tmp"},
		{"/private/etc", "/etc"},
		{"/private/var", "/var"},
		{"/private/etc/hosts", "/etc/hosts"},
		{"/private/var/tmp/../log", "/var/log"},
		{"/private/var/folders/..", "/var"},
		{"/private/var/nonexistent-xyz", "/private/var/nonexistent-xyz"},
		{"/private/tmp/nonexistent-xyz", "/private/tmp/nonexistent-xyz"},
		{"/private/" + trimLeadingSlash(temp), temp},
		{temp + "/", temp},
		{"~/x", home + "/x"},
		{"~", home},
		{"relative/path", StandardizedPath(filepath.Join(cwd, "relative/path"))},
	}
	for _, c := range cases {
		if got := StandardizedPath(c.in); got != c.want {
			t.Errorf("StandardizedPath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func trimLeadingSlash(p string) string {
	if len(p) > 0 && p[0] == '/' {
		return p[1:]
	}
	return p
}

// Finder-style comparison used for the final project ordering.

func TestCompareLocalized(t *testing.T) {
	ordered := [][]string{
		{"Alpha", "Beta"},
		{"alpha", "Beta"},
		{"file2", "file10"},
		{"file9", "file10"},
		{"a2b", "a10b"},
		{"apple", "Zeta"}, // 不分大小写
		{"cafe", "café"},  // diacritics ignored, then byte order
		{"01", "1"},       // numerically equal, then byte order
	}
	for _, pair := range ordered {
		if compareLocalized(pair[0], pair[1]) >= 0 {
			t.Errorf("compareLocalized(%q, %q) should be < 0", pair[0], pair[1])
		}
		if compareLocalized(pair[1], pair[0]) <= 0 {
			t.Errorf("compareLocalized(%q, %q) should be > 0", pair[1], pair[0])
		}
	}
	if compareLocalized("same", "same") != 0 {
		t.Error("equal strings should compare 0")
	}
}
