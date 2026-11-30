// Package imagetags is the pure part of keeping images current (feature 066):
// reading an image tag as a version, choosing the newest tag in the same line,
// and judging whether a candidate image fixes what the live one is known to
// hold. It does no I/O and imports nothing from Caravana.
package imagetags

import (
	"strconv"
	"strings"
)

// Line is how far a newer version may be from the current one.
type Line int

const (
	// LinePatch allows a higher patch in the same major and minor (a tag with
	// three numbers only).
	LinePatch Line = iota + 1
	// LineMinor allows a higher (minor, patch) in the same major.
	LineMinor
)

// Version is a tag read as a version: [v]MAJOR[.MINOR[.PATCH]][-suffix].
type Version struct {
	// Prefix is "v" or "".
	Prefix string
	// Major, Minor and Patch are the numbers; the ones the tag doesn't have are 0.
	Major, Minor, Patch int
	// Parts is how many numbers the tag has: 1, 2 or 3.
	Parts int
	// Suffix is the text after the first "-" ("alpine", "trixie", "alpine3.20"),
	// without the dash; "" when there is none.
	Suffix string
}

// prereleaseWords are the words that make a suffix a pre-release. A suffix is
// split into words at "-", "." and "_", and a word counts when it is one of
// these, optionally followed by digits ("rc1").
var prereleaseWords = map[string]bool{
	"rc": true, "beta": true, "alpha": true, "pre": true, "dev": true, "snapshot": true,
	"preview": true, "nightly": true, "canary": true,
}

// IsPre says the version is a pre-release (a release candidate, a beta, a
// snapshot...). Such a tag is never a candidate, and has no line.
func (v Version) IsPre() bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(v.Suffix), func(r rune) bool { return r == '-' || r == '.' || r == '_' }) {
		if prereleaseWords[strings.TrimRight(w, "0123456789")] {
			return true
		}
	}
	return false
}

// ParseVersion reads tag as a version. "latest", "stable", "main", a date
// ("20261130": a major of more than 4 digits), a tag with four numbers, one
// with a number that has a leading zero ("24.04": Ubuntu's, whose newer
// releases aren't updates) and anything else are not versions.
func ParseVersion(tag string) (Version, bool) {
	var v Version
	rest := tag
	if after, ok := strings.CutPrefix(rest, "v"); ok {
		v.Prefix, rest = "v", after
	}
	numbers, suffix, hasSuffix := strings.Cut(rest, "-")
	if hasSuffix {
		if suffix == "" {
			return Version{}, false
		}
		v.Suffix = suffix
	}
	parts := strings.Split(numbers, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return Version{}, false
	}
	var n [3]int
	for i, p := range parts {
		limit := 6
		if i == 0 {
			limit = 4
		}
		if p == "" || len(p) > limit || (len(p) > 1 && p[0] == '0') {
			return Version{}, false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return Version{}, false
			}
		}
		n[i], _ = strconv.Atoi(p)
	}
	v.Major, v.Minor, v.Patch, v.Parts = n[0], n[1], n[2], len(parts)
	return v, true
}

// newer says whether c is a newer version than cur in line. c must already
// have cur's shape.
func newer(cur, c Version, line Line) bool {
	if c.Major != cur.Major {
		return false
	}
	switch line {
	case LinePatch:
		return cur.Parts == 3 && c.Minor == cur.Minor && c.Patch > cur.Patch
	case LineMinor:
		if cur.Parts < 2 {
			return false
		}
		return c.Minor > cur.Minor || (c.Minor == cur.Minor && c.Patch > cur.Patch)
	}
	return false
}

// Newest returns the highest tag of tags that is a newer version than current
// within line, and true; false when there is none. A candidate keeps the
// current tag's shape: the same prefix, the same number of numbers and the same
// suffix, compared as text ("-alpine3.20" is not "-alpine3.21"). Pre-releases
// are never candidates, and a pre-release current has no line. A tag with one
// number ("17") has no line: it moves instead, and is a "tag" candidate.
// Majors are never crossed.
func Newest(current Version, tags []string, line Line) (string, bool) {
	if current.IsPre() {
		return "", false
	}
	best, bestTag := Version{}, ""
	for _, tag := range tags {
		c, ok := ParseVersion(tag)
		if !ok || c.IsPre() || c.Prefix != current.Prefix || c.Parts != current.Parts || c.Suffix != current.Suffix {
			continue
		}
		if !newer(current, c, line) {
			continue
		}
		if bestTag == "" || c.Minor > best.Minor || (c.Minor == best.Minor && c.Patch > best.Patch) {
			best, bestTag = c, tag
		}
	}
	return bestTag, bestTag != ""
}
