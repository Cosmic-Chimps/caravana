package ui

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// Image findings (feature 044) are debt with a known fix, not something happening now. The console
// therefore draws them quietly: the needs-you list holds one Security group after every other item,
// the Apps headline keeps them out of "trouble", and an app's row has a small tag under its status.
// The counts come from the image_vulnerable items the service derives (one per app, service and
// package, at or above the owner's notify level, none for a stopped app or without the scanner, and
// only the apps the viewer may see), so every place counts the same packages and the API is unchanged.
//
// The words always tell the count; the mark only says "act now" (task w9vf, the designer's ruling). The tag
// counts every package with a fixable critical or high finding in the app's live images (Attention.Findings),
// whatever the notify level, and is marked only when the app has a package on the needs-you list (Raised):
// one an update fixes, or a known exploited one, at the notify level (feature 066, R3). The needs-you list
// and its Security group hold only those (Attention.Items).

// findings counts one app's packages with a fixable finding: Critical and High by their worst advisory,
// KEV the packages with a known exploited advisory. These are the packages the items it was made from name:
// every fixable one for a tag, the actionable ones for the needs-you group. The rest says what they are for:
// UpCritical and UpHigh are the packages an update fixes, and Exploited the packages known to be exploited in a
// service that has no update.
type findings struct {
	Critical, High, KEV           int
	UpCritical, UpHigh, Exploited int
	// Update says the app has a service with an update that fixes something.
	Update bool
}

// findingsOf counts the image_vulnerable items by app. The packages an update fixes are, per service,
// at most as many as the findings its verdict says it fixes: an update that fixes one critical finding never
// fixes two critical packages.
func findingsOf(items []service.AttentionItem) map[string]findings {
	type svcKey struct{ app, service string }
	type updated struct{ critical, high, fixCritical, fixHigh int }
	out := map[string]findings{}
	ups := map[svcKey]*updated{}
	var order []svcKey
	for _, it := range items {
		if it.Kind != service.AttentionImageVulnerable || it.AppID == "" {
			continue
		}
		f := out[it.AppID]
		failed := it.Level == metrics.DiskFailed
		if failed {
			f.Critical++
		} else {
			f.High++
		}
		if it.KEV {
			f.KEV++
		}
		switch {
		case it.UpdateKind == "":
			if it.KEV {
				f.Exploited++ // known exploited, and no update fixes it
			}
		default:
			k := svcKey{it.AppID, it.Service}
			u := ups[k]
			if u == nil {
				u = &updated{fixCritical: it.UpdateFixesCritical, fixHigh: it.UpdateFixesHigh}
				ups[k], order = u, append(order, k)
			}
			if failed {
				u.critical++
			} else {
				u.high++
			}
			f.Update = true
		}
		out[it.AppID] = f
	}
	for _, k := range order {
		u, f := ups[k], out[k.app]
		c, h := min(u.critical, u.fixCritical), min(u.high, u.fixHigh)
		if c+h == 0 {
			c, h = u.fixCritical, u.fixHigh // the update fixes findings of other levels than the items': say what the verdict says
		}
		f.UpCritical += c
		f.UpHigh += h
		out[k.app] = f
	}
	return out
}

// updateCounts are the packages the app's updates fix, as findings that count by level only.
func (f findings) updateCounts() findings { return findings{Critical: f.UpCritical, High: f.UpHigh} }

// raised are the counts an app's row in the Security group tells: what its updates fix and its exploited
// findings that have no update.
func (f findings) raised() findings {
	return findings{Critical: f.UpCritical, High: f.UpHigh, KEV: f.Exploited}
}

// listedApps are the apps with an item on the needs-you list that is trouble: the findings aren't, so an
// app whose only items are findings counts by its run state, in the headline and in the state filter.
func listedApps(items []service.AttentionItem) map[string]bool {
	out := map[string]bool{}
	for _, it := range items {
		if it.Kind != service.AttentionImageVulnerable {
			out[it.AppID] = true
		}
	}
	return out
}

// worst is the level of the worst finding: "critical", "high", or "" for none.
func (f findings) worst() string {
	switch {
	case f.Critical > 0:
		return "critical"
	case f.High > 0:
		return "high"
	}
	return ""
}

// add is the sum of two apps' counts.
func (f findings) add(g findings) findings {
	return findings{Critical: f.Critical + g.Critical, High: f.High + g.High, KEV: f.KEV + g.KEV,
		UpCritical: f.UpCritical + g.UpCritical, UpHigh: f.UpHigh + g.UpHigh, Exploited: f.Exploited + g.Exploited,
		Update: f.Update || g.Update}
}

// counts is "9 critical, 4 high, 1 known exploited": only the counts above zero. With packages it counts
// them by name: "9 critical packages, 4 high packages".
func (f findings) counts(packages bool) string {
	var words []string
	level := func(n int, word string) {
		switch {
		case n == 0:
		case packages:
			words = append(words, plural(n, word+" package"))
		default:
			words = append(words, fmt.Sprintf("%d %s", n, word))
		}
	}
	level(f.Critical, "critical")
	level(f.High, "high")
	if f.KEV > 0 {
		words = append(words, fmt.Sprintf("%d known exploited", f.KEV))
	}
	return strings.Join(words, ", ")
}

// phrases is counts cut into the phrases a line may break between: "9 critical," and "1 known exploited",
// each drawn whole, so a narrow line never splits "1 known" from "exploited".
func (f findings) phrases(packages bool) []string {
	out := strings.Split(f.counts(packages), ", ")
	if len(out) == 1 && out[0] == "" {
		return nil
	}
	for i := range out[:len(out)-1] {
		out[i] += ","
	}
	return out
}

// findingsTag is the line under an app's status pill: the count of the worst level's packages, then what an
// update fixes when there is one ("191 critical · update fixes 120"), a link to the app's Security tab. The mark
// is drawn only when the app has something to act on (task w9vf); without it the tag is a plain fact in fg-2. It
// is nil for an app with no findings.
type findingsTag struct {
	Mark  string // the status kind of the mark, "" when there is nothing to act on: failed for critical, warning for high
	Level string // "critical" or "high"
	Count int
	Fixes string // "update fixes 120", or "" without an update
	Href  string
	Words string // what a screen reader hears
}

// tagOf is the tag of an app's findings; nil when there are none. marked says the app has a finding on the
// needs-you list: the tag then has the worst level's mark.
func tagOf(id string, f findings, marked bool) *findingsTag {
	level := f.worst()
	if level == "" {
		return nil
	}
	t := &findingsTag{Level: level, Count: f.High, Href: "/apps/" + url.PathEscape(id) + "/security"}
	fixes, other, otherLevel := f.UpHigh, f.UpCritical, "critical"
	if level == "critical" {
		t.Count, fixes, other, otherLevel = f.Critical, f.UpCritical, f.UpHigh, "high"
	}
	if marked {
		t.Mark = "warning"
		if level == "critical" {
			t.Mark = "failed"
		}
	}
	t.Words = plural(t.Count, level+" package") + " with a fixable vulnerability"
	switch {
	case !f.Update:
	case fixes > 0: // the same level as the count: "191 critical · update fixes 120"
		t.Fixes = fmt.Sprintf("update fixes %d", fixes)
		t.Words += fmt.Sprintf("; an update fixes %d of them", fixes)
	case other > 0: // the update fixes only the other level's packages: say which
		t.Fixes = fmt.Sprintf("update fixes %d %s", other, otherLevel)
		t.Words += "; an update fixes " + plural(other, otherLevel+" package")
	}
	return t
}

// securityTagOf says whether the image scanner is installed and, when it is, the findings tag of the app (nil for
// none). It reads the one app's stored findings, not the whole needs-you list, since every app header asks. A
// failure is logged and counts as not installed: the header goes without the Security tab.
func (s *server) securityTagOf(ctx context.Context, id string) (installed bool, tag *findingsTag) {
	items, installed, err := s.svc.AppScanItems(ctx, id)
	if err != nil {
		s.log.Warn("can't read the app's image findings for its Security tab", "app", id, "error", err)
		return false, nil
	}
	if !installed {
		return false, nil
	}
	return true, tagsOf(items)[id]
}

// tagsOf is every app's tag by app ID, from Attention.Findings (or AppScanItems): the count from every item,
// the mark for an app with a raised one.
func tagsOf(items []service.AttentionItem) map[string]*findingsTag {
	marked := map[string]bool{}
	for _, it := range items {
		if it.Raised {
			marked[it.AppID] = true
		}
	}
	found := findingsOf(items)
	out := make(map[string]*findingsTag, len(found))
	for id, f := range found {
		if t := tagOf(id, f, marked[id]); t != nil {
			out[id] = t
		}
	}
	return out
}

// securityGroup is the one row of the needs-you list that holds every image finding the owner can act on: a
// closed <details> whose summary says how many apps and packages, and whose body has a line per app.
type securityGroup struct {
	Mark string // failed when an update fixes a critical package or a known exploited one has none
	// Heads are the summary's sentences: the updates, then the known exploited findings with no update.
	Heads []securityHead
	Apps  []securityApp
	// Images are the lines of Caravana's own images (kind caravana_image_vulnerable), after the app lines. The
	// counts leave them out. Only admins have any: the item belongs to no app.
	Images []securityImage
	// Whole, when set, is the summary as one sentence with no count: the group holds only Caravana's images.
	Whole string
	// OperatorHref is Operator › Security, for the installation's admins; "" for everyone else.
	OperatorHref string
}

// securityHead is one sentence of the group's summary: Lead (the app's name, or "3 apps") set bold, Verb, the
// Counts each drawn whole, and End.
type securityHead struct {
	Lead   sentence
	Verb   string // " has an update that fixes"
	Counts []string
	End    string // "."
}

// String is the head as one line of text.
func (h securityHead) String() string {
	return h.Lead.String() + h.Verb + joinPrefixed(h.Counts) + h.End
}

// joinPrefixed is each phrase after a space.
func joinPrefixed(phrases []string) string {
	var b strings.Builder
	for _, p := range phrases {
		b.WriteString(" " + p)
	}
	return b.String()
}

// Summary is the group's head sentences as one line of text.
func (g securityGroup) Summary() string {
	var heads []string
	for _, h := range g.Heads {
		heads = append(heads, h.String())
	}
	return strings.Join(heads, " ")
}

// updatesHref is Operator › Updates, where a Caravana update that brings the fix is applied.
const updatesHref = "/ops/updates"

// securityImage is the line of one of Caravana's own images inside the group (feature 065): the service's
// sentence, drawn after the app lines, with the one action.
type securityImage struct {
	Text   sentence
	Action string
	Href   string
}

// caravanaImagesWhole is the group's summary when the only items in it are Caravana's own images (the
// designer's ruling R4): no count, the warning mark.
const caravanaImagesWhole = "Caravana's own images have known vulnerabilities, fixed by Caravana updates."

// securityApp is one app's line inside the group.
type securityApp struct {
	Label  sentence // the app's place label, as the needs-you sentences write it
	Counts []string // "9 critical," "1 known exploited": phrases drawn whole
	Href   string
	// Action is "See the update" for an app with an update and "Open findings" for a known exploited
	// finding with none.
	Action string
}

// packagesPhrases is the counts of packages as the headline of the group tells them: "6 critical packages",
// "14 critical and 2 high packages". The noun follows the last number.
func packagesPhrases(critical, high int) []string {
	switch {
	case critical > 0 && high > 0:
		return []string{fmt.Sprintf("%d critical", critical), "and " + plural(high, "high package")}
	case critical > 0:
		return []string{plural(critical, "critical package")}
	case high > 0:
		return []string{plural(high, "high package")}
	}
	return nil
}

// securityGroupOf makes the group out of the image_vulnerable items; nil when there are none. admin says
// whether the viewer is the installation's admin (or Caravana itself, which has no principal).
//
// It is the designer's R3: only what can be acted on is raised. An app with an update is told by what the
// update fixes ("uptime-kuma has an update that fixes 6 critical packages." or "3 apps have updates that fix
// 14 critical and 2 high packages."), and, after it and with the failed mark, an app with a known exploited
// finding and no update by its own sentence. An app with neither isn't in the group.
func securityGroupOf(items []service.AttentionItem, pl places, admin bool) *securityGroup {
	found := findingsOf(items)
	var images []securityImage
	for _, it := range items {
		if it.Kind == service.AttentionCaravanaImageVulnerable {
			images = append(images, securityImage{Text: problemSentence(it, pl), Action: "Open Updates", Href: updatesHref})
		}
	}
	first := map[string]service.AttentionItem{} // each app's first item: where the app is
	order := make([]string, 0, len(found))
	for _, it := range items {
		if _, ok := found[it.AppID]; ok && it.Kind == service.AttentionImageVulnerable && it.Actionable() {
			if _, seen := first[it.AppID]; !seen {
				first[it.AppID] = it
				order = append(order, it.AppID)
			}
		}
	}
	if len(order) == 0 {
		if len(images) == 0 {
			return nil
		}
		g := &securityGroup{Mark: "warning", Images: images, Whole: caravanaImagesWhole}
		if admin {
			g.OperatorHref = "/ops/security"
		}
		return g
	}
	// The most urgent first: known exploited, then critical, then high; then by the label as it reads
	// ("Shop › staging › web" under S), so the order doesn't depend on the items'.
	label := func(id string) string { return strings.ToLower(appLabel(first[id], pl).String()) }
	slices.SortFunc(order, func(a, b string) int {
		fa, fb := found[a].raised(), found[b].raised()
		return cmp.Or(cmp.Compare(fb.KEV, fa.KEV), cmp.Compare(fb.Critical, fa.Critical), cmp.Compare(fb.High, fa.High),
			cmp.Compare(label(a), label(b)))
	})
	g := &securityGroup{Mark: "warning", Images: images}
	var upApps, kevApps []string // the apps each head tells, in the order of the lines
	var up findings
	for _, id := range order {
		f := found[id]
		line := securityApp{Label: appLabel(first[id], pl), Counts: f.raised().phrases(false),
			Href: "/apps/" + url.PathEscape(id) + "/security", Action: "Open findings"}
		if f.Update {
			// The row says what the update fixes ("fixes 1 critical, 2 high"), which may be fewer than the app's
			// tag counts (the designer's review c); a known exploited finding is said after it.
			line.Counts = updateRowPhrases(f)
			line.Action = "See the update"
			upApps = append(upApps, id)
			up = up.add(f.updateCounts())
		}
		if f.Exploited > 0 {
			kevApps = append(kevApps, id)
		}
		g.Apps = append(g.Apps, line)
	}
	// head makes one sentence for the apps: the app's name when there is one, else how many.
	head := func(ids []string, one, many string, counts []string) securityHead {
		h := securityHead{Verb: many, Counts: counts, End: "."}
		if len(ids) == 1 {
			h.Lead, h.Verb = appLabel(first[ids[0]], pl), one
		} else {
			h.Lead = sentence{plain(appCount(len(ids)))}
		}
		return h
	}
	if len(upApps) > 0 {
		g.Heads = append(g.Heads, head(upApps, " has an update that fixes", " have updates that fix", packagesPhrases(up.Critical, up.High)))
		if up.Critical > 0 {
			g.Mark = "failed"
		}
	}
	if len(kevApps) > 0 {
		g.Heads = append(g.Heads, head(kevApps, " has a known exploited vulnerability and no update", " have known exploited vulnerabilities and no update", nil))
		g.Mark = "failed" // a known exploited finding that nothing fixes yet
	}
	if admin {
		g.OperatorHref = "/ops/security"
	}
	return g
}

// appLabel is where an app is, as the needs-you sentences say it: its ID in Default › production, else
// "<project> › <environment> › <name>" with the place muted (withoutPlace takes it away).
func appLabel(it service.AttentionItem, pl places) sentence {
	return placeLabel(it.AppID, app.Place{Project: it.Project, Environment: it.Environment, Name: it.AppName}, pl)
}

// placeLabel is appLabel for an app known by its ID and place: the ID at home, or when the place
// isn't known (no name: an app deleted meanwhile), else the place with the project and environment muted.
func placeLabel(id string, place app.Place, pl places) sentence {
	if atHome(place) || place.Name == "" {
		return sentence{mono(id)}
	}
	return sentence{
		{Text: pl.display(place.Project) + " › ", Muted: true},
		{Text: place.Environment, Mono: true, Muted: true},
		{Text: " › ", Muted: true},
		mono(place.Name),
	}
}

// updateRowPhrases are the counts of an app row whose update fixes something: "fixes 1 critical," "2 high",
// then "1 known exploited" when the app has one.
func updateRowPhrases(f findings) []string {
	out := f.updateCounts().phrases(false)
	if len(out) == 0 {
		return f.raised().phrases(false)
	}
	out[0] = "fixes " + out[0]
	if f.Exploited > 0 {
		out[len(out)-1] += ","
		out = append(out, fmt.Sprintf("%d known exploited", f.Exploited))
	}
	return out
}
