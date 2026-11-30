package ui

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/vulns"
)

// Caravana's own images in the console (feature 065, the designer's rulings R1 to R7 of
// specs/065-own-images/contracts/console.md). Every sentence below is the ruling's, word for word.

const (
	ruleNote    = "Caravana's own image (Caddy for static sites): you can't change it here. Its fixes come with Caravana updates, and the site moves to the fixed image by itself."
	ruleWhole   = "Caravana's own images have known vulnerabilities, fixed by Caravana updates."
	ruleOwnName = "Caravana's own: Caddy for static sites"
)

// caravanaItem is the needs-you item of one of Caravana's own images.
func caravanaItem() service.AttentionItem {
	return service.AttentionItem{Kind: service.AttentionCaravanaImageVulnerable, Level: metrics.DiskWarning,
		Image: secImageRef, ImageName: "Caddy for static sites", UsedBy: 2, Fixable: 11,
		Package: "zlib", PackageVersion: "1.3.2-r1", Advisory: "CVE-2026-0001", Severity: "critical", FixedIn: []string{"1.4-r0"}}
}

// ruleSentence is R4 for caravanaItem, word for word.
func ruleSentence() string {
	return "Caravana's own image " + nomadjob.ShortImage(secImageRef) + " (Caddy for static sites), used by 2 apps, has 11 fixable packages, " +
		"the worst zlib 1.3.2-r1 (CVE-2026-0001, critical). It clears when a Caravana update pins a fixed image."
}

// whoamiIsCaravanas makes the image the test registry gives whoami one of Caravana's own, before the service starts.
func whoamiIsCaravanas(s *service.Service, _ *deploytest.Nomad) {
	s.SetOwnImageForTests(func(ref string) (nomadjob.OwnImage, bool) {
		if ref == secImageRef {
			return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
		}
		return nomadjob.OwnImageOf(ref)
	})
}

// caravanaScanEnv is a console whose whoami app runs an image of Caravana's own, scanned with a fixable critical.
func caravanaScanEnv(t *testing.T) *consoleEnv {
	t.Helper()
	return caravanaEnvWith(t,
		secFindingFor("f1", "CVE-2026-0001", vulns.Critical, "zlib", "1.3.2-r1", "1.4-r0"),
		secFindingFor("f3", "CVE-2024-0003", vulns.Medium, "openssl", "3.0.1", ""))
}

// caravanaEnvWith is caravanaScanEnv with the findings the scan has (none: a clean image). The whoami app is a static
// site's service, the one placement of Caravana's own image.
func caravanaEnvWith(t *testing.T, findings ...vulns.Finding) *consoleEnv {
	t.Helper()
	site := whoamiApp()
	site.Services[0].Site = &app.Site{Archive: strings.Repeat("a", 64), Size: 1, Files: 1, Destination: "main"}
	return scannedWhoami(t, site, findings...)
}

// scannedWhoami is a console that names whoami's image one of Caravana's static images, with a for the app and the
// scan the findings give.
func scannedWhoami(t *testing.T, a app.App, findings ...vulns.Finding) *consoleEnv {
	t.Helper()
	e := newConsoleEnvWith(t, whoamiIsCaravanas)
	e.Clock.Set(secTime(t, "2026-11-19T12:00:00Z"))
	e.seed(t, a, seedDeploy{ID: "w1", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 7})
	e.copies("whoami", "web", 7, 2, 0)
	e.setAddon(t, store.AddonInstalled, "")
	e.scanWith(t, secImageRef, findings...)
	return e
}

// R2 and R7: the note under the head line, before the chips, with no mark and no remedy of the owner's.
func TestCaravanaImageSecurityTabNote(t *testing.T) {
	e := caravanaScanEnv(t)
	resp, body := e.get(t, "/apps/whoami/security")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d", resp.StatusCode)
	}
	words := text(body)
	if !strings.Contains(words, ruleNote) {
		t.Fatalf("the tab lacks the R2 note:\n%s", words)
	}
	head, note, chips := strings.Index(body, `class="cv-sechead"`), strings.Index(body, "Caravana's own image (Caddy for static sites)"), strings.Index(body, `class="cv-secchips"`)
	if !(head >= 0 && head < note && note < chips) {
		t.Errorf("the note isn't between the head line and the chips (%d, %d, %d)", head, note, chips)
	}
	if !strings.Contains(body, `<p class="cv-secmeta text-fg-2">Caravana's own image`) {
		t.Error("the note isn't a cv-secmeta line in fg-2")
	}
	// No mark in the note, the chips and the count stay, so does Scan now, and no "rebuild the image" row.
	noteLine := body[note-60 : note+len(ruleNote)+40]
	if strings.Contains(noteLine, "cv-mark") {
		t.Errorf("the note has a mark: %s", noteLine)
	}
	for _, want := range []string{"1 critical", "1 medium", "Scan now", "Fixable", "CVE-2026-0001"} {
		if !strings.Contains(words, want) {
			t.Errorf("the tab lacks %q", want)
		}
	}
	for _, not := range []string{"rebuild the image", "Upgrade zlib", "A Caravana update brings the fix."} {
		if strings.Contains(words, not) {
			t.Errorf("the tab says %q", not)
		}
	}
}

// A clean Caravana image has nothing to say: no note. With a finding, even one with no fix, it has it.
func TestCaravanaImageNoteNeedsAFinding(t *testing.T) {
	clean := caravanaEnvWith(t)
	_, body := clean.get(t, "/apps/whoami/security")
	if strings.Contains(text(body), "Caravana's own image") || !strings.Contains(text(body), "no known vulnerabilities") {
		t.Errorf("a clean Caravana image's tab:\n%s", text(body))
	}
	unfixable := caravanaEnvWith(t, secFindingFor("f3", "CVE-2024-0003", vulns.Medium, "openssl", "3.0.1", ""))
	_, body = unfixable.get(t, "/apps/whoami/security")
	if !strings.Contains(text(body), ruleNote) {
		t.Errorf("a Caravana image with a finding has no note:\n%s", text(body))
	}
}

// An owner's image keeps its remedy and has no note.
func TestOwnersImageSecurityTabKeepsItsRemedy(t *testing.T) {
	e := installedWithScan(t)
	_, body := e.get(t, "/apps/whoami/security")
	words := text(body)
	if strings.Contains(words, "Caravana's own image") {
		t.Error("an owner's image is called Caravana's")
	}
	if !strings.Contains(words, "rebuild the image") {
		t.Errorf("the owner's image lost its remedy:\n%s", words)
	}
}

// The image of Caravana's static site under an owner's own service is the owner's: its Security tab has the remedy
// and none of Caravana's words, and the app is raised for it.
func TestCaravanaDigestUnderAnOwnersServiceIsTheOwners(t *testing.T) {
	e := scannedWhoami(t, whoamiApp(), // no Site: the owner's service
		secFindingFor("f1", "CVE-2026-0001", vulns.Critical, "zlib", "1.3.2-r1", "1.4-r0"))
	for _, path := range []string{"/apps/whoami/security", "/apps", "/ops/security"} {
		resp, body := e.get(t, path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		words := text(body)
		for _, not := range []string{"Caravana's own image", "Caravana's own: Caddy", "A Caravana update brings the fix", "Open Updates"} {
			if strings.Contains(words, not) {
				t.Errorf("GET %s says %q for an owner's app", path, not)
			}
		}
	}
	_, body := e.get(t, "/apps/whoami/security")
	if !strings.Contains(text(body), "rebuild the image") {
		t.Errorf("the owner's image lost its remedy:\n%s", text(body))
	}
}

// R3 and R7: an app whose only findings are in Caravana's image has no tag, no needs-you line and no tab mark.
func TestCaravanaImageRaisesNothingOnTheApp(t *testing.T) {
	e := caravanaScanEnv(t)
	for _, path := range []string{"/apps", "/ops", "/apps/whoami", "/apps/whoami/deployments", "/apps/whoami/security"} {
		resp, body := e.get(t, path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", path, resp.StatusCode)
		}
		// The history entry's count line counts the findings too: none of them is the owner's.
		for _, not := range []string{"cv-find ", "with a fixable vulnerability", "whoami has fixable vulnerabilities", "cv-deploy-vulns"} {
			if strings.Contains(body, not) || strings.Contains(text(body), not) {
				t.Errorf("GET %s has %q", path, not)
			}
		}
		if i := strings.Index(body, `id="tab-security"`); i >= 0 {
			tab := body[i : i+strings.Index(body[i:], "</a>")]
			if strings.Contains(tab, "cv-mark") || strings.Contains(tab, "cv-tab-count") {
				t.Errorf("GET %s: the Security tab has a mark or a count: %s", path, tab)
			}
		}
	}
}

// R3 for the history entry's count line: an entry that runs a Caravana image and an owner's counts only the
// owner's, and one that runs only Caravana's has no line.
func TestHistoryCountLineLeavesCaravanaImagesOut(t *testing.T) {
	const ownersRef = "acme/web@sha256:7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a7a"
	e := caravanaScanEnv(t) // secImageRef is Caravana's, with 1 critical and 1 medium
	e.scanWith(t, ownersRef,
		secFindingFor("g1", "CVE-2025-0001", vulns.High, "curl", "8.0", "8.1"),
		secFindingFor("g2", "CVE-2025-0002", vulns.High, "busybox", "1.35.0", ""))
	scans, err := e.Svc.ScansOf(context.Background(), "whoami", []string{secImageRef, ownersRef})
	if err != nil {
		t.Fatal(err)
	}
	if _, has := scans[secImageRef]; has || len(scans) != 1 {
		t.Fatalf("ScansOf = %v, want only the owner's image", scans)
	}
	if got := vulnLine(map[string]string{"web": secImageRef, "worker": ownersRef}, scans); got != "2 high" {
		t.Errorf("mixed entry's line = %q, want only the owner's counts", got)
	}
	if got := vulnLine(map[string]string{"web": secImageRef}, scans); got != "" {
		t.Errorf("Caravana-only entry's line = %q, want none", got)
	}
}

// R4: the needs-you list for an admin: the item is the last line of the Security group, with Open Updates; the
// summary is the whole sentence when it is alone.
func TestCaravanaImageInTheNeedsYouList(t *testing.T) {
	e := caravanaScanEnv(t)
	_, body := e.get(t, "/apps")
	group := regionBetween(t, body, `<details class="cv-need-group" id="needs-security">`, `</details>`)
	words := text(group)
	if !strings.Contains(words, ruleWhole) {
		t.Errorf("the summary isn't R4's sentence:\n%s", words)
	}
	if !strings.Contains(words, "Caravana's own image whoami@") || !strings.Contains(words, "It clears when a Caravana update pins a fixed image.") {
		t.Errorf("the item's sentence is missing:\n%s", words)
	}
	if !strings.Contains(group, `href="/ops/updates" class="cv-btn cv-btn-secondary cv-btn-sm">Open Updates</a>`) {
		t.Errorf("the action isn't Open Updates:\n%s", group)
	}
	summary := regionBetween(t, group, "<summary", "</summary>")
	if !strings.Contains(summary, "cv-mark-warning") || strings.Contains(summary, "cv-mark-failed") {
		t.Errorf("the alone summary isn't the warning mark: %s", summary)
	}
	if strings.ContainsAny(text(summary), "0123456789") {
		t.Errorf("the alone summary has a count: %q", text(summary))
	}
	// The list's row count: the group is one row, and no separate row was made for the item.
	if strings.Count(body, "Open Updates") != 1 {
		t.Errorf("Open Updates appears %d times on the home, want once", strings.Count(body, "Open Updates"))
	}
}

// R4 mixed: the summary is the app lines' and the counts leave the image out; the image is the last line.
func TestSecurityGroupWithCaravanaImages(t *testing.T) {
	pl := places{}
	alone := securityGroupOf([]service.AttentionItem{caravanaItem()}, pl, true)
	if alone == nil || alone.Whole != ruleWhole || alone.Mark != "warning" || len(alone.Apps) != 0 || len(alone.Images) != 1 ||
		alone.OperatorHref != "/ops/security" || alone.Lead != nil || len(alone.Counts) != 0 {
		t.Fatalf("alone = %+v", alone)
	}
	if got := alone.Images[0]; got.Text.String() != ruleSentence() || got.Action != "Open Updates" || got.Href != "/ops/updates" {
		t.Errorf("image line = %q %q %q, want R4's sentence and Open Updates", got.Text.String(), got.Action, got.Href)
	}

	mixed := securityGroupOf([]service.AttentionItem{
		vulnItem("blog", "", "", "", "zlib", true, false), caravanaItem(), vulnItem("api", "", "", "", "curl", false, false)}, pl, true)
	if mixed == nil || mixed.Whole != "" || mixed.Mark != "failed" || len(mixed.Apps) != 2 || len(mixed.Images) != 1 {
		t.Fatalf("mixed = %+v", mixed)
	}
	if head := mixed.Lead.String() + mixed.Rest(); head != "2 apps have fixable vulnerabilities: 1 critical package, 1 high package." {
		t.Errorf("the mixed summary counts the image: %q", head)
	}
	// Only high findings in apps plus the image: still a warning, the image never raises the mark.
	high := securityGroupOf([]service.AttentionItem{vulnItem("api", "", "", "", "curl", false, false), caravanaItem()}, pl, false)
	if high.Mark != "warning" || high.OperatorHref != "" {
		t.Errorf("high + image = %+v", high)
	}
	// Without the image item there is no image line (a member's list has none).
	if g := securityGroupOf([]service.AttentionItem{vulnItem("api", "", "", "", "curl", false, false)}, pl, false); len(g.Images) != 0 {
		t.Errorf("a list without the item has image lines: %+v", g.Images)
	}
}

// R7: a member sees no admin item.
func TestMemberSeesNoCaravanaImageItem(t *testing.T) {
	e := caravanaScanEnv(t)
	ctx := context.Background()
	inv, err := e.Svc.InvitePerson(ctx, service.PersonInput{Email: "member@example.com", OrgRole: service.OrgMember,
		Projects: []service.ProjectRole{{Project: app.DefaultProject, Role: service.RoleView}}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Svc.AcceptInvite(ctx, inv.Token, "a long enough password 1", "203.0.113.5")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.Auth.StartSessionFor(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	member := &http.Cookie{Name: "caravana_session", Value: sess.Value}
	resp, body := e.do(t, request{path: "/apps", cookies: []*http.Cookie{member}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /apps as a member = %d", resp.StatusCode)
	}
	for _, not := range []string{"Caravana's own image", "Caravana's own images", "Open Updates"} {
		if strings.Contains(text(body), not) {
			t.Errorf("a member sees %q", not)
		}
	}
	// The admin does.
	if _, body := e.get(t, "/apps"); !strings.Contains(text(body), ruleWhole) {
		t.Error("the admin doesn't see the item")
	}
}

// R5 and the banner: Operator › Security.
func TestCaravanaImageOnOperatorSecurity(t *testing.T) {
	e := caravanaScanEnv(t)
	resp, body := e.get(t, "/ops/security")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d", resp.StatusCode)
	}
	table := imagesTable(t, body)
	if !strings.Contains(text(table), ruleOwnName) {
		t.Errorf("the images table lacks %q:\n%s", ruleOwnName, text(table))
	}
	if !strings.Contains(table, `<span class="cv-secmeta text-fg-2">Caravana's own: Caddy for static sites</span>`) {
		t.Errorf("R5's line isn't fg-2 under the reference:\n%s", table)
	}
	words := text(body)
	if !strings.Contains(words, "Caravana's own image whoami@") || !strings.Contains(words, "It clears when a Caravana update pins a fixed image.") {
		t.Errorf("the banner is missing:\n%s", words)
	}
	if !strings.Contains(body, `href="/ops/updates" class="cv-btn cv-btn-secondary cv-btn-sm">Open Updates</a>`) {
		t.Error("the banner has no Open Updates")
	}
	// An owner's image has no such line.
	o := installedWithScan(t)
	_, obody := o.get(t, "/ops/security")
	if strings.Contains(text(obody), "Caravana's own") {
		t.Error("an owner's image is marked as Caravana's")
	}
}

// R6 and R7: the redeploy entry says "by Caravana", draws its note and has no warning mark.
func TestSiteImageRedeployIsANoteNotAWarning(t *testing.T) {
	const message = "Caravana moved the site to its updated image for static sites: `caravana-static@1a2b3c4d5e6f`, was `caddy@003a97808e78`."
	const wantNote = "Caravana moved the site to its updated image for static sites: caravana-static@1a2b3c4d5e6f, was caddy@003a97808e78."
	e := newConsoleEnv(t)
	e.seed(t, whoamiApp(),
		seedDeploy{ID: "w1", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 1},
		seedDeploy{ID: "w2", Trigger: app.TriggerUpdate, Status: store.StatusHealthy, Version: 2,
			Warns: []app.Warning{{Field: "services[0].image", Message: message}}},
		seedDeploy{ID: "w3", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 3,
			Warns: []app.Warning{{Field: "services[0].image", Message: message}}})
	_, body := e.get(t, "/apps/whoami/deployments")
	entry := func(id string) string {
		i := strings.Index(body, `id="deployment-`+id+`"`)
		if i < 0 {
			t.Fatalf("no entry %s", id)
		}
		rest := body[i+1:]
		if j := strings.Index(rest, `id="deployment-`); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	update := entry("w2")
	if !strings.Contains(text(update), "by Caravana") {
		t.Errorf("the entry doesn't say by Caravana:\n%s", text(update))
	}
	if !strings.Contains(update, `<p class="cv-deploy-note">Caravana moved the site`) || !strings.Contains(text(update), wantNote) {
		t.Errorf("the note line is missing:\n%s", update)
	}
	if !strings.Contains(update, `<span class="cv-inline-mono text-fg-1">caravana-static@1a2b3c4d5e6f</span>`) {
		t.Error("the new image isn't in mono")
	}
	if strings.Contains(update, "cv-deploy-warnings") || strings.Contains(update, "services[0].image") {
		t.Errorf("the redeploy entry draws a warning:\n%s", update)
	}
	// Another trigger keeps drawing it as a warning.
	other := entry("w3")
	if !strings.Contains(other, "cv-deploy-warnings") || strings.Contains(other, `<p class="cv-deploy-note">Caravana moved`) {
		t.Errorf("a manual deploy's image warning isn't a warning:\n%s", other)
	}
	// The rail says the same words.
	_, home := e.get(t, "/apps")
	if !strings.Contains(text(home), "by Caravana") {
		t.Errorf("the Activity rail lacks the who-words:\n%s", text(home))
	}
}

// The note is drawn from whichever sentence the service recorded: the move to Caravana's image, or to the image the
// installation sets.
func TestSiteImageNoteParsesBothSentences(t *testing.T) {
	for _, tc := range []struct{ message, want string }{
		{"Caravana moved the site to its updated image for static sites: `caravana-static@1a2b3c4d5e6f`, was `caddy@003a97808e78`.",
			"Caravana moved the site to its updated image for static sites: caravana-static@1a2b3c4d5e6f, was caddy@003a97808e78."},
		{"Caravana moved the site to the image this installation sets for static sites: `mycaddy@1a2b3c4d5e6f`, was `caddy@003a97808e78`.",
			"Caravana moved the site to the image this installation sets for static sites: mycaddy@1a2b3c4d5e6f, was caddy@003a97808e78."},
	} {
		rec := store.DeploymentRecord{Deployment: app.Deployment{Trigger: app.TriggerUpdate},
			Warnings: []app.Warning{{Field: "services[0].image", Message: tc.message}, {Field: "x", Message: "other"}}}
		note, rest := siteImageNote(rec)
		if note.String() != tc.want || len(rest) != 1 || rest[0].Field != "x" {
			t.Errorf("siteImageNote(%q) = %q, rest %v", tc.message, note.String(), rest)
		}
		monos := 0
		for _, p := range note {
			if p.Mono {
				monos++
			}
		}
		if monos != 2 {
			t.Errorf("the two names aren't in mono: %v", note)
		}
	}
}

func TestTriggerUpdateWho(t *testing.T) {
	if got := triggerWords(app.TriggerUpdate); got != "by Caravana" {
		t.Errorf("triggerWords = %q", got)
	}
	rec := store.DeploymentRecord{Deployment: app.Deployment{Trigger: app.TriggerUpdate}}
	if got := deployWho(rec, true).String(); got != "by Caravana" {
		t.Errorf("deployWho = %q", got)
	}
}
