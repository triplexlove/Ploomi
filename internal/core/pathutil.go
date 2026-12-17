package core

import (
	"cmp"
	"os"
	"os/user"
	"path"
	"strings"
	"unicode"
)

// trimWhitespace mirrors String.trimmingCharacters(in: .whitespaces):
// spaces and tabs only, not line breaks.
func trimWhitespace(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r == '\t' || unicode.Is(unicode.Zs, r)
	})
}

// trimWhitespaceAndNewlines mirrors trimmingCharacters(in: .whitespacesAndNewlines).
func trimWhitespaceAndNewlines(s string) string {
	return strings.TrimSpace(s)
}

// lastPathComponent mirrors NSString.lastPathComponent.
func lastPathComponent(p string) string {
	if p == "" {
		return ""
	}
	for len(p) > 0 && p[len(p)-1] == '/' {
		p = p[:len(p)-1]
	}
	if p == "" {
		return "/"
	}
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// deletingLastPathComponent mirrors NSString.deletingLastPathComponent.
func deletingLastPathComponent(p string) string {
	if p == "" {
		return ""
	}
	trimSlashes := func(s string) string {
		for len(s) > 0 && s[len(s)-1] == '/' {
			s = s[:len(s)-1]
		}
		return s
	}
	p = trimSlashes(p)
	if p == "" {
		return "/"
	}
	if p == "." || strings.HasSuffix(p, "/.") {
		p = trimSlashes(p[:len(p)-1])
		if p == "" {
			return "/"
		}
	}
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	if i == 0 {
		return "/"
	}
	return p[:i]
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// homeDirectory returns the current user's home directory, or "" when it
// cannot be determined.
func homeDirectory() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if current, err := user.Current(); err == nil && current.HomeDir != "" {
		return current.HomeDir
	}
	return ""
}

// homePrefixCandidates are the directories directly under /private that macOS
// exposes without that prefix. Foundation's standardizedFileURL only strips
// "/private" in front of them, and only when the unprefixed path exists.
var privateStrippable = []string{"/var", "/tmp", "/etc"}

// stripPrivatePrefix applies Foundation's rule to an already cleaned path.
func stripPrivatePrefix(p string) string {
	const prefix = "/private"
	if !strings.HasPrefix(p, prefix) {
		return p
	}
	rest := p[len(prefix):]
	strippable := false
	for _, dir := range privateStrippable {
		if rest == dir || strings.HasPrefix(rest, dir+"/") {
			strippable = true
			break
		}
	}
	if !strippable {
		return p
	}
	if fileExists(rest) {
		return rest
	}
	return p
}

// StandardizedPath is the port of ProjectResolver.standardized (Swift:
// URL(fileURLWithPath:).standardizedFileURL). It makes the path absolute,
// expands a leading "~", removes ".", ".." and duplicate separators, drops a
// trailing separator and removes a leading "/private" when the unprefixed
// path exists (e.g. /private/tmp/x -> /tmp/x). "" stays "".
func StandardizedPath(p string) string {
	if p == "" {
		return ""
	}
	if len(p) > 1 && p[len(p)-1] == '/' {
		p = p[:len(p)-1]
	}
	switch {
	case p == "~" || strings.HasPrefix(p, "~/"):
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			p = home + p[1:]
		}
	case !strings.HasPrefix(p, "/"):
		if cwd, err := os.Getwd(); err == nil && cwd != "" {
			p = cwd + "/" + p
		}
	}
	p = path.Clean(p)
	if len(p) > 1 && p[len(p)-1] == '/' {
		p = p[:len(p)-1]
	}
	return stripPrivatePrefix(p)
}

// compareLocalized approximates String.localizedStandardCompare(_:): a
// case-insensitive, diacritic-insensitive comparison that orders embedded
// numbers by value ("file2" < "file10"). Ties fall back to byte order so the
// result is a deterministic total order.
func compareLocalized(a, b string) int {
	if c := compareLocalizedFolded(a, b); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func compareLocalizedFolded(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	i, j := 0, 0
	for i < len(ra) && j < len(rb) {
		ca, cb := ra[i], rb[j]
		if isDigit(ca) && isDigit(cb) {
			si, sj := i, j
			for i < len(ra) && isDigit(ra[i]) {
				i++
			}
			for j < len(rb) && isDigit(rb[j]) {
				j++
			}
			na := strings.TrimLeft(string(ra[si:i]), "0")
			nb := strings.TrimLeft(string(rb[sj:j]), "0")
			if len(na) != len(nb) {
				return cmp.Compare(len(na), len(nb))
			}
			if na != nb {
				return strings.Compare(na, nb)
			}
			continue
		}
		fa, fb := foldRune(ca), foldRune(cb)
		if fa != fb {
			return cmp.Compare(fa, fb)
		}
		i++
		j++
	}
	return cmp.Compare(len(ra)-i, len(rb)-j)
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// foldRune lower-cases a rune and drops the diacritics of the Latin-1 and
// Latin Extended-A letters, which is what ICU collation does for Finder-style
// sorting.
func foldRune(r rune) rune {
	switch {
	case r >= 0xC0 && r <= 0xC5 || r >= 0xE0 && r <= 0xE5 || r == 0x100 || r == 0x101 || r == 0x102 || r == 0x103 || r == 0x104 || r == 0x105:
		return 'a'
	case r >= 0xC8 && r <= 0xCB || r >= 0xE8 && r <= 0xEB || r >= 0x112 && r <= 0x11B:
		return 'e'
	case r >= 0xCC && r <= 0xCF || r >= 0xEC && r <= 0xEF || r >= 0x128 && r <= 0x131:
		return 'i'
	case r >= 0xD2 && r <= 0xD6 || r >= 0xF2 && r <= 0xF6 || r >= 0x14C && r <= 0x151:
		return 'o'
	case r >= 0xD9 && r <= 0xDC || r >= 0xF9 && r <= 0xFC || r == 0x168 || r == 0x169 || r == 0x16A || r == 0x16B || r == 0x16C || r == 0x16D:
		return 'u'
	case r == 0xDD || r == 0xFD || r == 0xFF || r == 0x176 || r == 0x177:
		return 'y'
	case r == 0xC7 || r == 0xE7 || r == 0x106 || r == 0x107:
		return 'c'
	case r == 0xD1 || r == 0xF1 || r == 0x143 || r == 0x144 || r == 0x145 || r == 0x146:
		return 'n'
	case r == 0xDF:
		return 's'
	}
	return unicode.ToLower(r)
}
