package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/vulns"
)

// The routes of keeping images current (feature 066, D13). The service's own tests cover the check, the
// judging and the update; these cover what the handlers answer: the shapes against the contract, the
// field errors, the refusals' codes and who may call what.

// newerWhoami is the image whoami's tag moved to in these tests.
const newerWhoami = "traefik/whoami@sha256:" + "b4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44"

// updateCandidate gives the deployed whoami a candidate: the scanner is installed, the live image has a
// fixable critical finding, the newer image has none, and the candidate row is stored (as the check
// would). The registry knows the newer digest, so the update deploys.
func updateCandidate(t *testing.T, e *testEnv) {
	t.Helper()
	ctx := context.Background()
	installScannerRecord(t, e)
	now := time.Now().UTC().Truncate(time.Second)
	saveScan(t, e, now)
	clean := vulns.Result{DBBuilt: now.Add(-time.Hour), DBSchema: "6", Scanner: "0.117.0"}
	if err := e.Store.SaveScanResult(ctx, newerWhoami, clean, true, now); err != nil {
		t.Fatalf("save the candidate's scan: %v", err)
	}
	e.Registry.AddIndex("traefik/whoami", "next", strings.TrimPrefix(newerWhoami, "traefik/whoami@"))
	err := e.Store.UpsertImageCandidate(ctx, store.ImageCandidate{AppID: "whoami", Service: "web", Kind: store.ImageKindTag,
		Current: whoamiImage, Ref: "traefik/whoami:latest", Image: newerWhoami})
	if err != nil {
		t.Fatalf("store the candidate: %v", err)
	}
}

func TestGetImageUpdates(t *testing.T) {
	doc := loadContract(t)

	t.Run("without the scanner: installed false, the defaults, no services", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
		if status != http.StatusOK {
			t.Fatalf("GET = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "ImageUpdates")
		v := decodeAs[imageUpdatesJSON](t, raw)
		if v.App != "whoami" || v.Installed || len(v.Services) != 0 || v.Settings.Auto != "off" || v.Settings.Hour != nil || v.Settings.Versions == nil {
			t.Errorf("answer = %s", raw)
		}
		if status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/ghost/image-updates", "", ""); status != http.StatusNotFound {
			t.Errorf("an app that doesn't exist = %d %s, want 404", status, raw)
		}
	})

	t.Run("a candidate, judged, and the same on the app's scan", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		updateCandidate(t, e)
		status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
		if status != http.StatusOK {
			t.Fatalf("GET = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "ImageUpdates")
		v := decodeAs[imageUpdatesJSON](t, raw)
		if !v.Installed || len(v.Services) != 1 || v.Services[0].Update == nil {
			t.Fatalf("answer = %s", raw)
		}
		u := v.Services[0].Update
		if u.Kind != "tag" || u.Ref != "traefik/whoami:latest" || u.Image != newerWhoami || u.Current != whoamiImage || u.Scan != "ok" ||
			!u.Verdict.Scanned || !u.Verdict.Better || u.Verdict.Fixes.Critical != 1 || u.Verdict.KEVFixed != 1 || u.Failed {
			t.Errorf("update = %+v", u)
		}
		if v.Services[0].Rebuild != "" {
			t.Errorf("rebuild = %q, want none for an upstream image", v.Services[0].Rebuild)
		}

		// getAppScan carries the same update and the settings.
		status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/scan", "", "")
		if status != http.StatusOK {
			t.Fatalf("GET scan = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "AppScan")
		sc := decodeAs[appScanJSON](t, raw)
		if sc.Settings == nil || sc.Settings.Auto != "off" || len(sc.Services) != 1 || sc.Services[0].Update == nil || !sc.Services[0].Update.Verdict.Better {
			t.Errorf("app scan = %s", raw)
		}
	})

	t.Run("a newer version found while the line is off, on both answers", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		installScannerRecord(t, e)
		// The read only compares the hint's reference with the image the app names.
		hint := store.ImageHint{AppID: "whoami", Service: "web", Ref: "traefik/whoami:latest", Patch: "2.5.13", Minor: "2.6.1"}
		if err := e.Store.UpsertImageHint(context.Background(), hint); err != nil {
			t.Fatal(err)
		}
		status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
		if status != http.StatusOK {
			t.Fatalf("GET = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "ImageUpdates")
		v := decodeAs[imageUpdatesJSON](t, raw)
		if len(v.Services) != 1 || v.Services[0].Update != nil || v.Services[0].NewerVersion == nil ||
			v.Services[0].NewerVersion.Patch != "2.5.13" || v.Services[0].NewerVersion.Minor != "2.6.1" {
			t.Errorf("image-updates = %s, want newerVersion patch 2.5.13, minor 2.6.1 and no update", raw)
		}
		status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/scan", "", "")
		if status != http.StatusOK {
			t.Fatalf("GET scan = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "AppScan")
		sc := decodeAs[appScanJSON](t, raw)
		if len(sc.Services) != 1 || sc.Services[0].NewerVersion == nil || sc.Services[0].NewerVersion.Patch != "2.5.13" {
			t.Errorf("scan = %s, want newerVersion", raw)
		}

		// A hint found for another image or tag isn't shown, and the answer then has no newerVersion at all.
		hint.Ref = "traefik/whoami:1.0.0"
		if err := e.Store.UpsertImageHint(context.Background(), hint); err != nil {
			t.Fatal(err)
		}
		_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
		checkSchema(t, doc, raw, "ImageUpdates")
		if strings.Contains(string(raw), "newerVersion") {
			t.Errorf("image-updates = %s, want no newerVersion for a stale hint", raw)
		}
		_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/scan", "", "")
		checkSchema(t, doc, raw, "AppScan")
		if strings.Contains(string(raw), "newerVersion") {
			t.Errorf("scan = %s, want no newerVersion for a stale hint", raw)
		}
	})

	t.Run("an image CI built has a rebuild, not an update", func(t *testing.T) {
		e := newTestEnv(t, "")
		status, _, raw := callHeaders(t, http.MethodPost, e.URL+"/v1/apps/whoami/deployments", whoamiBody,
			[][2]string{{"Caravana-Origin-Repository", "acme/whoami"}})
		if status != http.StatusAccepted {
			t.Fatalf("deploy = %d %s", status, raw)
		}
		id := decodeAs[deployment](t, raw).ID
		waitUntil(t, func() bool {
			rec, err := e.Store.GetDeployment(context.Background(), id)
			return err == nil && rec.Status == "healthy"
		})
		updateCandidate(t, e) // a stale row, from before the repository was known: it isn't shown
		status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
		if status != http.StatusOK {
			t.Fatalf("GET = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "ImageUpdates")
		v := decodeAs[imageUpdatesJSON](t, raw)
		if len(v.Services) != 1 || v.Services[0].Update != nil || v.Services[0].Rebuild != "ci" || v.Services[0].RebuildFrom != "acme/whoami" {
			t.Errorf("answer = %s, want rebuild ci from acme/whoami and no update", raw)
		}
	})
}

func TestPutImageUpdateSettings(t *testing.T) {
	e := newTestEnv(t, "")
	doc := loadContract(t)
	deployHealthy(t, e)
	url := e.URL + "/v1/apps/whoami/image-updates/settings"
	put := func(body string) (int, []byte) {
		status, _, raw := call(t, http.MethodPut, url, "application/json", body)
		return status, raw
	}

	status, raw := put(`{"auto": "tag", "hour": 4}`)
	if status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "ImageUpdateSettings")
	if got := decodeAs[imageUpdateSettingsJSON](t, raw); got.Auto != "tag" || got.Hour == nil || *got.Hour != 4 || got.Versions == nil {
		t.Errorf("saved = %s", raw)
	}
	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
	if got := decodeAs[imageUpdatesJSON](t, raw); status != http.StatusOK || got.Settings.Auto != "tag" || got.Settings.Hour == nil || *got.Settings.Hour != 4 {
		t.Errorf("read back = %d %s", status, raw)
	}
	// A PUT replaces: a missing hour is any hour.
	if status, raw = put(`{"auto": "off"}`); status != http.StatusOK || decodeAs[imageUpdateSettingsJSON](t, raw).Hour != nil {
		t.Errorf("PUT without an hour = %d %s, want any hour", status, raw)
	}

	for _, c := range []struct{ name, body, field string }{
		{"an unknown mode", `{"auto": "weekly"}`, "auto"},
		{"no mode", `{"hour": 3}`, "auto"},
		{"an hour past 23", `{"auto": "tag", "hour": 24}`, "hour"},
		{"a negative hour", `{"auto": "tag", "hour": -1}`, "hour"},
		{"a service the app hasn't", `{"auto": "patch", "versions": {"ghost": "patch"}}`, "versions.ghost"},
		{"a line that isn't one", `{"auto": "patch", "versions": {"web": "major"}}`, "versions.web"},
		{"a tag that isn't a version", `{"auto": "patch", "versions": {"web": "minor"}}`, "versions.web"}, // whoami:latest
	} {
		status, raw := put(c.body)
		code, field := scanErr(t, raw)
		if status != http.StatusBadRequest || code != "invalid_field" || field != c.field {
			t.Errorf("%s: %d %s, want 400 invalid_field on %s", c.name, status, raw, c.field)
		}
	}
	// Nothing bad was saved.
	_, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/image-updates", "", "")
	if got := decodeAs[imageUpdatesJSON](t, raw); got.Settings.Auto != "off" {
		t.Errorf("settings after the refusals = %s", raw)
	}
	if status, _, raw = call(t, http.MethodPut, e.URL+"/v1/apps/ghost/image-updates/settings", "application/json", `{"auto":"off"}`); status != http.StatusNotFound {
		t.Errorf("an app that doesn't exist = %d %s, want 404", status, raw)
	}
	if status, _, raw = call(t, http.MethodPut, url, "application/json", `{"auto":"off","extra":1}`); status != http.StatusBadRequest {
		t.Errorf("an unknown field = %d %s, want 400", status, raw)
	}
}

func TestCheckImageUpdatesRoutes(t *testing.T) {
	e := newTestEnv(t, "")
	doc := loadContract(t)
	deployHealthy(t, e)

	for _, path := range []string{"/v1/apps/whoami/image-updates/check", "/v1/image-updates/check"} {
		status, _, raw := call(t, http.MethodPost, e.URL+path, "", "")
		if code, _ := scanErr(t, raw); status != http.StatusConflict || code != "scanner_not_installed" {
			t.Errorf("POST %s without the scanner = %d %s, want 409 scanner_not_installed", path, status, raw)
		}
	}

	installScannerRecord(t, e)
	for _, path := range []string{"/v1/apps/whoami/image-updates/check", "/v1/image-updates/check"} {
		status, _, raw := call(t, http.MethodPost, e.URL+path, "", "")
		if status != http.StatusAccepted {
			t.Fatalf("POST %s = %d %s, want 202", path, status, raw)
		}
		checkSchema(t, doc, raw, "ImageUpdateChecking")
		if !decodeAs[imageUpdateChecking](t, raw).Checking {
			t.Errorf("answer = %s", raw)
		}
	}
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/ghost/image-updates/check", "", ""); status != http.StatusNotFound {
		t.Errorf("an app that doesn't exist = %d %s, want 404", status, raw)
	}
}

func TestUpdateImages(t *testing.T) {
	doc := loadContract(t)
	post := func(e *testEnv, body string, headers ...[2]string) (int, http.Header, []byte) {
		return callHeaders(t, http.MethodPost, e.URL+"/v1/apps/whoami/image-updates", body, headers)
	}

	t.Run("nothing to update is 409 no_image_update, naming a service that was asked for", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		installScannerRecord(t, e)
		status, _, raw := post(e, "")
		if code, field := scanErr(t, raw); status != http.StatusConflict || code != "no_image_update" || field != "" {
			t.Errorf("no body = %d %s, want 409 no_image_update", status, raw)
		}
		status, _, raw = post(e, `{"services": ["web"]}`)
		if code, field := scanErr(t, raw); status != http.StatusConflict || code != "no_image_update" || field != "services[0]" {
			t.Errorf("services web = %d %s, want 409 no_image_update on services[0]", status, raw)
		}
	})

	t.Run("a stale revision is 412 and deploys nothing", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		updateCandidate(t, e)
		status, _, raw := post(e, "", [2]string{"If-Match", `"0000000000000000"`})
		if status != http.StatusPreconditionFailed {
			t.Fatalf("stale If-Match = %d %s, want 412", status, raw)
		}
		if code, _ := scanErr(t, raw); code != "app_changed" {
			t.Errorf("code = %s", raw)
		}
		status, _, raw = post(e, "", [2]string{"If-Match", "*"})
		if code, field := scanErr(t, raw); status != http.StatusBadRequest || code != "invalid_field" || field != "If-Match" {
			t.Errorf("a bad If-Match = %d %s, want 400 invalid_field on If-Match", status, raw)
		}
		recs, err := e.Store.ListDeployments(context.Background(), "whoami", 10)
		if err != nil || len(recs) != 1 {
			t.Errorf("deployments = %d, %v; want just the first", len(recs), err)
		}
	})

	t.Run("it deploys the scanned image and says what moved", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		updateCandidate(t, e)
		rev := appRevision(t, e, "whoami")
		status, header, raw := post(e, `{"services": ["web"]}`, [2]string{"If-Match", `"` + rev + `"`})
		if status != http.StatusAccepted {
			t.Fatalf("POST = %d %s, want 202", status, raw)
		}
		checkSchema(t, doc, raw, "Deployment")
		d := decodeAs[deploymentJSON](t, raw)
		if header.Get("Location") != "/v1/apps/whoami/deployments/"+d.ID || d.Trigger != "manual" || d.ImageUpdate == nil || len(d.ImageUpdate.Services) != 1 {
			t.Fatalf("answer = %s (Location %q)", raw, header.Get("Location"))
		}
		up := d.ImageUpdate.Services[0]
		if up.Service != "web" || up.From != whoamiImage || up.To != newerWhoami || up.Ref != "traefik/whoami:latest" || up.Kind != "tag" || up.FixesCritical != 1 {
			t.Errorf("imageUpdate = %+v", up)
		}
		waitUntil(t, func() bool {
			rec, err := e.Store.GetDeployment(context.Background(), d.ID)
			return err == nil && rec.Status == "healthy" && rec.Deployment.Digests["web"] == newerWhoami
		})
		// The read says the same of the finished deployment.
		status, _, raw = call(t, http.MethodGet, e.URL+"/v1/apps/whoami/deployments/"+d.ID, "", "")
		checkSchema(t, doc, raw, "Deployment")
		if got := decodeAs[deploymentJSON](t, raw); status != http.StatusOK || got.ImageUpdate == nil {
			t.Errorf("GET deployment = %d %s, want the imageUpdate", status, raw)
		}
	})

	t.Run("a stopped app is 409 app_stopped", func(t *testing.T) {
		e := newTestEnv(t, "")
		deployHealthy(t, e)
		updateCandidate(t, e)
		if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/stop", "", ""); status != http.StatusOK {
			t.Fatalf("stop = %d %s", status, raw)
		}
		status, _, raw := post(e, "")
		if code, _ := scanErr(t, raw); status != http.StatusConflict || code != "app_stopped" {
			t.Errorf("update of a stopped app = %d %s, want 409 app_stopped", status, raw)
		}
	})
}

// A member needs the level of each route: view reads, deploy checks and updates, maintain saves the
// settings; someone with no role in the app's project may do none of it.
func TestImageUpdateRoutesAreJudgedByRole(t *testing.T) {
	e := newTestEnv(t, "")
	deployHealthy(t, e)
	updateCandidate(t, e)
	_, viewer := memberOf(t, e, "vic@example.com", []store.ProjectRoleRecord{{Project: "default", Role: "view"}})
	_, deployer := memberOf(t, e, "dev@example.com", []store.ProjectRoleRecord{{Project: "default", Role: "deploy"}})
	if _, err := e.Service.CreateProject(context.Background(), "shop", ""); err != nil {
		t.Fatal(err)
	}
	_, outsider := memberOf(t, e, "out@example.com", []store.ProjectRoleRecord{{Project: "shop", Role: "maintain"}})
	as := func(tok, method, path, body string) (int, string) {
		status, _, raw := callWith(t, "Bearer "+tok, method, e.RawURL+path, "application/json", body)
		return status, string(raw)
	}
	const base = "/v1/apps/whoami/image-updates"

	if status, raw := as(viewer, http.MethodGet, base, ""); status != http.StatusOK {
		t.Errorf("a viewer reading = %d %s, want 200", status, raw)
	}
	for _, c := range []struct{ name, method, path, body string }{
		{"updating", http.MethodPost, base, ""},
		{"checking", http.MethodPost, base + "/check", ""},
		{"saving the settings", http.MethodPut, base + "/settings", `{"auto":"tag"}`},
		{"checking every app", http.MethodPost, "/v1/image-updates/check", ""},
	} {
		if status, raw := as(viewer, c.method, c.path, c.body); status != http.StatusForbidden || !strings.Contains(raw, `"not_allowed"`) {
			t.Errorf("a viewer %s = %d %s, want 403 not_allowed", c.name, status, raw)
		}
	}
	if status, raw := as(deployer, http.MethodPost, base, ""); status != http.StatusAccepted {
		t.Errorf("a deployer updating = %d %s, want 202", status, raw)
	}
	// After the update: a check looks at the registry again and drops a candidate the tag no longer shows.
	if status, raw := as(deployer, http.MethodPost, base+"/check", ""); status != http.StatusAccepted {
		t.Errorf("a deployer checking = %d %s, want 202", status, raw)
	}
	if status, raw := as(deployer, http.MethodPut, base+"/settings", `{"auto":"tag"}`); status != http.StatusForbidden || !strings.Contains(raw, `"not_allowed"`) {
		t.Errorf("a deployer saving the settings = %d %s, want 403 not_allowed", status, raw)
	}
	if status, raw := as(deployer, http.MethodPost, "/v1/image-updates/check", ""); status != http.StatusForbidden {
		t.Errorf("a deployer checking every app = %d %s, want 403", status, raw)
	}
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, base}, {http.MethodPost, base}, {http.MethodPost, base + "/check"}, {http.MethodPut, base + "/settings"},
	} {
		// As every route of one app: a role of none there is not_allowed (only lists leave the app out).
		if status, raw := as(outsider, c.method, c.path, `{"auto":"off"}`); status != http.StatusForbidden || !strings.Contains(raw, `"not_allowed"`) {
			t.Errorf("%s %s by an outsider = %d %s, want 403 not_allowed", c.method, c.path, status, raw)
		}
	}
}

// A deploy token updates its own app's images, like it deploys them, and nothing else of this feature.
func TestUpdateImagesWithADeployToken(t *testing.T) {
	e := newTestEnv(t, "")
	deployHealthy(t, e)
	updateCandidate(t, e)
	tok := scopedToken(t, e, "default", "whoami")
	as := func(method, path, body string) (int, string) {
		status, _, raw := callWith(t, tok, method, e.RawURL+path, "application/json", body)
		return status, string(raw)
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/v1/apps/whoami/image-updates", ""},
		{http.MethodPut, "/v1/apps/whoami/image-updates/settings", `{"auto":"tag"}`},
		{http.MethodPost, "/v1/apps/whoami/image-updates/check", ""},
		{http.MethodPost, "/v1/image-updates/check", ""},
		{http.MethodPost, "/v1/apps/other/image-updates", ""},
	} {
		if status, raw := as(c.method, c.path, c.body); status != http.StatusForbidden || !strings.Contains(raw, `"token_scope"`) {
			t.Errorf("%s %s with a deploy token = %d %s, want 403 token_scope", c.method, c.path, status, raw)
		}
	}
	status, raw := as(http.MethodPost, "/v1/apps/whoami/image-updates", "")
	if status != http.StatusAccepted {
		t.Fatalf("the token's own app = %d %s, want 202", status, raw)
	}
	d := decodeAs[deploymentJSON](t, []byte(raw))
	if d.TokenName == "" || d.ImageUpdate == nil {
		t.Errorf("answer = %s, want the token's name and the image update", raw)
	}
}

// The needs-you item of a vulnerable image says which update fixes it.
func TestAttentionNamesTheUpdate(t *testing.T) {
	e := newTestEnv(t, "")
	doc := loadContract(t)
	deployHealthy(t, e)
	updateCandidate(t, e)
	status, _, raw := call(t, http.MethodGet, e.URL+"/v1/attention", "", "")
	if status != http.StatusOK {
		t.Fatalf("GET attention = %d %s", status, raw)
	}
	got := decodeAs[struct {
		Items []attentionItemJSON `json:"items"`
	}](t, raw)
	var found bool
	for _, it := range got.Items {
		if it.Kind != "image_vulnerable" {
			continue
		}
		found = true
		if it.Update == nil || it.Update.Ref != "traefik/whoami:latest" || it.Update.Kind != "tag" || it.Update.FixesCritical != 1 || it.Update.FixesHigh != 0 {
			t.Errorf("item = %+v, want the update that fixes it", it)
		}
	}
	if !found {
		t.Fatalf("attention = %s, want an image_vulnerable item", raw)
	}
	var items struct {
		Items []json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items.Items {
		if strings.Contains(string(item), `"image_vulnerable"`) {
			checkSchema(t, doc, item, "AttentionItem")
		}
	}
}

// The write routes leave their own audit entry, not the fallback.
func TestImageUpdateWritesAreAudited(t *testing.T) {
	e := newTestEnv(t, "")
	deployHealthy(t, e)
	updateCandidate(t, e)
	if status, _, raw := call(t, http.MethodPut, e.URL+"/v1/apps/whoami/image-updates/settings", "application/json", `{"auto":"patch","hour":3}`); status != http.StatusOK {
		t.Fatalf("PUT = %d %s", status, raw)
	}
	status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/image-updates", "", "")
	if status != http.StatusAccepted {
		t.Fatalf("update = %d %s", status, raw)
	}
	// After the update: a check looks at the registry again and would drop the candidate.
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/whoami/image-updates/check", "", ""); status != http.StatusAccepted {
		t.Fatalf("check = %d %s", status, raw)
	}
	status, _, raw = getAudit(t, e, "?resource=whoami")
	if status != http.StatusOK {
		t.Fatalf("GET audit = %d %s", status, raw)
	}
	seen := map[string]bool{}
	for _, ev := range decodeAudit(t, raw).Events {
		op, _ := ev["operation"].(string)
		if strings.Contains(op, "/image-updates") {
			seen[op+" "+ev["action"].(string)] = true
			if ev["fallback"] != false {
				t.Errorf("%s left a fallback entry: %v", op, ev)
			}
		}
	}
	for _, want := range []string{
		"PUT /v1/apps/{id}/image-updates/settings updated",
		"POST /v1/apps/{id}/image-updates/check requested",
	} {
		if !seen[want] {
			t.Errorf("no audit entry %q; have %v", want, seen)
		}
	}
	var update bool
	for op := range seen {
		update = update || strings.HasPrefix(op, "POST /v1/apps/{id}/image-updates ")
	}
	if !update {
		t.Errorf("no audit entry for the update itself; have %v", seen)
	}
}
