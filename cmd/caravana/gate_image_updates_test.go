package main

// The image-updates gate step (feature 066, specs/066-keep-images-current/tasks.md T016): the newer
// image of a tag that moved, found by Check now, scanned, judged better, deployed by Update, and
// deployed again on its own by the automatic setting. It uses the gate's password-protected registry
// (the tag is moved by copying another alpine onto it) and the image scanner add-on, which the step
// installs and removes like image-scan does; runGate lists it after image-scan.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
)

const (
	updManualApp   = "lab066"  // updated by hand
	updAutoApp     = "lab066b" // updated by Caravana
	updRepository  = gateRegistryHost + "/upd/alpine"
	updManualImage = updRepository + ":manual"
	updAutoImage   = updRepository + ":auto"
)

// The parts of getImageUpdates the steps read.
type updCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
}

type updVerdictView struct {
	Scanned  bool      `json:"scanned"`
	Fixes    updCounts `json:"fixes"`
	Remains  updCounts `json:"remains"`
	Adds     updCounts `json:"adds"`
	Better   bool      `json:"better"`
	KEVFixed int       `json:"kevFixed"`
}

type updView struct {
	Kind        string         `json:"kind"`
	Ref         string         `json:"ref"`
	Image       string         `json:"image"`
	Current     string         `json:"current"`
	Scan        string         `json:"scan"`
	Reason      string         `json:"reason"`
	Verdict     updVerdictView `json:"verdict"`
	FailedImage string         `json:"failedImage"`
	Failed      bool           `json:"failed"`
}

type updServiceView struct {
	Service string   `json:"service"`
	Image   string   `json:"image"`
	Update  *updView `json:"update"`
	Rebuild string   `json:"rebuild"`
}

type updAppView struct {
	App       string `json:"app"`
	Installed bool   `json:"installed"`
	Settings  struct {
		Auto     string            `json:"auto"`
		Hour     *int              `json:"hour"`
		Versions map[string]string `json:"versions"`
	} `json:"settings"`
	Services []updServiceView `json:"services"`
}

// updDeployment is a deployment as the step reads it: what it ran, who started it, what it updated.
type updDeployment struct {
	ID          string            `json:"id"`
	Status      string            `json:"status"`
	Trigger     string            `json:"trigger"`
	Digests     map[string]string `json:"digests"`
	Error       string            `json:"error"`
	ImageUpdate *struct {
		Services []struct {
			Service       string `json:"service"`
			From          string `json:"from"`
			To            string `json:"to"`
			Ref           string `json:"ref"`
			Kind          string `json:"kind"`
			FixesCritical int    `json:"fixesCritical"`
			FixesHigh     int    `json:"fixesHigh"`
		} `json:"services"`
	} `json:"imageUpdate"`
}

// attentionUpdate is the update an image_vulnerable item of /v1/attention carries.
type attentionUpdate struct {
	Ref           string `json:"ref"`
	Kind          string `json:"kind"`
	FixesCritical int    `json:"fixesCritical"`
	FixesHigh     int    `json:"fixesHigh"`
}

func (g *gate) imageUpdates(t *testing.T, id string) updAppView {
	t.Helper()
	var v updAppView
	g.getJSON(t, "/v1/apps/"+id+"/image-updates", &v)
	return v
}

// waitCandidate waits for the app's first service to have a candidate whose scan has ended and, when
// better is true, whose verdict says it's better. A scan that failed or was skipped fails the step.
func (g *gate) waitCandidate(t *testing.T, id string, within time.Duration) updView {
	t.Helper()
	var got updView
	waitFor(t, id+"'s candidate to be scanned and judged", within, func() bool {
		v := g.imageUpdates(t, id)
		if len(v.Services) != 1 || v.Services[0].Update == nil {
			return false
		}
		got = *v.Services[0].Update
		if got.Scan == "failed" || got.Scan == "skipped" {
			t.Fatalf("%s: the scan of the candidate %s ended %s: %s", id, got.Image, got.Scan, got.Reason)
		}
		return got.Scan == "ok" && got.Verdict.Scanned
	})
	return got
}

// attentionUpdateOf is the update of the image_vulnerable item of the app's service, and whether there is one.
func (g *gate) attentionUpdateOf(t *testing.T, appID string) (*attentionUpdate, bool) {
	t.Helper()
	var att struct {
		Items []struct {
			Kind   string           `json:"kind"`
			AppID  string           `json:"appId"`
			Update *attentionUpdate `json:"update"`
		} `json:"items"`
	}
	g.getJSON(t, "/v1/attention", &att)
	found := false
	for _, it := range att.Items {
		if it.Kind == "image_vulnerable" && it.AppID == appID {
			found = true
			if it.Update != nil {
				return it.Update, true
			}
		}
	}
	return nil, found
}

func (g *gate) updDeploymentsOf(t *testing.T, appID string) []updDeployment {
	t.Helper()
	var list struct {
		Deployments []updDeployment `json:"deployments"`
	}
	g.getJSON(t, "/v1/apps/"+appID+"/deployments?limit=20", &list)
	return list.Deployments
}

func (g *gate) updDeploymentFull(t *testing.T, appID, id string) updDeployment {
	t.Helper()
	var d updDeployment
	g.getJSON(t, "/v1/apps/"+appID+"/deployments/"+id, &d)
	return d
}

// removeScanner removes the add-on and waits for it to be gone, whatever state it is in.
func (g *gate) removeScanner() {
	waitUntil(10*time.Minute, func() bool {
		switch g.scanAddonQuiet().State {
		case "available":
			return true
		case "installed", "failed":
			if r, err := g.apiRequest(http.MethodDelete, "/v1/addons/image-scanner", "", ""); err == nil {
				r.Body.Close()
			}
		}
		return false
	})
}

// copyImages runs a one-off skopeo job that copies each src to its dst in the gate's registry, with
// the credentials in the job's env, and waits for it. Copying onto a tag that exists moves the tag.
func (g *gate) copyImages(t *testing.T, id, user, pass string, pairs ...[2]string) {
	t.Helper()
	nomad := g.target.Nomad
	job := gateSkopeoJob(user, pass)
	job.ID, job.Name = new(id), new(id)
	script := "set -e;"
	for _, p := range pairs {
		script += ` skopeo copy --dest-creds "$U:$P" --dest-tls-verify=false docker://` + p[0] + ` docker://` + p[1] + `;`
	}
	job.TaskGroups[0].Tasks[0].Config["args"] = []string{script}
	_, _, _ = nomad.Jobs().Deregister(id, true, nil)
	if _, _, err := nomad.Jobs().Register(job, nil); err != nil {
		t.Fatalf("register %s: %v", id, err)
	}
	defer func() { _, _, _ = nomad.Jobs().Deregister(id, true, nil) }()
	var failure string
	waitFor(t, id+" to copy the images", 10*time.Minute, func() bool {
		stubs, _, err := nomad.Jobs().Allocations(id, false, nil)
		if err != nil {
			return false
		}
		for _, s := range stubs {
			switch s.ClientStatus {
			case "complete":
				return true
			case "failed":
				failure = "the allocation failed"
				if state := s.TaskStates["skopeo"]; state != nil {
					for _, ev := range state.Events {
						failure += "; " + ev.DisplayMessage
					}
				}
				return true
			}
		}
		return false
	})
	if failure != "" {
		t.Fatalf("%s could not copy the images: %s", id, failure)
	}
}

// imageUpdatesStep (feature 066): keeping images current, from a moved tag to the update.
//
//	a. install the scanner; two apps run alpine 3.14.0 from tags of the gate's registry; the zlib
//	   finding is in the first one's scan, and with the tag unmoved there is no candidate and
//	   Update is 409 no_image_update;
//	b. the tag moves (alpine 3.14.10 is copied onto it): Check now finds the candidate, kind tag,
//	   scans it, and judges it better (it fixes the zlib critical and adds none);
//	c. needs-you has the item, with the update; Update is 202, the deployment ends healthy with
//	   imageUpdate and the scanned digest (the job runs it), the stored image is untouched, and the
//	   finding, the item and the candidate are gone;
//	d. the second app is set to update on its own in the current UTC hour; its tag moves; a deployment
//	   with trigger autoupdate ends healthy;
//	e. a deploy token of the second app is refused the first app's update (403 token_scope) and may
//	   ask for its own (here 409: nothing to update);
//	f. the registry's password is in no answer or log.
func (g *gate) imageUpdatesStep(t *testing.T) {
	nomad := g.target.Nomad
	user, pass := "upd"+g.run, "s3cret-sentinel-066-"+g.run
	registryPath := "/v1/registries/" + gateRegistryHost
	tokenID := ""

	clean := func() {
		for _, p := range []string{"/v1/apps/" + updManualApp, "/v1/apps/" + updAutoApp, registryPath} {
			if resp, err := g.apiRequest(http.MethodDelete, p, "", ""); err == nil {
				resp.Body.Close()
			}
		}
		if tokenID != "" {
			if resp, err := g.apiRequest(http.MethodDelete, "/v1/tokens/"+tokenID, "", ""); err == nil {
				resp.Body.Close()
			}
		}
		for _, id := range []string{"gate-registry", "gate-upd-copy"} {
			_, _, _ = nomad.Jobs().Deregister(id, true, nil)
		}
		_, _ = nomad.Variables().Delete(deploy.RegistryVariablePath(gateRegistryHost), nil)
		for _, id := range []string{updManualApp, updAutoApp} {
			if metas, _, err := nomad.Variables().PrefixList("nomad/jobs/"+id+"/", nil); err == nil {
				for _, m := range metas {
					_, _ = nomad.Variables().Delete(m.Path, nil)
				}
			}
		}
		g.removeScanner()
	}
	clean() // leftovers of an aborted run, the scanner included
	t.Cleanup(clean)
	t.Cleanup(func() { logTail(t, g.target) })

	// a. The scanner, the registry with two tags of alpine 3.14.0, the two apps.
	installStart := time.Now()
	g.sendWant(t, http.StatusAccepted, http.MethodPut, "/v1/addons/image-scanner", "")
	waitFor(t, "the image scanner to be installed", 10*time.Minute, func() bool {
		a := g.scanAddon(t)
		if a.State == "failed" {
			t.Fatalf("the install failed: %s", a.Reason)
		}
		return a.State == "installed"
	})
	t.Logf("install took %v", time.Since(installStart).Round(time.Second))

	user2, pass2 := "updb"+g.run, "pw2-"+g.run
	if _, _, err := nomad.Jobs().Register(gateRegistryJob(user, pass, user2, pass2), nil); err != nil {
		t.Fatalf("register the registry job: %v", err)
	}
	waitFor(t, "the registry to answer 401 on "+gateRegistryHost, 3*time.Minute, g.registryAnswers401)
	g.copyImages(t, "gate-upd-copy", user, pass, [2]string{scanOldImage, updManualImage}, [2]string{scanOldImage, updAutoImage})
	payload, _ := json.Marshal(map[string]string{"username": user, "password": pass})
	answers := map[string]string{}
	answers["PUT registry"] = string(g.sendWant(t, http.StatusOK, http.MethodPut, registryPath, string(payload)))

	g.deployScanApp(t, updManualApp, updManualImage)
	g.deployScanApp(t, updAutoApp, updAutoImage)
	first := g.waitScanned(t, updManualApp, "", 10*time.Minute)
	oldImage := first.Image
	if !strings.HasPrefix(oldImage, updRepository+"@sha256:") {
		t.Fatalf("the first app runs %s, want a digest of %s", oldImage, updRepository)
	}
	hasZlib := false
	for _, f := range first.Scan.Findings {
		hasZlib = hasZlib || f.Advisory == scanAdvisory && f.Package == "zlib" && f.Fixable
	}
	if !hasZlib {
		t.Fatalf("the scan of %s has no fixable %s in zlib (%d findings)", oldImage, scanAdvisory, len(first.Scan.Findings))
	}
	if _, ok := g.attentionUpdateOf(t, updManualApp); ok {
		t.Error("a Security item is open before any update exists: findings with no update aren't raised")
	}

	// The tag hasn't moved: the check finds nothing and Update has nothing to do.
	g.sendWant(t, http.StatusAccepted, http.MethodPost, "/v1/apps/"+updManualApp+"/image-updates/check", "")
	time.Sleep(20 * time.Second)
	if v := g.imageUpdates(t, updManualApp); !v.Installed || len(v.Services) != 1 || v.Services[0].Update != nil {
		t.Errorf("before the tag moves the app's image updates = %+v, want none", v)
	}
	g.refusal(t, http.StatusConflict, "no_image_update", "", http.MethodPost, "/v1/apps/"+updManualApp+"/image-updates", "")
	g.refusal(t, http.StatusConflict, "no_image_update", "services[0]", http.MethodPost, "/v1/apps/"+updManualApp+"/image-updates", `{"services":["web"]}`)

	// b. The tag moves; Check now finds the candidate and the scans judge it.
	moveStart := time.Now()
	g.copyImages(t, "gate-upd-copy", user, pass, [2]string{scanFixedImage, updManualImage})
	g.sendWant(t, http.StatusAccepted, http.MethodPost, "/v1/apps/"+updManualApp+"/image-updates/check", "")
	cand := g.waitCandidate(t, updManualApp, 10*time.Minute)
	t.Logf("tag move to a judged candidate took %v", time.Since(moveStart).Round(time.Second))
	if cand.Kind != "tag" || cand.Ref != updManualImage || cand.Current != oldImage || !strings.HasPrefix(cand.Image, updRepository+"@sha256:") ||
		cand.Image == oldImage || cand.Failed {
		t.Errorf("the candidate = %+v, want kind tag on %s, from %s to another digest of %s", cand, updManualImage, oldImage, updRepository)
	}
	if v := cand.Verdict; !v.Better || v.Fixes.Critical < 1 || v.Adds.Critical != 0 {
		t.Errorf("the verdict = %+v, want better: it fixes the zlib critical and adds no critical", v)
	}

	// c. The item with its update, then Update.
	var up *attentionUpdate
	waitFor(t, "the needs-you item to carry the update", time.Minute, func() bool {
		u, _ := g.attentionUpdateOf(t, updManualApp)
		up = u
		return u != nil
	})
	if up.Kind != "tag" || up.Ref != updManualImage || up.FixesCritical != cand.Verdict.Fixes.Critical || up.FixesHigh != cand.Verdict.Fixes.High {
		t.Errorf("the item's update = %+v, want kind tag on %s fixing %+v", *up, updManualImage, cand.Verdict.Fixes)
	}
	updateStart := time.Now()
	status, raw := g.send(t, http.MethodPost, "/v1/apps/"+updManualApp+"/image-updates", "")
	var started gateDeployment
	if err := json.Unmarshal(raw, &started); status != http.StatusAccepted || err != nil || started.ID == "" {
		t.Fatalf("POST image-updates = %d %s, want 202 with the deployment", status, raw)
	}
	if final := g.waitFinalOf(t, updManualApp, started.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the update ended %s: %s", final.Status, final.Error)
	}
	t.Logf("update to healthy took %v", time.Since(updateStart).Round(time.Second))
	d := g.updDeploymentFull(t, updManualApp, started.ID)
	if d.Trigger != "manual" || d.Digests["web"] != cand.Image || d.ImageUpdate == nil || len(d.ImageUpdate.Services) != 1 {
		t.Fatalf("the deployment = %+v, want trigger manual on the scanned digest %s with its imageUpdate", d, cand.Image)
	}
	if u := d.ImageUpdate.Services[0]; u.Service != "web" || u.From != oldImage || u.To != cand.Image || u.Kind != "tag" || u.Ref != updManualImage ||
		u.FixesCritical != cand.Verdict.Fixes.Critical {
		t.Errorf("the deployment's imageUpdate = %+v, want web from %s to %s", u, oldImage, cand.Image)
	}
	job, _, err := nomad.Jobs().Info(updManualApp, nil)
	if err != nil {
		t.Fatalf("read the job of %s: %v", updManualApp, err)
	}
	if image := job.TaskGroups[0].Tasks[0].Config["image"]; image != cand.Image {
		t.Errorf("Nomad runs %v, want the scanned digest %s", image, cand.Image)
	}
	var rec struct {
		App struct {
			Services []struct {
				Image string `json:"image"`
			} `json:"services"`
		} `json:"app"`
	}
	g.getJSON(t, "/v1/apps/"+updManualApp, &rec)
	if len(rec.App.Services) != 1 || rec.App.Services[0].Image != updManualImage {
		t.Errorf("the stored image after a tag update = %+v, want it untouched: %s", rec.App.Services, updManualImage)
	}
	// What the update fixed is gone: the finding, the item and the candidate.
	now := g.waitScanned(t, updManualApp, oldImage, 10*time.Minute)
	for _, f := range now.Scan.Findings {
		if f.Advisory == scanAdvisory {
			t.Errorf("the updated image still has %s: %+v", scanAdvisory, f)
		}
	}
	waitFor(t, "the item to go from the needs-you list", time.Minute, func() bool {
		_, open := g.attentionUpdateOf(t, updManualApp)
		return !open
	})
	if v := g.imageUpdates(t, updManualApp); len(v.Services) != 1 || v.Services[0].Update != nil {
		t.Errorf("after the update the app's image updates = %+v, want no candidate", v.Services)
	}
	g.refusal(t, http.StatusConflict, "no_image_update", "", http.MethodPost, "/v1/apps/"+updManualApp+"/image-updates", "")

	// d. The second app updates on its own, in the current UTC hour.
	if now := time.Now().UTC(); now.Minute() >= 54 {
		wait := time.Until(now.Truncate(time.Hour).Add(time.Hour + 20*time.Second))
		t.Logf("waiting %v for the next UTC hour, so the app's hour holds while it updates", wait.Round(time.Second))
		time.Sleep(wait)
	}
	hour := time.Now().UTC().Hour()
	var saved struct {
		Auto string `json:"auto"`
		Hour *int   `json:"hour"`
	}
	raw = g.sendWant(t, http.StatusOK, http.MethodPut, "/v1/apps/"+updAutoApp+"/image-updates/settings",
		`{"auto":"tag","hour":`+strconv.Itoa(hour)+`,"versions":{}}`)
	if err := json.Unmarshal(raw, &saved); err != nil || saved.Auto != "tag" || saved.Hour == nil || *saved.Hour != hour {
		t.Fatalf("PUT the settings = %s, want auto tag at hour %d", raw, hour)
	}
	g.refusal(t, http.StatusBadRequest, "invalid_field", "hour", http.MethodPut, "/v1/apps/"+updAutoApp+"/image-updates/settings", `{"auto":"tag","hour":24}`)
	g.refusal(t, http.StatusBadRequest, "invalid_field", "auto", http.MethodPut, "/v1/apps/"+updAutoApp+"/image-updates/settings", `{"auto":"always"}`)
	autoBefore := g.imageUpdates(t, updAutoApp).Services[0].Image
	autoStart := time.Now()
	g.copyImages(t, "gate-upd-copy", user, pass, [2]string{scanFixedImage, updAutoImage})
	g.sendWant(t, http.StatusAccepted, http.MethodPost, "/v1/apps/"+updAutoApp+"/image-updates/check", "")
	var auto updDeployment
	waitFor(t, "a deployment with trigger autoupdate to end healthy", 8*time.Minute, func() bool {
		for _, dep := range g.updDeploymentsOf(t, updAutoApp) {
			if dep.Trigger == "autoupdate" {
				switch dep.Status {
				case "healthy":
					auto = dep
					return true
				case "failed", "reverted", "superseded":
					t.Fatalf("the automatic update ended %s: %s", dep.Status, dep.Error)
				}
			}
		}
		return false
	})
	t.Logf("tag move to the automatic update's healthy deployment took %v", time.Since(autoStart).Round(time.Second))
	auto = g.updDeploymentFull(t, updAutoApp, auto.ID)
	if auto.ImageUpdate == nil || len(auto.ImageUpdate.Services) != 1 || auto.ImageUpdate.Services[0].From != autoBefore ||
		auto.ImageUpdate.Services[0].To != cand.Image || auto.Digests["web"] != cand.Image {
		t.Errorf("the automatic deployment = %+v, want web from %s to %s", auto, autoBefore, cand.Image)
	}
	waitFor(t, "the second app's candidate and item to go", time.Minute, func() bool {
		_, open := g.attentionUpdateOf(t, updAutoApp)
		return !open && g.imageUpdates(t, updAutoApp).Services[0].Update == nil
	})

	// e. A deploy token for the second app.
	raw = g.sendWant(t, http.StatusCreated, http.MethodPost, "/v1/tokens",
		`{"name":"upd066-`+g.run+`","scope":{"project":"default","app":"`+updAutoApp+`"}}`)
	var made struct{ ID, Token string }
	if err := json.Unmarshal(raw, &made); err != nil || made.Token == "" {
		t.Fatalf("create the deploy token: %s", raw)
	}
	tokenID = made.ID
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/apps/" + updManualApp + "/image-updates"},
		{http.MethodGet, "/v1/apps/" + updManualApp + "/image-updates"},
	} {
		status, raw := g.sendAs(t, made.Token, c.method, c.path, "")
		var e struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(raw, &e)
		if status != http.StatusForbidden || e.Error.Code != "token_scope" {
			t.Errorf("%s %s with a deploy token for %s = %d %s, want 403 token_scope", c.method, c.path, updAutoApp, status, raw)
		}
	}
	if status, raw := g.sendAs(t, made.Token, http.MethodPost, "/v1/apps/"+updAutoApp+"/image-updates", ""); status != http.StatusConflict ||
		!strings.Contains(string(raw), "no_image_update") {
		t.Errorf("POST its own app's image-updates with the deploy token = %d %s, want 409 no_image_update", status, raw)
	}

	// f. The registry password is in no answer or log.
	for _, p := range []string{"/v1/registries", "/v1/scans", "/v1/scans/runs", "/v1/attention",
		"/v1/apps/" + updManualApp + "/image-updates", "/v1/apps/" + updAutoApp + "/image-updates",
		"/v1/apps/" + updManualApp + "/deployments", "/v1/apps/" + updAutoApp + "/deployments"} {
		answers["GET "+p] = string(g.sendWant(t, http.StatusOK, http.MethodGet, p, ""))
	}
	if g.target.ServerLog != nil {
		answers["the server log"] = g.target.ServerLog()
	}
	for what, text := range answers {
		if strings.Contains(text, pass) {
			t.Errorf("the registry password is in %s", what)
		}
	}
}
