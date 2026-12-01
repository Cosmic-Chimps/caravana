package ui

import "strings"

// extLink is a link whose target is outside the console: an app's own address, a CI run, an
// advisory, a release on GitHub. The partial "ext" draws every one the same way: a new tab with
// no opener and no referrer, the external-link icon after the text, and " (opens in a new tab)"
// for screen readers (DESIGN.md, "Links that leave the console").
type extLink struct {
	Href  string
	Class string // the link's own look (cv-domain, cv-data, cv-inline-mono…), beside cv-ext
	Title string
	// Lead and Tail are the text, cut so the icon stays on the line of the text's end: Tail and
	// the icon sit in one span that never wraps (cv-ext-end).
	Lead string
	Tail string
}

// extTailRunes is how much of a text without spaces (a host, an advisory ID) stays with the
// icon: enough that the icon never starts a line alone, little enough that a long host still
// wraps or clips before it.
const extTailRunes = 4

// ext is the template function {{template "ext" (ext .URL .Host "cv-domain")}}: the link to
// href with the text, and optionally its class and its title. Text with spaces keeps its last
// word with the icon; text without keeps its last few characters.
func ext(href, text string, opts ...string) extLink {
	l := extLink{Href: href}
	if len(opts) > 0 {
		l.Class = opts[0]
	}
	if len(opts) > 1 {
		l.Title = opts[1]
	}
	if i := strings.LastIndexByte(text, ' '); i >= 0 {
		l.Lead, l.Tail = text[:i+1], text[i+1:]
		return l
	}
	r := []rune(text)
	if len(r) <= extTailRunes {
		l.Tail = text
		return l
	}
	l.Lead, l.Tail = string(r[:len(r)-extTailRunes]), string(r[len(r)-extTailRunes:])
	return l
}
