package main

// console-image-updates (feature 066, tasks.md T016): keeping images current through the console's own
// pages and forms, over HTTP the way a browser does it. A tag of the gate's registry moves; Check now
// finds the newer image; the Security tab says it fixes the zlib critical and adds none (the designer's
// R1); Update posts and goes to the Deployments tab, whose entry says what it updated (R5); and the Image
// updates section saves a setting. It installs the scanner (about 2 minutes: the database is 204 MB) and
// removes it again.

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
)

const (
	consoleUpdatesApp   = "con066"
	consoleUpdatesImage = updRepository + ":console"
)

func (c *console) consoleImageUpdates(t *testing.T) {
	const id = consoleUpdatesApp
	c.ensureSignedIn(t)
	nomad := c.g.target.Nomad
	user, pass := "cupd"+c.g.run, "pw-"+c.g.run
	registryPath := "/v1/registries/" + gateRegistryHost
	clean := func() {
		for _, p := range []string{"/v1/apps/" + id, registryPath} {
			if resp, err := c.g.apiRequest(http.MethodDelete, p, "", ""); err == nil {
				resp.Body.Close()
			}
		}
		for _, job := range []string{"gate-registry", "gate-upd-copy"} {
			_, _, _ = nomad.Jobs().Deregister(job, true, nil)
		}
		_, _ = nomad.Variables().Delete(deploy.RegistryVariablePath(gateRegistryHost), nil)
		if metas, _, err := nomad.Variables().PrefixList("nomad/jobs/"+id+"/", nil); err == nil {
			for _, m := range metas {
				_, _ = nomad.Variables().Delete(m.Path, nil)
			}
		}
		c.g.removeScanner()
	}
	clean() // leftovers of an aborted run
	c.appGone(t, id)
	t.Cleanup(clean)

	get := func(path string) string {
		t.Helper()
		resp, body := c.get(t, path)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d:\n%s", path, resp.StatusCode, pageText(body))
		}
		return body
	}
	post303 := func(path string, form url.Values, wantPrefix string) {
		t.Helper()
		resp, body := c.post(t, path, form)
		loc := resp.Header.Get("Location")
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(loc, wantPrefix) {
			t.Fatalf("POST %s = %d → %q, want 303 to %s…:\n%s", path, resp.StatusCode, loc, wantPrefix, pageText(body))
		}
	}

	// The scanner, the registry with alpine 3.14.0 under a tag, and an app that runs it.
	c.g.sendWant(t, http.StatusAccepted, http.MethodPut, "/v1/addons/image-scanner", "")
	waitFor(t, "the image scanner to be installed", 10*time.Minute, func() bool {
		a := c.g.scanAddonQuiet()
		if a.State == "failed" {
			t.Fatalf("the install failed: %s", a.Reason)
		}
		return a.State == "installed"
	})
	user2, pass2 := "cupdb"+c.g.run, "pw2-"+c.g.run
	if _, _, err := nomad.Jobs().Register(gateRegistryJob(user, pass, user2, pass2), nil); err != nil {
		t.Fatalf("register the registry job: %v", err)
	}
	waitFor(t, "the registry to answer 401 on "+gateRegistryHost, 3*time.Minute, c.g.registryAnswers401)
	c.g.copyImages(t, "gate-upd-copy", user, pass, [2]string{scanOldImage, consoleUpdatesImage})
	c.g.sendWant(t, http.StatusOK, http.MethodPut, registryPath, `{"username":"`+user+`","password":"`+pass+`"}`)
	c.g.deployScanApp(t, id, consoleUpdatesImage)
	live := c.g.waitScanned(t, id, "", 10*time.Minute)

	// The tag points at nothing newer: the tab has no offer and no button.
	page := get("/apps/" + id + "/security")
	if strings.Contains(pageText(page), consoleUpdatesImage+" points to a newer image") || strings.Contains(page, `action="/apps/`+id+`/image-updates"`) {
		t.Errorf("the Security tab offers an update before the tag moved:\n%s", pageText(page))
	}
	if !strings.Contains(page, `action="/apps/`+id+`/image-updates/check"`) {
		t.Error("the Security tab has no Check now form")
	}

	// The tag moves; Check now through the form; the tab says what the newer image does.
	c.g.copyImages(t, "gate-upd-copy", user, pass, [2]string{scanFixedImage, consoleUpdatesImage})
	post303("/apps/"+id+"/image-updates/check", url.Values{}, "/apps/"+id+"/security")
	cand := c.g.waitCandidate(t, id, 10*time.Minute)
	if !cand.Verdict.Better {
		t.Fatalf("the candidate = %+v, want a better one", cand)
	}
	page = get("/apps/" + id + "/security")
	text := pageText(page)
	if !strings.Contains(text, consoleUpdatesImage+" points to a newer image, found ") ||
		!regexp.MustCompile(`Updating fixes \d+ critical( and \d+ high)?[;.]`).MatchString(text) || !strings.Contains(text, "It adds none.") {
		t.Errorf("the Security tab lacks the better sentence for %s:\n%s", consoleUpdatesImage, text)
	}
	if !strings.Contains(page, `action="/apps/`+id+`/image-updates"`) {
		t.Fatalf("the Security tab has no Update form:\n%s", text)
	}

	// Update posts the form the page drew (the service and the revision) and goes to the Deployments tab.
	before := c.latestDeployment(t, id)
	post303("/apps/"+id+"/image-updates", formValuesAction(t, page, "/apps/"+id+"/image-updates"), "/apps/"+id+"/deployments")
	var after gateDeployment
	waitFor(t, "the update's deployment to be recorded", time.Minute, func() bool {
		d := c.latestDeployment(t, id)
		after = gateDeployment{ID: d.ID}
		return d.ID != before.ID
	})
	if final := c.g.waitFinalOf(t, id, after.ID, 5*time.Minute); final.Status != "healthy" || final.Digests["web"] != cand.Image {
		t.Fatalf("the update ended %s on %q: %s, want healthy on %s", final.Status, final.Digests["web"], final.Error, cand.Image)
	}
	history := pageText(get("/apps/" + id + "/deployments"))
	if !regexp.MustCompile(`Updated the image of web\s*: fixes \d+ critical`).MatchString(history) {
		t.Errorf("the history entry doesn't say what the update fixed:\n%s", history)
	}
	waitFor(t, "the offer to go from the Security tab", 2*time.Minute, func() bool {
		return !strings.Contains(pageText(get("/apps/"+id+"/security")), consoleUpdatesImage+" points to a newer image")
	})
	if live.Image == cand.Image {
		t.Error("the candidate was the image already running")
	}

	// The Image updates section saves a setting, and refuses an hour that doesn't exist at its input.
	page = get("/apps/" + id + "/security")
	if !strings.Contains(page, `id="image-updates"`) || !strings.Contains(pageText(page), "Update automatically") {
		t.Fatalf("the Security tab has no Image updates section:\n%s", pageText(page))
	}
	form := url.Values{"auto": {"tag"}, "hour": {"5"}}
	post303("/apps/"+id+"/image-updates/settings", form, "/apps/"+id+"/security?saved=1")
	saved := get("/apps/" + id + "/security?saved=1")
	if !strings.Contains(pageText(saved), "Saved.") || !regexp.MustCompile(`<option value="5" selected`).MatchString(saved) ||
		!regexp.MustCompile(`name="auto"[^>]*value="tag"[^>]*checked|value="tag"[^>]*name="auto"[^>]*checked|name="auto"[^>]*checked[^>]*value="tag"|checked[^>]*name="auto"[^>]*value="tag"`).MatchString(saved) {
		t.Errorf("the saved setting isn't what was posted:\n%s", pageText(saved))
	}
	var set updAppView
	c.g.getJSON(t, "/v1/apps/"+id+"/image-updates", &set)
	if set.Settings.Auto != "tag" || set.Settings.Hour == nil || *set.Settings.Hour != 5 {
		t.Errorf("the API reads the settings %+v, want auto tag at 5", set.Settings)
	}
	resp, body := c.post(t, "/apps/"+id+"/image-updates/settings", url.Values{"auto": {"tag"}, "hour": {"99"}})
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(pageText(body), "hour from 0 to 23") {
		t.Errorf("an hour of 99 = %d, want 422 with the hour's error:\n%s", resp.StatusCode, pageText(body))
	}
}
