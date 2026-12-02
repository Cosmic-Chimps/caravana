package ui

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/vulns"
)

// Keeping images current (feature 066), phase C: the designer's rulings R1 to R5 in
// specs/066-keep-images-current/contracts/console.md, word for word. Candidates and scans are written
// into the store, as the other Security tests do, so no scanner and no registry run.

// imgFound is when the candidates of these tests were found.
const imgFound = "2026-11-30T08:00:00Z"

// imgLive are the live image's findings: two criticals with a fix.
func imgLive() []vulns.Finding {
	return []vulns.Finding{
		secFindingFor("f1", "CVE-2024-0001", vulns.Critical, "zlib", "1.2.11-r3", "1.2.12-r0"),
		secFindingFor("f2", "CVE-2024-0002", vulns.Critical, "openssl", "3.0.1", "3.0.2"),
	}
}

// imgEnv is a console whose whoami app is live and scanned (imgLive), on the 1st of December.
func imgEnv(t *testing.T) *consoleEnv {
	t.Helper()
	e := newConsoleEnv(t)
	e.Clock.Set(secTime(t, "2026-12-01T12:00:00Z"))
	e.seed(t, whoamiApp(), seedDeploy{ID: "w1", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 7})
	e.copies("whoami", "web", 7, 2, 0)
	e.setAddon(t, store.AddonInstalled, "")
	e.scanWith(t, secImageRef, imgLive()...)
	return e
}

// offer stores the candidate of whoami's web service and, when scanned, the findings of its image.
func (e *consoleEnv) offer(t *testing.T, kind, ref string, scanned bool, findings ...vulns.Finding) {
	t.Helper()
	ctx := context.Background()
	if err := e.Store.UpsertImageCandidate(ctx, store.ImageCandidate{AppID: "whoami", Service: "web", Kind: kind, Current: secImageRef,
		Ref: ref, Image: secUpdateImage, FoundAt: secTime(t, imgFound)}); err != nil {
		t.Fatalf("UpsertImageCandidate: %v", err)
	}
	if scanned {
		e.scanWith(t, secUpdateImage, findings...)
	}
}

// imgLine is the Security tab's line of the first service, from its tag to the next, as text.
func imgLine(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `class="cv-secpanel cv-secsvc"`)
	if i < 0 {
		t.Fatalf("no service panel:\n%s", page)
	}
	return text(page[i:])
}

func TestSecurityTabNewerImageLines(t *testing.T) {
	const (
		tagRef   = "traefik/whoami:latest"
		better   = `<p class="text-base text-fg-1" title="` + secUpdateImage + `">`
		quiet    = `<p class="cv-secmeta text-fg-2" title="` + secUpdateImage + `">`
		failed   = `<p class="text-sm text-fg-1" title="` + secUpdateImage + `"><span class="cv-mark cv-mark-warning" aria-hidden="true"></span> `
		updateBt = `>Update</button>`
	)
	cases := []struct {
		name   string
		setup  func(t *testing.T, e *consoleEnv)
		want   string // the sentence, word for word
		open   string // the tag it is drawn in
		button bool
	}{
		{"better, a moved tag: leaves out remain when nothing remains", func(t *testing.T, e *consoleEnv) { e.offer(t, store.ImageKindTag, tagRef, true) },
			"traefik/whoami:latest points to a newer image, found Nov 30. Updating fixes 2 critical. It adds none.", better, true},
		{"better, some remain", func(t *testing.T, e *consoleEnv) {
			e.offer(t, store.ImageKindTag, tagRef, true, secFindingFor("f2", "CVE-2024-0002", vulns.Critical, "openssl", "3.0.1", "3.0.2"))
		}, "traefik/whoami:latest points to a newer image, found Nov 30. Updating fixes 1 critical; 1 critical remains. It adds none.", better, true},
		{"better, a newer patch", func(t *testing.T, e *consoleEnv) {
			e.useImage(t, "ghcr.io/acme/hollo:0.6.5")
			e.offer(t, store.ImageKindPatch, "ghcr.io/acme/hollo:0.6.7", true)
		},
			"hollo 0.6.7 is out, a newer patch of 0.6.5. Updating fixes 2 critical. It adds none.", better, true},
		{"better, a newer minor, and a high finding it adds", func(t *testing.T, e *consoleEnv) {
			e.useImage(t, "ghcr.io/acme/hollo:0.6.5")
			e.offer(t, store.ImageKindMinor, "ghcr.io/acme/hollo:0.7.0", true, secFindingFor("f9", "CVE-2025-0009", vulns.High, "curl", "8.0", "8.1"))
		}, "hollo 0.7.0 is out, a newer minor version than 0.6.5. Updating fixes 2 critical. It adds 1 high.", better, true},
		{"not better: it fixes none", func(t *testing.T, e *consoleEnv) { e.offer(t, store.ImageKindTag, tagRef, true, imgLive()...) },
			"A newer image is out, but it fixes none of these.", quiet, false},
		{"not better: it adds a critical", func(t *testing.T, e *consoleEnv) {
			e.offer(t, store.ImageKindTag, tagRef, true, secFindingFor("f9", "CVE-2025-0009", vulns.Critical, "curl", "8.0", "8.1"))
		}, "A newer image is out, but it adds 1 critical, so it isn't offered.", quiet, false},
		{"checking", func(t *testing.T, e *consoleEnv) { e.offer(t, store.ImageKindTag, tagRef, false) },
			"A newer image is out; it is being checked for vulnerabilities.", quiet, false},
		{"checking, the scan of the candidate failed: its reason", func(t *testing.T, e *consoleEnv) {
			e.offer(t, store.ImageKindTag, tagRef, false)
			if err := e.Store.RecordScanTry(context.Background(), secUpdateImage, store.ScanFailed, "The scanner couldn't read the image.", secTime(t, secScannedAt)); err != nil {
				t.Fatal(err)
			}
		}, "A newer image is out, but it couldn't be checked for vulnerabilities. The scanner couldn't read the image.", quiet, false},
		{"failed: the Update button stays", func(t *testing.T, e *consoleEnv) {
			e.offer(t, store.ImageKindTag, tagRef, true)
			if err := e.Store.MarkImageCandidateFailed(context.Background(), "whoami", "web", secUpdateImage, secTime(t, "2026-11-30T10:00:00Z")); err != nil {
				t.Fatal(err)
			}
		}, "Updating to the newer image failed on Nov 30 and was rolled back. Automatic updates won't try it again.", failed, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := imgEnv(t)
			tc.setup(t, e)
			for _, path := range []string{"/apps/whoami/security", "/parts/apps/whoami/security"} {
				resp, page := e.get(t, path)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("GET %s = %d", path, resp.StatusCode)
				}
				if line := imgLine(t, page); !strings.Contains(line, tc.want) {
					t.Errorf("GET %s: the line lacks %q:\n%s", path, tc.want, line)
				}
				if !strings.Contains(page, tc.open) {
					t.Errorf("GET %s: the sentence isn't drawn in %s:\n%s", path, tc.open, page)
				}
				if got := strings.Contains(page, updateBt); got != tc.button {
					t.Errorf("GET %s: the Update button is %v, want %v", path, got, tc.button)
				}
				if tc.button && (!strings.Contains(page, `action="/apps/whoami/image-updates"`) || !strings.Contains(page, `name="service" value="web"`) ||
					!strings.Contains(page, `name="revision" value="`+e.revisionOf(t, "whoami")+`"`)) {
					t.Errorf("GET %s: the Update form lacks its action, service or revision:\n%s", path, page)
				}
				// The candidate's digest is in the title and never in the sentence.
				if strings.Contains(imgLine(t, page), "sha256:9999") {
					t.Errorf("GET %s: a digest is in the sentence", path)
				}
			}
			if strings.Contains(tc.open, "cv-btn-primary") {
				t.Error("the sentence's tag is a button")
			}
		})
	}

	t.Run("a button the viewer may not press is no button, and the line stays", func(t *testing.T) {
		e := imgEnv(t)
		e.offer(t, store.ImageKindTag, tagRef, true)
		cookie := e.memberCookie(t, service.RoleView)
		resp, page := e.do(t, request{path: "/apps/whoami/security", cookies: []*http.Cookie{cookie}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET = %d", resp.StatusCode)
		}
		if !strings.Contains(imgLine(t, page), "points to a newer image, found Nov 30.") {
			t.Errorf("a viewer doesn't read the line:\n%s", imgLine(t, page))
		}
		for _, not := range []string{updateBt, "Check now", "Scan now", ">Save</button>", `action="/apps/whoami/image-updates"`, `action="/apps/whoami/image-updates/check"`} {
			if strings.Contains(page, not) {
				t.Errorf("a viewer sees %q", not)
			}
		}
		// The section is read, greyed, with the existing words.
		if !strings.Contains(page, `<fieldset class="cv-fieldset" disabled>`) || !strings.Contains(text(page), "Your role here is to look: changing how this app updates its images is for people who maintain it.") {
			t.Errorf("a viewer's section isn't read-only:\n%s", text(page))
		}
		// And the post is refused.
		if resp, _ := e.post(t, cookie, "/apps/whoami/image-updates", url.Values{"service": {"web"}, "revision": {"x"}}); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a viewer's Update = %d, want 403", resp.StatusCode)
		}
	})

	t.Run("nothing: no newer image, no line", func(t *testing.T) {
		e := imgEnv(t)
		_, page := e.get(t, "/apps/whoami/security")
		if panels := text(page[:strings.Index(page, `id="image-updates"`)]); strings.Contains(panels, "newer image") || strings.Contains(page, updateBt) {
			t.Errorf("a service with no candidate has a line:\n%s", panels)
		}
	})
}

func TestSecurityTabRebuildLines(t *testing.T) {
	t.Run("git: Build again posts the app's Deploy", func(t *testing.T) {
		e := newConsoleEnv(t)
		e.Clock.Set(secTime(t, "2026-12-01T12:00:00Z"))
		a := whoamiApp()
		a.ID = "shop"
		a.Services[0].Domains[0].Host = "shop.example.com"
		a.Services[0].Build = &app.Build{Repository: "https://github.com/acme/web.git", Branch: "main", Access: "public"}
		e.seed(t, a, seedDeploy{ID: "d1", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 3})
		e.copies("shop", "web", 3, 1, 0)
		e.setAddon(t, store.AddonInstalled, "")
		_, page := e.get(t, "/apps/shop/security")
		want := "Built from main of github.com/acme/web. Build it again to take the newest base image."
		if !strings.Contains(text(page), want) {
			t.Fatalf("the page lacks %q:\n%s", want, text(page))
		}
		if !strings.Contains(page, `<form method="post" action="/apps/shop/deploy"><button type="submit" class="cv-btn cv-btn-secondary cv-btn-sm">Build again</button></form>`) {
			t.Errorf("no Build again form:\n%s", page)
		}
		if strings.Contains(page, ">Update</button>") {
			t.Error("a built service has an Update button")
		}
	})

	t.Run("ci: a link to the guide", func(t *testing.T) {
		e := newConsoleEnv(t)
		e.setAddon(t, store.AddonInstalled, "")
		a := whoamiApp()
		a.ID = "web"
		a.Services[0].Image = "ghcr.io/acme/web:1"
		a.Services[0].Domains[0].Host = "web.example.com"
		e.seed(t, a, seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 3,
			Origin: &app.Origin{Commit: "abc1234", Repository: "acme/web", Ref: "main"}})
		e.copies("web", "web", 3, 1, 0)
		_, page := e.get(t, "/apps/web/security")
		if !strings.Contains(text(page), "Built by your CI (acme/web). Rebuild it there with a fresh base image: how (opens in a new tab).") {
			t.Errorf("the page lacks the CI sentence:\n%s", text(page))
		}
		if !strings.Contains(page, extHTML(imageUpdatesGuide, "how")) {
			t.Errorf("the link to the guide's recipe is missing:\n%s", page)
		}
		if strings.Contains(page, "Build again") || strings.Contains(page, ">Update</button>") {
			t.Error("a CI-built service has a button")
		}
	})
}

func TestImageUpdatesSectionBelowThePanels(t *testing.T) {
	e := imgEnv(t)
	_, page := e.get(t, "/apps/whoami/security")
	panel, section := strings.Index(page, `class="cv-secpanel cv-secsvc"`), strings.Index(page, `id="image-updates"`)
	if panel < 0 || section < panel {
		t.Fatalf("the settings (at %d) aren't after the panels (at %d)", section, panel)
	}
	// Check now is at the panel's end, beside Scan now.
	scan, check := strings.Index(page, ">Scan now</button>"), strings.Index(page, ">Check now</button>")
	if scan < 0 || check < scan || check > section {
		t.Errorf("Check now (at %d) isn't beside Scan now (at %d), before the section (at %d)", check, scan, section)
	}
	words := text(page[section:])
	for _, want := range []string{"Image updates", "Update automatically", "Off", "When the tag points to a newer image", "Also to a newer patch version",
		"Only an image that fixes critical or high findings and adds no critical is deployed. A failed update isn't tried again.",
		"Start in", "Any hour", "00:00 UTC", "23:00 UTC", "Automatic updates start only in this hour.", ">Save<"} {
		if want == ">Save<" {
			if !strings.Contains(page[section:], want) {
				t.Errorf("the section has no Save button")
			}
			continue
		}
		if !strings.Contains(words, want) {
			t.Errorf("the section lacks %q:\n%s", want, words)
		}
	}
	// No service looks for versions: the third radio is greyed with its hint.
	if !regexp.MustCompile(`<input type="radio" name="auto" value="patch" disabled`).MatchString(page) ||
		!strings.Contains(words, "Turn on patch versions for a service below first.") {
		t.Errorf("the third radio isn't greyed with its hint:\n%s", words)
	}
	// The latest tag is no version: no row for it.
	if strings.Contains(words, "Newer versions of") || strings.Contains(words, "Never a new major version.") {
		t.Errorf("a service with no version tag has a row:\n%s", words)
	}

	t.Run("a version tag has its row and enables the third radio once it is on", func(t *testing.T) {
		e := imgEnv(t)
		a := e.storedApp(t, "whoami")
		a.Services[0].Image = "ghcr.io/acme/hollo:0.6.5"
		if _, err := e.Store.SaveApp(context.Background(), a, nil); err != nil {
			t.Fatal(err)
		}
		_, page := e.get(t, "/apps/whoami/security")
		words := text(page[strings.Index(page, `id="image-updates"`):])
		for _, want := range []string{"Newer versions of 0.6.5", "Never a new major version.", "Patch versions (0.6.x)", "Minor versions (0.x)"} {
			if !strings.Contains(words, want) {
				t.Errorf("the row lacks %q:\n%s", want, words)
			}
		}
		if !regexp.MustCompile(`<input type="radio" name="auto" value="patch" disabled`).MatchString(page) {
			t.Error("the third radio isn't greyed before any service looks for versions")
		}
		// Turn versions on, and the radio is no longer greyed.
		if resp, _ := e.postForm(t, "/apps/whoami/image-updates/settings", url.Values{"auto": {"tag"}, "version.web": {"patch"}}); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("save = %d", resp.StatusCode)
		}
		_, page = e.get(t, "/apps/whoami/security")
		if regexp.MustCompile(`<input type="radio" name="auto" value="patch"[^>]* disabled`).MatchString(page) || !strings.Contains(page, `name="version.web" value="patch" checked`) {
			t.Errorf("the third radio is greyed once a service looks for patch versions:\n%s", text(page))
		}
	})
}

func TestSaveImageUpdateSettings(t *testing.T) {
	e := imgEnv(t)
	hollo := func(t *testing.T, e *consoleEnv) {
		a := e.storedApp(t, "whoami")
		a.Services[0].Image = "ghcr.io/acme/hollo:0.6.5"
		if _, err := e.Store.SaveApp(context.Background(), a, nil); err != nil {
			t.Fatal(err)
		}
	}
	hollo(t, e)

	resp, _ := e.postForm(t, "/apps/whoami/image-updates/settings", url.Values{"auto": {"patch"}, "hour": {"4"}, "version.web": {"minor"}})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/apps/whoami/security?saved=1#image-updates" {
		t.Fatalf("save = %d to %q, want 303 to the saved notice", resp.StatusCode, resp.Header.Get("Location"))
	}
	set, err := e.Svc.ImageUpdateSettings(context.Background(), "whoami")
	if err != nil || set.Auto != "patch" || set.Hour == nil || *set.Hour != 4 || set.Versions["web"] != "minor" {
		t.Fatalf("stored = %+v, %v", set, err)
	}
	_, page := e.get(t, "/apps/whoami/security?saved=1")
	if !strings.Contains(text(page), "Saved.") || !strings.Contains(page, `<option value="4" selected>04:00 UTC</option>`) {
		t.Errorf("the saved section isn't drawn with its notice and the typed hour:\n%s", text(page))
	}

	t.Run("a greyed radio posts nothing: the saved choice is kept", func(t *testing.T) {
		if resp, _ := e.postForm(t, "/apps/whoami/image-updates/settings", url.Values{"hour": {""}, "version.web": {"minor"}}); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("save = %d", resp.StatusCode)
		}
		set, _ := e.Svc.ImageUpdateSettings(context.Background(), "whoami")
		if set.Auto != "patch" || set.Hour != nil {
			t.Errorf("stored = %+v, want patch kept and any hour", set)
		}
	})

	for _, c := range []struct {
		name string
		form url.Values
		at   string // the input the message is drawn at
		want string
	}{
		{"a bad auto is drawn at the radios", url.Values{"auto": {"always"}}, "iu-auto-error", "Must be off, tag or patch."},
		{"an hour out of range is drawn at the select", url.Values{"auto": {"tag"}, "hour": {"25"}}, "iu-hour-error", "Must be an hour from 0 to 23 (UTC), or empty for any hour."},
		{"an hour that isn't a number is drawn at the select", url.Values{"auto": {"tag"}, "hour": {"later"}}, "iu-hour-error", secBadHour},
		{"a bad line for a service is drawn at its row", url.Values{"auto": {"tag"}, "version.web": {"major"}}, "iu-ver-web-error", "Must be patch or minor."},
	} {
		t.Run(c.name, func(t *testing.T) {
			resp, page := e.postForm(t, "/apps/whoami/image-updates/settings", c.form)
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("save = %d, want 422", resp.StatusCode)
			}
			i := strings.Index(page, `id="`+c.at+`"`)
			if i < 0 || !strings.Contains(text(page[i:i+400]), c.want) {
				t.Errorf("the message %q isn't drawn at %s:\n%s", c.want, c.at, text(page))
			}
		})
	}
}

func TestCheckNowOnTheTab(t *testing.T) {
	e := imgEnv(t)
	resp, _ := e.postForm(t, "/apps/whoami/image-updates/check", url.Values{})
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/apps/whoami/security?checking=1" {
		t.Fatalf("Check now = %d to %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	_, page := e.get(t, "/apps/whoami/security?checking=1")
	if !strings.Contains(text(page), "Checking for newer images. The result shows here when the scans are done.") {
		t.Errorf("the notice is missing:\n%s", text(page))
	}
	// Without the scanner the tab doesn't exist, and a check is refused, never redirected.
	off := newConsoleEnv(t)
	off.seed(t, whoamiApp(), seedDeploy{ID: "w1", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 7})
	if resp, _ := off.postForm(t, "/apps/whoami/image-updates/check", url.Values{}); resp.StatusCode != http.StatusConflict {
		t.Errorf("Check now without the scanner = %d, want 409", resp.StatusCode)
	}
}

func TestUpdatePost(t *testing.T) {
	t.Run("a stale page is refused with the usual sentence, drawn on the tab", func(t *testing.T) {
		e := imgEnv(t)
		e.offer(t, store.ImageKindTag, "traefik/whoami:latest", true)
		resp, page := e.postForm(t, "/apps/whoami/image-updates", url.Values{"service": {"web"}, "revision": {"0000000000000000"}})
		if resp.StatusCode != http.StatusConflict || !strings.Contains(text(page), changedSincePage) || !strings.Contains(page, `id="security"`) {
			t.Errorf("stale update = %d:\n%s", resp.StatusCode, text(page))
		}
		if n := e.deployCount(t, "whoami"); n != 1 {
			t.Errorf("a refused update made a deployment: %d", n)
		}
	})
	t.Run("a service with nothing to update to is refused, never a redirect", func(t *testing.T) {
		e := imgEnv(t)
		resp, page := e.postForm(t, "/apps/whoami/image-updates", url.Values{"service": {"web"}, "revision": {e.revisionOf(t, "whoami")}})
		if resp.StatusCode != http.StatusConflict || !strings.Contains(text(page), "There is no newer image that fixes anything to update to.") {
			t.Errorf("no candidate = %d:\n%s", resp.StatusCode, text(page))
		}
	})
	t.Run("a form with no revision is refused", func(t *testing.T) {
		e := imgEnv(t)
		if resp, _ := e.postForm(t, "/apps/whoami/image-updates", url.Values{"service": {"web"}}); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("no revision = %d, want 400", resp.StatusCode)
		}
	})
	t.Run("the update is deployed on the page's revision and goes back to the tab", func(t *testing.T) {
		e := imgEnv(t)
		e.offer(t, store.ImageKindTag, "traefik/whoami:latest", true)
		e.Reg.AddIndex("traefik/whoami", "latest", strings.TrimPrefix(secUpdateImage, "traefik/whoami@"))
		resp, page := e.postForm(t, "/apps/whoami/image-updates", url.Values{"service": {"web"}, "revision": {e.revisionOf(t, "whoami")}})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/apps/whoami/deployments" {
			t.Fatalf("update = %d to %q:\n%s", resp.StatusCode, resp.Header.Get("Location"), text(page))
		}
		var found *store.DeploymentRecord
		for _, d := range e.deployments(t, "whoami") {
			if d.ImageUpdate != nil {
				found = &d
			}
		}
		if found == nil || found.Deployment.Trigger != app.TriggerConsole || found.ImageUpdate.Services[0].Service != "web" {
			t.Fatalf("no deployment recorded the update: %+v", found)
		}
	})
}

func TestHistoryNoteAndWho(t *testing.T) {
	healthy := func(up *app.ImageUpdate) store.DeploymentRecord {
		return store.DeploymentRecord{Status: store.StatusHealthy, ImageUpdate: up}
	}
	svc := func(name, ref, kind string, crit, high int) app.ImageUpdateService {
		return app.ImageUpdateService{Service: name, Ref: ref, Kind: kind, FixesCritical: crit, FixesHigh: high}
	}
	cases := []struct {
		name string
		rec  store.DeploymentRecord
		want string
	}{
		{"one service, a tag", healthy(&app.ImageUpdate{Services: []app.ImageUpdateService{svc("web", "louislam/uptime-kuma:1", "tag", 6, 2)}}),
			"Updated the image of web: fixes 6 critical and 2 high."},
		{"one service, a version", healthy(&app.ImageUpdate{Services: []app.ImageUpdateService{svc("web", "ghcr.io/acme/hollo:0.6.7", "patch", 6, 0)}}),
			"Updated web to hollo 0.6.7: fixes 6 critical."},
		{"several services", healthy(&app.ImageUpdate{Services: []app.ImageUpdateService{svc("web", "a:1", "tag", 4, 0), svc("worker", "b:1", "tag", 2, 2)}}),
			"Updated the images of web and worker: fixes 6 critical and 2 high."},
		{"high only", healthy(&app.ImageUpdate{Services: []app.ImageUpdateService{svc("web", "a:1", "tag", 0, 3)}}), "Updated the image of web: fixes 3 high."},
		{"an ordinary deployment has no note", healthy(nil), ""},
		{"a failed update updated nothing", store.DeploymentRecord{Status: store.StatusFailed,
			ImageUpdate: &app.ImageUpdate{Services: []app.ImageUpdateService{svc("web", "a:1", "tag", 1, 0)}}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := imageUpdateSentence(tc.rec).String(); got != tc.want {
				t.Errorf("note = %q, want %q", got, tc.want)
			}
		})
	}
	// The names are mono, like the replaced note's.
	got := imageUpdateSentence(healthy(&app.ImageUpdate{Services: []app.ImageUpdateService{svc("web", "ghcr.io/acme/hollo:0.6.7", "patch", 1, 0)}}))
	if !got[1].Mono || got[1].Text != "web" || !got[3].Mono || got[3].Text != "hollo" || !got[5].Mono || got[5].Text != "0.6.7" {
		t.Errorf("parts = %+v", got)
	}

	// The who-words: "by image updates" in the entry, one source for the words.
	if got := triggerWords(app.TriggerAutoUpdate); got != "by image updates" {
		t.Errorf("triggerWords(autoupdate) = %q", got)
	}
	if got := triggerWords(app.TriggerUpdate); got != "by Caravana" {
		t.Errorf("065's update says %q: it stays by Caravana", got)
	}
	e := imgEnv(t)
	e.seed(t, apiApp(), seedDeploy{ID: "a1", Trigger: app.TriggerAutoUpdate, Status: store.StatusHealthy, Version: 2})
	_, page := e.get(t, "/apps/api/deployments")
	if !strings.Contains(text(page), "by image updates") || strings.Contains(text(page), "on its own") {
		t.Errorf("the entry doesn't say who in the designer's words:\n%s", text(page))
	}
}

func TestNewerImageColumn(t *testing.T) {
	e := imgEnv(t)
	e.offer(t, store.ImageKindTag, "traefik/whoami:latest", true)
	for _, id := range []string{"app-b", "app-c", "app-d"} {
		e.flagged(t, id)
	}
	_, page := e.get(t, "/ops/security")
	table := imagesTable(t, page)
	if !strings.Contains(table, `<th scope="col">Newer image</th>`) {
		t.Fatalf("the column isn't headed Newer image:\n%s", table)
	}
	// Four apps are offered it: three are linked and the rest counted.
	cells := regexp.MustCompile(`(?s)<td>(.*?)</td>`).FindAllStringSubmatch(table, -1)
	if len(cells) < 3 {
		t.Fatalf("the row has %d cells:\n%s", len(cells), table)
	}
	newer := cells[2][1]
	if n := strings.Count(newer, `<a href="/apps/`); n != 3 || !strings.Contains(text(newer), "+1") {
		t.Errorf("the cell isn't three links and +1:\n%s", newer)
	}
	t.Run("no offer, no apps: a dash", func(t *testing.T) {
		e := imgEnv(t)
		_, page := e.get(t, "/ops/security")
		table := imagesTable(t, page)
		if !strings.Contains(table, `<td><span class="text-fg-2">—</span></td>`) {
			t.Errorf("an image with no newer one has no dash:\n%s", table)
		}
	})
	t.Run("the button, beside Scan all now, posts the check and says so", func(t *testing.T) {
		e := imgEnv(t)
		_, page := e.get(t, "/ops/security")
		scan, check := strings.Index(page, ">Scan all now</button>"), strings.Index(page, `<form method="post" action="/ops/security/image-updates/check"><button type="submit" class="cv-btn cv-btn-secondary cv-btn-sm">Check for newer images</button></form>`)
		if scan < 0 || check < scan {
			t.Fatalf("no Check for newer images beside Scan all now:\n%s", page)
		}
		resp, _ := e.postForm(t, "/ops/security/image-updates/check", url.Values{})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/ops/security?checking=1" {
			t.Fatalf("check = %d to %q", resp.StatusCode, resp.Header.Get("Location"))
		}
		_, page = e.get(t, "/ops/security?checking=1")
		if !strings.Contains(text(page), "Checking for newer images. The result shows here when the scans are done.") {
			t.Errorf("the notice is missing:\n%s", text(page))
		}
		// A member is refused: it is the installation's.
		member := e.memberCookie(t, service.RoleView)
		if resp, _ := e.post(t, member, "/ops/security/image-updates/check", url.Values{}); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a member's check = %d, want 403", resp.StatusCode)
		}
	})
}

// Findings nothing can fix are counted on the Security tab and Operator › Security, and raised nowhere: no
// needs-you line, no tag under the status and no mark on the tab (R3).
func TestFindingsWithNoUpdateAreNeverRaised(t *testing.T) {
	e := newConsoleEnv(t)
	e.scanFixableCritical(t)
	a := whoamiApp()
	a.ID = "app-a"
	a.Services[0].Domains[0].Host = "app-a.example.com"
	e.seed(t, a, seedDeploy{ID: "d-app-a", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 7})
	e.copies("app-a", "web", 7, 2, 0) // no candidate: nothing to update to

	_, page := e.get(t, "/apps")
	if strings.Contains(page, `id="needs-security"`) || strings.Contains(text(needsRegion(t, page)), "vulnerabilit") {
		t.Errorf("the Apps page raises a finding nothing can fix:\n%s", text(needsRegion(t, page)))
	}
	// The row still tells the count, as a plain fact: no mark, nothing about an update (task w9vf).
	row := e.rowOf(t, "app-a")
	tag := row[strings.Index(row, "cv-find"):]
	tag = tag[:strings.Index(tag, "</a>")]
	if !strings.Contains(text(tag), "1 critical") || strings.Contains(tag, "cv-mark") || strings.Contains(tag, "update fixes") {
		t.Errorf("the row's tag isn't the plain count:\n%s", tag)
	}
	if got, want := h1Text(t, page), "1 app healthy."; got != want {
		t.Errorf("headline = %q, want %q", got, want)
	}
	_, tab := e.get(t, "/apps/app-a/security")
	head := securityTabOf(t, tab)
	if strings.Contains(head, "cv-tab-mark") || !strings.Contains(head, `<span class="cv-tab-count">1</span>`) {
		t.Errorf("the tab should count the finding with no mark: %s", head)
	}
	// The findings are there, counted.
	if !strings.Contains(text(tab), "1 critical") || !strings.Contains(text(tab), "zlib") {
		t.Errorf("the Security tab doesn't count them:\n%s", text(tab))
	}
	_, ops := e.get(t, "/ops/security")
	if !strings.Contains(text(imagesTable(t, ops)), "1 critical") {
		t.Errorf("Operator › Security doesn't count them:\n%s", text(imagesTable(t, ops)))
	}

	// A known exploited finding with no update is raised, with its own sentence.
	e2 := newConsoleEnv(t)
	e2.setAddon(t, store.AddonInstalled, "")
	kev := secFindingFor("f1", "CVE-2024-0001", vulns.High, "zlib", "1.2.11-r3", "1.2.12-r0")
	kev.KEV = true
	e2.scanWith(t, secImageRef, kev)
	if err := e2.Store.SaveScanSettings(context.Background(), store.ScanSettings{NotifyLevel: "high"}); err != nil {
		t.Fatal(err)
	}
	e2.seed(t, a, seedDeploy{ID: "d-app-a", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 7})
	e2.copies("app-a", "web", 7, 2, 0)
	_, page = e2.get(t, "/apps")
	region := needsRegion(t, page)
	if !strings.Contains(text(region), "app-a has a known exploited vulnerability and no update.") || !strings.Contains(region, ">Open findings</a>") || strings.Contains(region, "See the update") {
		t.Errorf("a known exploited finding with no update isn't raised as R3 says:\n%s", text(region))
	}
	// Its tag is marked, with nothing about an update.
	row = e2.rowOf(t, "app-a")
	tag = row[strings.Index(row, "cv-find"):]
	tag = tag[:strings.Index(tag, "</a>")]
	if !strings.Contains(tag, "cv-mark cv-mark-warning") || !strings.Contains(text(tag), "1 high") || strings.Contains(tag, "update fixes") {
		t.Errorf("a known exploited finding's tag isn't marked:\n%s", tag)
	}
	if got, want := h1Text(t, page), "1 app healthy. A known exploited vulnerability in 1 app."; got != want {
		t.Errorf("headline = %q, want %q", got, want)
	}
}

// The Update, Check and Save forms, and the line a viewer reads, hold no digest of a candidate outside a title
// and no secret: nothing of a registry or the scanner is drawn.
func TestUpdateFormsCarryOnlyTheirFields(t *testing.T) {
	e := imgEnv(t)
	e.offer(t, store.ImageKindTag, "traefik/whoami:latest", true)
	_, page := e.get(t, "/apps/whoami/security")
	// The only place the candidate's digest appears is a title attribute.
	body := strings.ReplaceAll(page, `title="`+secUpdateImage+`"`, "")
	if strings.Contains(body, "sha256:9999") {
		t.Errorf("the candidate's digest is drawn outside a title:\n%s", body)
	}
}

// memberCookie is the session of a person who is invited with the role in the Default project and has signed in.
func (e *consoleEnv) memberCookie(t *testing.T, role service.Role) *http.Cookie {
	t.Helper()
	ctx := context.Background()
	inv, err := e.Svc.InvitePerson(ctx, service.PersonInput{Email: "member@example.com", OrgRole: service.OrgMember,
		Projects: []service.ProjectRole{{Project: app.DefaultProject, Role: role}}})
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
	return &http.Cookie{Name: "caravana_session", Value: sess.Value}
}

// useImage stores whoami's web service with another image (a version tag), as the owner's last save would.
func (e *consoleEnv) useImage(t *testing.T, image string) {
	t.Helper()
	a := e.storedApp(t, "whoami")
	a.Services[0].Image = image
	if _, err := e.Store.SaveApp(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
}

// A static site serves its files from Caravana's own image, which Caravana moves itself: the Security tab has no Image
// updates section and no Check now for it (caravana_docs' point 4).
func TestAStaticSiteHasNoImageUpdates(t *testing.T) {
	site := app.App{ID: "docs", Services: []app.Service{{Name: "web", Site: &app.Site{Archive: strings.Repeat("a", 64)}}}}
	if canUpdateImages(site) {
		t.Error("canUpdateImages(a static site) = true, want false")
	}
	if !canUpdateImages(whoamiApp()) {
		t.Error("canUpdateImages(whoami) = false, want true")
	}
}

// The deploy check (044) refusing an Update, or any console deploy, is said where the owner is, never the error
// page: at the image's field when the form has one, else as the form's notice.
func TestADeployCheckRefusalIsWorded(t *testing.T) {
	refusal := &service.ImageVulnerableError{Field: "services[0].image", Service: "web", Image: "acme/web@sha256:1",
		Finding: vulns.Finding{CVE: "CVE-2022-37434", Severity: vulns.Critical, Package: "zlib", Version: "1.2.11-r3", FixedIn: []string{"1.2.12-r2"}}}
	status, notice, ok := refuseDeploy(&deployForm{}, refusal)
	if !ok || status != http.StatusUnprocessableEntity {
		t.Fatalf("refuseDeploy = %d, %v; want 422 with words", status, ok)
	}
	if words := notice.String(); !strings.Contains(words, "CVE-2022-37434") || !strings.Contains(words, "nothing was deployed") {
		t.Errorf("notice = %q", words)
	}
	form := &deployForm{Fields: []deployField{{}}}
	if status, notice, ok := refuseDeploy(form, refusal); !ok || status != http.StatusUnprocessableEntity || notice != nil ||
		!strings.Contains(form.Fields[0].Error, "zlib") {
		t.Errorf("on a form with the image field: %d, %v, notice %v, field error %q", status, ok, notice, form.Fields[0].Error)
	}
}

// TestSecurityTabNewerVersionHint is task x3wc's line, word for word (the designer's R1 to R7 and R10): a newer
// version that is out while the service's version line is off is said, quietly, with a link to that line's row.
func TestSecurityTabNewerVersionHint(t *testing.T) {
	const quiet = `<p class="cv-secmeta text-fg-2">`
	// kuma is imgEnv with whoami's web service on uptime-kuma's image of the given tag, and a hint for it.
	kuma := func(t *testing.T, tag, patch, minor string) *consoleEnv {
		t.Helper()
		e := imgEnv(t)
		a := e.storedApp(t, "whoami")
		a.Services[0].Image = "louislam/uptime-kuma:" + tag
		if _, err := e.Store.SaveApp(context.Background(), a, nil); err != nil {
			t.Fatal(err)
		}
		if err := e.Store.UpsertImageHint(context.Background(), store.ImageHint{AppID: "whoami", Service: "web", Ref: "louislam/uptime-kuma:" + tag, Patch: patch, Minor: minor}); err != nil {
			t.Fatalf("UpsertImageHint: %v", err)
		}
		return e
	}
	link := func(line string) string { return `<a href="#iu-ver-web">Turn on ` + line + ` versions</a>.` }
	cases := []struct {
		name, tag, patch, minor, want, link string
	}{
		{"a newer patch", "2.5.12", "2.5.13", "",
			"uptime-kuma 2.5.13 is out, a newer patch of 2.5.12, but it isn't scanned or offered while newer versions are off. Turn on patch versions.", link("patch")},
		{"a newer minor", "2.5.12", "", "2.6.1",
			"uptime-kuma 2.6.1 is out, a newer minor version than 2.5.12, but it isn't scanned or offered while newer versions are off. Turn on minor versions.", link("minor")},
		{"both: the link asks for patch versions", "2.5.12", "2.5.13", "2.6.1",
			"uptime-kuma 2.5.13 is out, a newer patch of 2.5.12, and 2.6.1, a newer minor version; neither is scanned or offered while newer versions are off. Turn on patch versions.", link("patch")},
		{"a two-number tag: the minor sentence only", "2.5", "", "2.6",
			"uptime-kuma 2.6 is out, a newer minor version than 2.5, but it isn't scanned or offered while newer versions are off. Turn on minor versions.", link("minor")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := kuma(t, tc.tag, tc.patch, tc.minor)
			for _, path := range []string{"/apps/whoami/security", "/parts/apps/whoami/security"} {
				_, page := e.get(t, path)
				if line := imgLine(t, page); !strings.Contains(line, tc.want) {
					t.Errorf("GET %s: the line lacks %q:\n%s", path, tc.want, line)
				}
				if !strings.Contains(page, quiet) || !strings.Contains(page, tc.link) {
					t.Errorf("GET %s: the line isn't quiet with its link %s:\n%s", path, tc.link, page)
				}
			}
			// The link lands on the service's row of the Image updates section.
			if _, page := e.get(t, "/apps/whoami/security"); !strings.Contains(page, `<div class="cv-setrow" id="iu-ver-web">`) {
				t.Errorf("the row the link points to has no id:\n%s", page)
			}
		})
	}

	t.Run("a viewer reads the sentence without the link", func(t *testing.T) {
		e := kuma(t, "2.5.12", "2.5.13", "")
		cookie := e.memberCookie(t, service.RoleView)
		_, page := e.do(t, request{path: "/apps/whoami/security", cookies: []*http.Cookie{cookie}})
		if !strings.Contains(imgLine(t, page), "uptime-kuma 2.5.13 is out, a newer patch of 2.5.12, but it isn't scanned or offered while newer versions are off.") {
			t.Errorf("a viewer doesn't read the line:\n%s", imgLine(t, page))
		}
		if strings.Contains(page, `href="#iu-ver-web"`) || strings.Contains(imgLine(t, page), "Turn on patch versions.") {
			t.Errorf("a viewer has the link:\n%s", page)
		}
	})

	t.Run("after a 066 line and its Update button", func(t *testing.T) {
		e := kuma(t, "2.5.12", "2.5.13", "")
		e.offer(t, store.ImageKindTag, "louislam/uptime-kuma:2.5.12", true)
		_, page := e.get(t, "/apps/whoami/security")
		better, button, hint := strings.Index(page, "points to a newer image"), strings.Index(page, ">Update</button>"), strings.Index(page, "is out, a newer patch of")
		if better < 0 || button < better || hint < button {
			t.Errorf("the hint (at %d) isn't after the better line (at %d) and its button (at %d):\n%s", hint, better, button, page)
		}
	})

	t.Run("nothing while the line is on", func(t *testing.T) {
		e := kuma(t, "2.5.12", "2.5.13", "")
		if resp, _ := e.postForm(t, "/apps/whoami/image-updates/settings", url.Values{"auto": {"off"}, "version.web": {"patch"}}); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("save = %d", resp.StatusCode)
		}
		if _, page := e.get(t, "/apps/whoami/security"); strings.Contains(page, "is out, a newer patch of") {
			t.Errorf("a service whose line is on has the hint:\n%s", imgLine(t, page))
		}
	})

	t.Run("nothing once the stored tag moved on", func(t *testing.T) {
		e := kuma(t, "2.5.12", "2.5.13", "")
		a := e.storedApp(t, "whoami")
		a.Services[0].Image = "louislam/uptime-kuma:2.5.13"
		if _, err := e.Store.SaveApp(context.Background(), a, nil); err != nil {
			t.Fatal(err)
		}
		if _, page := e.get(t, "/apps/whoami/security"); strings.Contains(page, "is out, a newer patch of") {
			t.Errorf("a hint for another tag is drawn:\n%s", imgLine(t, page))
		}
	})

	t.Run("no Apps home mark, no tab mark and no needs-you from a hint", func(t *testing.T) {
		e := kuma(t, "2.5.12", "2.5.13", "")
		_, page := e.get(t, "/apps")
		if strings.Contains(page, `id="needs-security"`) || strings.Contains(text(needsRegion(t, page)), "vulnerabilit") || strings.Contains(page, "2.5.13") {
			t.Errorf("the Apps page raises the hint:\n%s", text(needsRegion(t, page)))
		}
		row := e.rowOf(t, "whoami")
		if i := strings.Index(row, "cv-find"); i >= 0 {
			tag := row[i:]
			if tag = tag[:strings.Index(tag, "</a>")]; strings.Contains(tag, "cv-mark") || strings.Contains(tag, "2.5.13") {
				t.Errorf("the row's findings tag is marked or names the hint:\n%s", tag)
			}
		}
		_, tab := e.get(t, "/apps/whoami/security")
		if strings.Contains(securityTabOf(t, tab), "cv-tab-mark") {
			t.Errorf("the tab is marked: %s", securityTabOf(t, tab))
		}
	})
}
