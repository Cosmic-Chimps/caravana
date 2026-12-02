package ui

import (
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// Image findings at a glance (task 2npj): the counts, the Security group, the headline and the tag.

// vulnItem is one image_vulnerable item: a package with a fixable finding in an app of a place.
func vulnItem(id, project, env, name, pkg string, critical, kev bool) service.AttentionItem {
	it := service.AttentionItem{Kind: service.AttentionImageVulnerable, AppID: id, Service: "web", Package: pkg,
		Project: project, Environment: env, AppName: name, Level: metrics.DiskWarning, KEV: kev}
	if critical {
		it.Level = metrics.DiskFailed
	}
	return it
}

// upItem is vulnItem for a service that has an update which fixes `fixes` critical and the same number of high findings.
func upItem(id, project, env, name, pkg string, critical, kev bool, fixes int) service.AttentionItem {
	it := vulnItem(id, project, env, name, pkg, critical, kev)
	it.UpdateRef, it.UpdateKind, it.UpdateFixesCritical, it.UpdateFixesHigh = "img:1", service.ImageUpdateTag, fixes, fixes
	return it
}

// placed is a summary of an app in a place.
func placed(sum service.AppSummary, project, env, name string) service.AppSummary {
	sum.Place = app.Place{Project: project, Environment: env, Name: name}
	return sum
}

func TestFindingsAreCountedByPackage(t *testing.T) {
	items := []service.AttentionItem{
		vulnItem("blog", "", "", "", "zlib", true, true),  // known exploited, no update: counted and actionable
		vulnItem("blog", "", "", "", "curl", true, false), // fixable, nothing to do: counted all the same (task w9vf)
		vulnItem("blog", "", "", "", "libxml2", false, false),
		upItem("api", "", "", "", "curl", false, false, 1),
		vulnItem("quiet", "", "", "", "zlib", true, false), // no update, not exploited: counted, nothing to act on
		{Kind: service.AttentionDeployFailed, AppID: "api"},
		{Kind: service.AttentionNoBackupDestination},
	}
	got := findingsOf(items)
	if len(got) != 3 || got["blog"] != (findings{Critical: 2, High: 1, KEV: 1, Exploited: 1}) ||
		got["api"] != (findings{High: 1, UpHigh: 1, Update: true}) || got["quiet"] != (findings{Critical: 1}) {
		t.Errorf("findingsOf = %+v", got)
	}
	if got["blog"].worst() != "critical" || got["api"].worst() != "high" || (findings{}).worst() != "" {
		t.Error("worst level is wrong")
	}
	if listed := listedApps(items); len(listed) != 2 || !listed["api"] || listed["blog"] || listed["quiet"] || !listed[""] {
		t.Errorf("listedApps = %v: only an app with an item that is trouble is listed", listed)
	}
	// An update that fixes one critical finding never fixes three critical packages.
	three := []service.AttentionItem{upItem("a", "", "", "", "zlib", true, false, 1), upItem("a", "", "", "", "curl", true, false, 1),
		upItem("a", "", "", "", "ssl", true, false, 1)}
	if f := findingsOf(three)["a"]; f.Critical != 3 || f.UpCritical != 1 {
		t.Errorf("three critical packages, an update that fixes 1: %+v, want UpCritical 1", f)
	}
}

// The words always tell the count; the mark only says "act now" (task w9vf): it is drawn for an app with a
// finding on the needs-you list (marked).
func TestFindingsTag(t *testing.T) {
	href := "/apps/blog/security"
	tests := []struct {
		name   string
		f      findings
		marked bool
		want   *findingsTag // nil: nothing is drawn
	}{
		{"none", findings{}, false, nil},
		{"criticals with nothing to act on: the count, no mark", findings{Critical: 191, High: 4}, false,
			&findingsTag{Level: "critical", Count: 191, Href: href, Words: "191 critical packages with a fixable vulnerability"}},
		{"highs with nothing to act on", findings{High: 12}, false,
			&findingsTag{Level: "high", Count: 12, Href: href, Words: "12 high packages with a fixable vulnerability"}},
		{"an update: what it fixes, and the failed mark", findings{Critical: 191, High: 4, UpCritical: 120, UpHigh: 2, Update: true}, true,
			&findingsTag{Mark: "failed", Level: "critical", Count: 191, Fixes: "update fixes 120", Href: href,
				Words: "191 critical packages with a fixable vulnerability; an update fixes 120 of them"}},
		{"an update of highs: the warning mark", findings{High: 4, UpHigh: 4, Update: true}, true,
			&findingsTag{Mark: "warning", Level: "high", Count: 4, Fixes: "update fixes 4", Href: href,
				Words: "4 high packages with a fixable vulnerability; an update fixes 4 of them"}},
		{"an update of highs below the notify level: said, not marked", findings{High: 4, UpHigh: 4, Update: true}, false,
			&findingsTag{Level: "high", Count: 4, Fixes: "update fixes 4", Href: href,
				Words: "4 high packages with a fixable vulnerability; an update fixes 4 of them"}},
		{"an update that fixes only highs names the level", findings{Critical: 3, High: 2, UpHigh: 2, Update: true}, true,
			&findingsTag{Mark: "failed", Level: "critical", Count: 3, Fixes: "update fixes 2 high", Href: href,
				Words: "3 critical packages with a fixable vulnerability; an update fixes 2 high packages"}},
		{"known exploited with no update: marked, nothing about an update", findings{Critical: 1, KEV: 1, Exploited: 1}, true,
			&findingsTag{Mark: "failed", Level: "critical", Count: 1, Href: href, Words: "1 critical package with a fixable vulnerability"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tagOf("blog", tc.f, tc.marked)
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Errorf("tagOf = %+v, want %+v", got, tc.want)
			}
		})
	}
	// tagsOf: every app with an item has a tag, marked only for a raised one.
	raised := vulnItem("api", "", "", "", "zlib", true, false)
	raised.Raised = true
	tags := tagsOf([]service.AttentionItem{vulnItem("blog", "", "", "", "curl", false, false), raised, {Kind: service.AttentionDeployFailed, AppID: "x"}})
	if len(tags) != 2 || tags["blog"] == nil || tags["blog"].Mark != "" || tags["api"] == nil || tags["api"].Mark != "failed" {
		t.Errorf("tagsOf = %v, want blog plain and api marked", tags)
	}
}

func TestSecurityGroup(t *testing.T) {
	pl := places{Projects: []service.Project{{ID: "shop", DisplayName: "Shop"}}}
	tests := []struct {
		name        string
		items       []service.AttentionItem
		admin       bool
		wantMark    string
		wantHead    string   // the group's sentences, as written
		wantLines   []string // each app: its label, its counts and its action
		wantOps     bool
		wantNoGroup bool
	}{
		{name: "no findings, no group", items: []service.AttentionItem{{Kind: service.AttentionDeployFailed, AppID: "blog"}}, wantNoGroup: true},
		{name: "findings nothing can fix are no group", items: []service.AttentionItem{vulnItem("a", "", "", "", "zlib", true, false)}, wantNoGroup: true},
		{name: "one app with an update is named", items: []service.AttentionItem{
			upItem("uptime-kuma", "", "", "", "zlib", true, true, 6), upItem("uptime-kuma", "", "", "", "curl", true, false, 6),
			upItem("uptime-kuma", "", "", "", "ssl", true, false, 6)}, admin: true,
			wantMark: "failed", wantHead: "uptime-kuma has an update that fixes 3 critical packages.",
			wantLines: []string{"uptime-kuma | fixes 3 critical | See the update"}, wantOps: true},
		{name: "one app, high only, is a warning and a package is singular", items: []service.AttentionItem{upItem("a", "", "", "", "zlib", false, false, 1)},
			wantMark: "warning", wantHead: "a has an update that fixes 1 high package.", wantLines: []string{"a | fixes 1 high | See the update"}},
		{name: "several apps are counted, the worst first, both levels named", items: []service.AttentionItem{
			upItem("b", "", "", "", "zlib", false, false, 1),
			upItem("a", "", "", "", "zlib", true, false, 1), upItem("a", "", "", "", "curl", false, false, 1),
			upItem("shop--staging--web", "shop", "staging", "web", "zlib", true, false, 1)},
			wantMark: "failed", wantHead: "3 apps have updates that fix 2 critical and 2 high packages.",
			wantLines: []string{"a | fixes 1 critical, 1 high | See the update", "Shop › staging › web | fixes 1 critical | See the update", "b | fixes 1 high | See the update"}},
		{name: "known exploited with no update is its own sentence, with the failed mark", items: []service.AttentionItem{vulnItem("blog", "", "", "", "zlib", false, true)},
			wantMark: "failed", wantHead: "blog has a known exploited vulnerability and no update.", wantLines: []string{"blog | 1 known exploited | Open findings"}},
		{name: "several known exploited", items: []service.AttentionItem{vulnItem("blog", "", "", "", "zlib", false, true), vulnItem("wiki", "", "", "", "curl", true, true)},
			wantMark: "failed", wantHead: "2 apps have known exploited vulnerabilities and no update.",
			wantLines: []string{"blog | 1 known exploited | Open findings", "wiki | 1 known exploited | Open findings"}},
		{name: "updates, then known exploited, after them", items: []service.AttentionItem{
			upItem("a", "", "", "", "zlib", false, false, 1), vulnItem("blog", "", "", "", "zlib", true, true)},
			wantMark: "failed", wantHead: "a has an update that fixes 1 high package. blog has a known exploited vulnerability and no update.",
			wantLines: []string{"blog | 1 known exploited | Open findings", "a | fixes 1 high | See the update"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := securityGroupOf(tc.items, pl, tc.admin)
			if tc.wantNoGroup {
				if g != nil {
					t.Fatalf("group = %+v, want none", g)
				}
				return
			}
			if g == nil {
				t.Fatal("no group")
			}
			if head := g.Summary(); head != tc.wantHead || g.Mark != tc.wantMark {
				t.Errorf("head = %q (%s), want %q (%s)", head, g.Mark, tc.wantHead, tc.wantMark)
			}
			var lines []string
			for _, l := range g.Apps {
				lines = append(lines, l.Label.String()+" | "+strings.Join(l.Counts, " ")+" | "+l.Action)
				if want := "/security"; !strings.HasSuffix(l.Href, want) {
					t.Errorf("link = %q, want one ending %s", l.Href, want)
				}
			}
			if strings.Join(lines, "\n") != strings.Join(tc.wantLines, "\n") {
				t.Errorf("lines = %q, want %q", lines, tc.wantLines)
			}
			if (g.OperatorHref == "/ops/security") != tc.wantOps || (g.OperatorHref != "") != tc.wantOps {
				t.Errorf("operator link = %q, want it %v", g.OperatorHref, tc.wantOps)
			}
		})
	}
}

// The list counts the Security group as one row, wherever a count of rows is told.
func TestAttentionCountsTheGroupAsOneRow(t *testing.T) {
	r := attentionRegion{Rows: make([]attentionRow, 2)}
	if r.Count() != 2 {
		t.Errorf("Count = %d, want 2", r.Count())
	}
	r.Security = &securityGroup{}
	if r.Count() != 3 {
		t.Errorf("Count with the group = %d, want 3: the group is one row", r.Count())
	}
	if (attentionRegion{Security: &securityGroup{}}).Count() != 1 {
		t.Error("a group alone is one row")
	}
}

func TestHeadlineKeepsFindingsOutOfTrouble(t *testing.T) {
	v7 := new(uint64(7))
	ok := func(id string) service.AppSummary { return summary(id, service.StateHealthy, 1, 1, v7, nil) }
	degraded := func(id string) service.AppSummary { return summary(id, service.StateDegraded, 1, 2, v7, nil) }
	flag := func(ids ...string) (out []service.AttentionItem) {
		for _, id := range ids {
			out = append(out, upItem(id, "", "", "", "zlib", true, false, 1))
		}
		return out
	}
	high := func(id string) service.AttentionItem { return upItem(id, "", "", "", "zlib", false, false, 1) }
	exploited := func(id string) service.AttentionItem { return vulnItem(id, "", "", "", "zlib", true, true) }

	tests := []struct {
		name  string
		in    []service.AppSummary
		items []service.AttentionItem
		want  string
	}{
		{"only findings: the apps are healthy, and a clause says how many have updates",
			[]service.AppSummary{ok("a"), ok("b"), ok("c"), ok("d"), ok("e"), ok("f"), ok("g"), ok("h"), ok("i"), ok("j"), ok("k")}, flag("a", "b", "c"),
			"11 apps healthy. Updates fix critical vulnerabilities in 3 apps."},
		{"one", []service.AppSummary{ok("a"), ok("b")}, flag("a"), "2 apps healthy. Updates fix critical vulnerabilities in 1 app."},
		{"the worst across the apps is high", []service.AppSummary{ok("a"), ok("b")}, []service.AttentionItem{high("a"), high("b")},
			"2 apps healthy. Updates fix high vulnerabilities in 2 apps."},
		{"mixed levels: each app by its own worst", []service.AppSummary{ok("a"), ok("b"), ok("c")},
			[]service.AttentionItem{high("a"), flag("b")[0], high("b"), flag("c")[0]},
			"3 apps healthy. Updates fix vulnerabilities in 3 apps: critical in 2, high in 1."},
		{"a known exploited vulnerability with no update is the second sentence", []service.AppSummary{ok("a"), ok("b"), ok("c")},
			append(flag("a", "b"), exploited("c")),
			"3 apps healthy. Updates fix critical vulnerabilities in 2 apps. A known exploited vulnerability in 1 app."},
		{"known exploited alone, for several apps", []service.AppSummary{ok("a"), ok("b")}, []service.AttentionItem{exploited("a"), exploited("b")},
			"2 apps healthy. Known exploited vulnerabilities in 2 apps."},
		{"after trouble, and the troubled app's findings count in the clause", []service.AppSummary{degraded("api"), ok("a")},
			append(flag("api", "a"), service.AttentionItem{Kind: service.AttentionRestarting, AppID: "api"}),
			"1 app needs you: api has 1 of 2 copies healthy. 1 app healthy. Updates fix critical vulnerabilities in 2 apps."},
		{"findings never hide an item that is trouble, in whichever order the list has them", []service.AppSummary{ok("a")},
			[]service.AttentionItem{flag("a")[0], {Kind: service.AttentionBackupFailed, AppID: "a"}},
			"1 app needs you: a has a failed backup. Updates fix critical vulnerabilities in 1 app."},
		{"findings nothing can fix are never said", []service.AppSummary{ok("a")}, []service.AttentionItem{vulnItem("a", "", "", "", "zlib", true, false)}, "1 app healthy."},
		{"nothing is said without any", []service.AppSummary{ok("a")}, nil, "1 app healthy."},
		{"a finding of an app not in the list is nobody's", []service.AppSummary{ok("a")}, flag("gone"), "1 app healthy."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := headlineOf(tc.in, tc.items).String(); got != tc.want {
				t.Errorf("headline = %q, want %q", got, tc.want)
			}
		})
	}

	// The clause alone, for one app and for several.
	if got := findingsClause([]service.AppSummary{ok("a"), ok("b")}, flag("a", "b")).String(); got != "Updates fix critical vulnerabilities in 2 apps." {
		t.Errorf("clause = %q", got)
	}
	if got := findingsClause([]service.AppSummary{ok("a")}, flag("a")).String(); got != "Updates fix critical vulnerabilities in 1 app." {
		t.Errorf("clause = %q", got)
	}
	if got := findingsClause([]service.AppSummary{ok("a")}, []service.AttentionItem{exploited("a")}).String(); got != "A known exploited vulnerability in 1 app." {
		t.Errorf("clause = %q", got)
	}
}

func TestHeadlineNamesAppsByName(t *testing.T) {
	v7 := new(uint64(7))
	down := func(id, project, env, name string) service.AppSummary {
		return placed(summary(id, service.StateDegraded, 1, 2, v7, nil), project, env, name)
	}
	banana := down("banana--production--banana", "banana", "production", "banana")
	web1, web2 := down("shop--staging--web", "shop", "staging", "web"), down("shop--production--web", "shop", "production", "web")
	api := down("shop--staging--api", "shop", "staging", "api")
	tests := []struct {
		name string
		in   []service.AppSummary
		want string
	}{
		{"one app outside the home place", []service.AppSummary{banana}, "1 app needs you: banana has 1 of 2 copies healthy."},
		{"an app at home keeps its ID, which is its name", []service.AppSummary{down("blog", "default", "production", "blog")},
			"1 app needs you: blog has 1 of 2 copies healthy."},
		{"two apps with the name web say where", []service.AppSummary{web1, web2, api}, "3 apps need you: web (staging), web (production), api."},
		{"different names say nothing more", []service.AppSummary{banana, api}, "2 apps need you: banana, api."},
		{"the same name beyond the three shown is not told", []service.AppSummary{banana, api, down("x--staging--z", "x", "staging", "z"), web1, web2},
			"5 apps need you: banana, api, z and 2 more."},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := headlineOf(tc.in, nil).String()
			if got != tc.want {
				t.Errorf("headline = %q, want %q", got, tc.want)
			}
			if strings.Contains(got, "--") {
				t.Errorf("headline %q names an app by its ID", got)
			}
		})
	}
	// An app's name is mono, and the environment is plain beside it.
	got := headlineOf([]service.AppSummary{web1, web2}, nil)
	if !got[1].Mono || got[1].Text != "web" || got[2].Mono || got[2].Text != " (staging)" {
		t.Errorf("parts = %+v", got)
	}
}

func TestFindingsCounts(t *testing.T) {
	f := findings{Critical: 14, High: 1, KEV: 2}
	for _, tc := range []struct {
		packages bool
		want     string
	}{{false, "14 critical, 1 high, 2 known exploited"}, {true, "14 critical packages, 1 high package, 2 known exploited"}} {
		if got := f.counts(tc.packages); got != tc.want {
			t.Errorf("counts(%v) = %q, want %q", tc.packages, got, tc.want)
		}
	}
	if got := (findings{}).counts(true); got != "" {
		t.Errorf("counts of none = %q", got)
	}
	// The phrases a narrow line may break between: the comma stays with its count.
	if got := f.phrases(false); strings.Join(got, "|") != "14 critical,|1 high,|2 known exploited" {
		t.Errorf("phrases = %q", got)
	}
	if got := (findings{}).phrases(true); got != nil {
		t.Errorf("phrases of none = %q", got)
	}
}

// Each count phrase is drawn whole, in the head and in an app's line, so "1 known exploited" never breaks.
func TestSecurityGroupKeepsEachCountWhole(t *testing.T) {
	g := securityGroupOf([]service.AttentionItem{upItem("a", "", "", "", "zlib", true, false, 1), vulnItem("b", "", "", "", "zlib", true, true)}, places{}, false)
	var b strings.Builder
	if err := newTestServer(t, newUIEnv(t, true, "")).pages["apps"].ExecuteTemplate(&b, "security-group", g); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<span class="cv-nowrap">1 critical package</span>.`,
		`<span class="cv-nowrap">fixes 1 critical</span>`, `<span class="cv-nowrap">1 known exploited</span>`, ">See the update</a>", ">Open findings</a>"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("the group lacks %s:\n%s", want, b.String())
		}
	}
}
