package imagetags

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	tests := []struct {
		tag  string
		want Version
		ok   bool
	}{
		{"1", Version{Major: 1, Parts: 1}, true},
		{"17", Version{Major: 17, Parts: 1}, true},
		{"17.2", Version{Major: 17, Minor: 2, Parts: 2}, true},
		{"0.6.5", Version{Minor: 6, Patch: 5, Parts: 3}, true},
		{"v26.9.4", Version{Prefix: "v", Major: 26, Minor: 9, Patch: 4, Parts: 3}, true},
		{"8.3.2-trixie", Version{Major: 8, Minor: 3, Patch: 2, Parts: 3, Suffix: "trixie"}, true},
		{"17-alpine", Version{Major: 17, Parts: 1, Suffix: "alpine"}, true},
		{"3.20.1-alpine3.20", Version{Major: 3, Minor: 20, Patch: 1, Parts: 3, Suffix: "alpine3.20"}, true},
		{"1.0.0-rc1", Version{Major: 1, Parts: 3, Suffix: "rc1"}, true},
		{"latest", Version{}, false},
		{"stable", Version{}, false},
		{"main", Version{}, false},
		{"", Version{}, false},
		{"v", Version{}, false},
		{"20261130", Version{}, false},
		{"1.2.3.4", Version{}, false},
		{"1.2.", Version{}, false},
		{".1", Version{}, false},
		{"1.x", Version{}, false},
		{"1.2.3-", Version{}, false},
		{"24.04", Version{}, false},
		{"V1.2", Version{}, false},
		{"1.2.3_x", Version{}, false},
		{"1.2.3.beta", Version{}, false},
		{"1.2.1234567", Version{}, false},
	}
	for _, tt := range tests {
		got, ok := ParseVersion(tt.tag)
		if ok != tt.ok || got != tt.want {
			t.Errorf("ParseVersion(%q) = %+v, %v; want %+v, %v", tt.tag, got, ok, tt.want, tt.ok)
		}
	}
}

func TestIsPre(t *testing.T) {
	tests := map[string]bool{
		"1.2.3":                false,
		"1.2.3-alpine":         false,
		"1.2.3-alpine3.20":     false,
		"1.2.3-source":         false, // "rc" inside a word is not a pre-release
		"1.2.3-rc1":            true,
		"1.2.3-RC.2":           true,
		"1.2.3-beta.2":         true,
		"1.2.3-alpha":          true,
		"1.2.3-pre":            true,
		"1.2.3-dev":            true,
		"1.2.3-snapshot":       true,
		"1.2.3-alpine-beta1":   true,
		"1.2.3-nightly":        true,
		"1.2.3-preview.4":      true,
		"1.2.3-trixie-slim":    false,
		"1.2.3-bookworm_alpha": true,
	}
	for tag, want := range tests {
		v, ok := ParseVersion(tag)
		if !ok {
			t.Fatalf("ParseVersion(%q) failed", tag)
		}
		if got := v.IsPre(); got != want {
			t.Errorf("IsPre(%q) = %v, want %v", tag, got, want)
		}
	}
}

func TestNewest(t *testing.T) {
	cur := func(tag string) Version {
		t.Helper()
		v, ok := ParseVersion(tag)
		if !ok {
			t.Fatalf("ParseVersion(%q) failed", tag)
		}
		return v
	}
	tests := []struct {
		name    string
		current string
		line    Line
		tags    []string
		want    string
	}{
		{"patch: highest in the line", "0.6.5", LinePatch, []string{"0.6.4", "0.6.5", "0.6.6", "0.6.9", "0.7.0", "1.0.0", "latest"}, "0.6.9"},
		{"patch: never a new minor", "0.6.5", LinePatch, []string{"0.7.0", "0.7.9"}, ""},
		{"patch: nothing newer", "0.6.5", LinePatch, []string{"0.6.5", "0.6.1"}, ""},
		{"minor: highest minor and patch", "0.6.5", LineMinor, []string{"0.6.9", "0.7.0", "0.8.2", "0.8.10", "1.0.0"}, "0.8.10"},
		{"minor: never across majors", "1.2.3", LineMinor, []string{"2.0.0", "2.5.1"}, ""},
		{"minor: a higher patch counts too", "1.2.3", LineMinor, []string{"1.2.4"}, "1.2.4"},
		{"numeric, not text, order", "1.2.3", LinePatch, []string{"1.2.9", "1.2.10", "1.2.100"}, "1.2.100"},
		{"v prefix kept", "v26.9.4", LinePatch, []string{"26.9.5", "v26.9.5", "v26.9.6", "v26.10.0"}, "v26.9.6"},
		{"no prefix does not match v", "26.9.4", LinePatch, []string{"v26.9.5"}, ""},
		{"suffix must be equal", "8.3.2-trixie", LinePatch, []string{"8.3.3", "8.3.3-alpine", "8.3.3-trixie", "8.3.4-bookworm"}, "8.3.3-trixie"},
		{"suffix with a version is compared as text", "3.20.1-alpine3.20", LinePatch, []string{"3.20.2-alpine3.21", "3.20.2-alpine3.20"}, "3.20.2-alpine3.20"},
		{"suffix with a version: no match", "3.20.1-alpine3.20", LinePatch, []string{"3.20.2-alpine3.21"}, ""},
		{"parts must be equal", "17.2", LineMinor, []string{"17.3.1", "17.3", "17"}, "17.3"},
		{"two parts: only a minor line", "17.2", LinePatch, []string{"17.2.1", "17.3"}, ""},
		{"one part has no line (it moves)", "17", LineMinor, []string{"17.1", "18"}, ""},
		{"one part has no patch line either", "17", LinePatch, []string{"17"}, ""},
		{"pre-releases are never candidates", "1.2.3", LinePatch, []string{"1.2.4-rc1", "1.2.4-beta.1", "1.2.5-alpha", "1.2.6-dev", "1.2.7-snapshot", "1.2.8-pre"}, ""},
		{"a pre-release candidate is skipped, not the release", "1.2.3", LinePatch, []string{"1.2.5-rc1", "1.2.4"}, "1.2.4"},
		{"a pre-release current has no line", "1.2.3-rc1", LinePatch, []string{"1.2.4-rc1", "1.2.4"}, ""},
		{"dates and other tags are ignored", "1.2.3", LineMinor, []string{"20261130", "latest", "stable", "main", "1.2.3.4"}, ""},
		{"empty list", "1.2.3", LinePatch, nil, ""},
		{"unknown line", "1.2.3", Line(0), []string{"1.2.4"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Newest(cur(tt.current), tt.tags, tt.line)
			if got != tt.want || ok != (tt.want != "") {
				t.Errorf("Newest(%q, %v, %d) = %q, %v; want %q", tt.current, tt.tags, tt.line, got, ok, tt.want)
			}
		})
	}
}

func TestJudge(t *testing.T) {
	f := func(advisory, pkg string, severity int, fixable, kev bool) Finding {
		return Finding{Advisory: advisory, Package: pkg, Severity: severity, Fixable: fixable, KEV: kev}
	}
	const (
		crit = SeverityCritical
		high = SeverityHigh
		med  = 2
	)
	tests := []struct {
		name           string
		cur, cand      []Finding
		fixes, remains Counts
		adds           Counts
		better         bool
		kev            int
	}{
		{"nothing at all", nil, nil, Counts{}, Counts{}, Counts{}, false, 0},
		{
			"fixes two, one exploited",
			[]Finding{f("CVE-1", "zlib", crit, true, true), f("CVE-2", "openssl", high, true, false), f("CVE-3", "bash", med, true, false)},
			nil,
			Counts{1, 1}, Counts{}, Counts{}, true, 1,
		},
		{
			"still there: remains, not fixed",
			[]Finding{f("CVE-1", "zlib", crit, true, false)},
			[]Finding{f("CVE-1", "zlib", crit, true, false)},
			Counts{}, Counts{1, 0}, Counts{}, false, 0,
		},
		{
			"a critical finding added: not better",
			[]Finding{f("CVE-1", "zlib", crit, true, false)},
			[]Finding{f("CVE-9", "newlib", crit, false, false)},
			Counts{1, 0}, Counts{}, Counts{1, 0}, false, 0,
		},
		{
			"a high added is allowed",
			[]Finding{f("CVE-1", "zlib", crit, true, false)},
			[]Finding{f("CVE-9", "newlib", high, true, false)},
			Counts{1, 0}, Counts{}, Counts{0, 1}, true, 0,
		},
		{
			"not fixable ones are neither fixed nor remaining",
			[]Finding{f("CVE-1", "zlib", crit, false, false)},
			nil,
			Counts{}, Counts{}, Counts{}, false, 0,
		},
		{
			"same advisory in another package is another finding",
			[]Finding{f("CVE-1", "libssl", crit, true, false)},
			[]Finding{f("CVE-1", "openssl", crit, true, false)},
			Counts{1, 0}, Counts{}, Counts{1, 0}, false, 0,
		},
		{
			"duplicates count once",
			[]Finding{f("CVE-1", "zlib", crit, true, false), f("CVE-1", "zlib", crit, true, false), f("CVE-1", "zlib", high, false, true)},
			nil,
			Counts{1, 0}, Counts{}, Counts{}, true, 1,
		},
		{
			"only medium and below fixed: not better",
			[]Finding{f("CVE-3", "bash", med, true, false)},
			nil,
			Counts{}, Counts{}, Counts{}, false, 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := Judge(tt.cur, tt.cand)
			want := Verdict{Scanned: true, Fixes: tt.fixes, Remains: tt.remains, Adds: tt.adds, Better: tt.better, KEVFixed: tt.kev}
			if v != want {
				t.Errorf("Judge() = %+v, want %+v", v, want)
			}
		})
	}
}

// The package is pure: it imports nothing from net/ or from Caravana.
func TestImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(path, "net") || strings.Contains(path, "caravana/internal") {
				t.Errorf("%s imports %s; imagetags must stay pure", name, path)
			}
		}
	}
}
