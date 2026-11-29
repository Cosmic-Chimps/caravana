package main

// The console-static-site step of the lab test (feature 064, plan D12): New app › Static site and a site app's
// Deployments tab through the console's own forms, against the gate's bucket (the lab routes the in-process Caravana
// to it, gate_static_site_test.go). It is in its own file only because console_lab_test.go is long; runConsole lists
// it after console-build.

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"
)

// postSite posts a site form as a browser does: the text fields first, then the file.
func (c *console) postSite(t *testing.T, path string, fields [][2]string, file []byte) (*http.Response, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			t.Fatal(err)
		}
	}
	if file != nil {
		part, err := mw.CreateFormFile("site", "site.html")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(file); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	resp, err := c.web.Post(c.g.target.API+path, mw.FormDataContentType(), &buf)
	return c.read(t, resp, err)
}

// consoleStaticSite:
//
//  1. New app › Static site draws the form (a file input, the domain, Single-page, Upload and deploy) when the
//     installation has a backup destination;
//  2. the form posted with an HTML file and a domain answers 303 to the app's Deployments tab, the app is healthy and
//     Traefik serves the file;
//  3. the Deployments tab says "Live: site …", has the file form and no image fields, and its history entry names the
//     site and not the image;
//  4. a refused upload (a zip entry that climbs out) draws the tab again with the entry at the Site field;
//  5. Upload a new version with the page's revision answers 303 to the new deployment, which serves the new page; the
//     old revision is then refused as stale;
//  6. Configure › Source shows the site read-only and Services says Caddy serves it;
//  7. the app is deleted.
func (c *console) consoleStaticSite(t *testing.T) {
	const appID = "con064"
	g := c.g
	host := g.extraHost(appID)
	one, two := "console-site-one-"+g.run, "console-site-two-"+g.run
	page := func(sentinel string) []byte {
		return []byte("<!doctype html><html><body><h1>" + sentinel + "</h1></body></html>")
	}

	remove := func() {
		if resp, err := g.apiRequest(http.MethodDelete, "/v1/apps/"+appID, "", ""); err == nil {
			resp.Body.Close()
		}
	}
	remove() // a leftover of an aborted run, if any
	waitFor(t, appID+"'s Nomad job to be gone", time.Minute, func() bool {
		_, _, err := g.target.Nomad.Jobs().Info(appID, nil)
		return err != nil && strings.Contains(err.Error(), "404")
	})
	t.Cleanup(remove)

	g.startBucket(t)
	g.routeBucketToTheMac(t)

	// 1. The form.
	resp, body := c.get(t, "/apps/new?from=site")
	text := pageText(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /apps/new?from=site = %d, want 200", resp.StatusCode)
	}
	for _, want := range []string{"Static site", "Single-page app", "Upload and deploy"} {
		if !strings.Contains(text, want) {
			t.Errorf("New app › Static site doesn't say %q:\n%s", want, text)
		}
	}
	for _, want := range []string{`type="file"`, `name="site"`, `name="domain"`, `enctype="multipart/form-data"`} {
		if !strings.Contains(body, want) {
			t.Errorf("New app › Static site has no %s", want)
		}
	}

	// 2. Upload.
	resp, body = c.postSite(t, "/apps/new/site", [][2]string{{"name", appID}, {"domain", host}}, page(one))
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/apps/"+appID+"/deployments" {
		t.Fatalf("POST /apps/new/site = %d → %q, want 303 to /apps/%s/deployments: %s", resp.StatusCode, resp.Header.Get("Location"), appID, pageText(body))
	}
	var first struct {
		gateDeployment
		Site *struct {
			Archive string `json:"archive"`
			Files   int    `json:"files"`
		} `json:"site"`
	}
	latest := func() {
		t.Helper()
		var list struct {
			Deployments []struct {
				gateDeployment
				Site *struct {
					Archive string `json:"archive"`
					Files   int    `json:"files"`
				} `json:"site"`
			} `json:"deployments"`
		}
		g.getJSON(t, "/v1/apps/"+appID+"/deployments?limit=1", &list)
		if len(list.Deployments) == 0 {
			t.Fatalf("%s has no deployment after the upload", appID)
		}
		first.gateDeployment, first.Site = list.Deployments[0].gateDeployment, list.Deployments[0].Site
	}
	latest()
	if first.Site == nil || first.Site.Files != 1 {
		t.Fatalf("the first deployment's site = %+v, want a one-file site", first.Site)
	}
	if final := g.waitFinalOf(t, appID, first.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the uploaded site's deployment ended %s: %s", final.Status, final.Error)
	}
	g.waitSite(t, host, "/", "", "", http.StatusOK, one, 90*time.Second)

	// 3. The Deployments tab.
	resp, body = c.get(t, "/apps/"+appID+"/deployments")
	text = pageText(body)
	short := first.Site.Archive[:8]
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET the Deployments tab = %d", resp.StatusCode)
	}
	for _, want := range []string{"Live: site " + short, "Upload and deploy", "Single-page app", "· 1 file", "Export jobspec site " + short} {
		if !strings.Contains(text, want) {
			t.Errorf("the site app's Deployments tab doesn't say %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{`name="image"`, "caddy@sha256"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("the site app's Deployments tab shows %q, which is plumbing", unwanted)
		}
	}
	revision := regexp.MustCompile(`name="revision" value="([^"]+)"`).FindStringSubmatch(body)
	if revision == nil {
		t.Fatalf("the upload form has no revision field:\n%s", text)
	}

	// 4. A refused upload.
	resp, body = c.postSite(t, "/apps/"+appID+"/site", [][2]string{{"revision", revision[1]}},
		siteZip(t, [][2]string{{"index.html", "<html></html>"}, {"../evil.txt", "x"}}))
	text = pageText(body)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text, "../evil.txt") {
		t.Errorf("an upload with a zip entry that climbs out = %d, want 422 naming ../evil.txt at the Site field:\n%s", resp.StatusCode, text)
	}

	// 5. A new version; then the old revision is stale.
	resp, body = c.postSite(t, "/apps/"+appID+"/site", [][2]string{{"revision", revision[1]}, {"singlePage", "on"}}, page(two))
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/apps/"+appID+"/deployments#deployment-") {
		t.Fatalf("POST /apps/%s/site = %d → %q, want 303 to the new deployment: %s", appID, resp.StatusCode, resp.Header.Get("Location"), pageText(body))
	}
	latest()
	if final := g.waitFinalOf(t, appID, first.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the new version's deployment ended %s: %s", final.Status, final.Error)
	}
	g.waitSite(t, host, "/", "", "", http.StatusOK, two, 90*time.Second)
	g.waitSite(t, host, "/any/path", "", "", http.StatusOK, two, time.Minute) // Single-page app was ticked
	resp, body = c.postSite(t, "/apps/"+appID+"/site", [][2]string{{"revision", revision[1]}}, page(one))
	if resp.StatusCode != http.StatusConflict || !strings.Contains(pageText(body), "changed since") {
		t.Errorf("an upload on the old revision = %d, want 409 saying the app changed since the page was drawn:\n%s", resp.StatusCode, pageText(body))
	}
	_, body = c.get(t, "/apps/"+appID+"/deployments")
	if text = pageText(body); !strings.Contains(text, "site "+first.Site.Archive[:8]) {
		t.Errorf("the history doesn't name the new site %s:\n%s", first.Site.Archive[:8], text)
	}

	// 6. Configure.
	resp, body = c.get(t, "/apps/"+appID+"/configure/source")
	text = pageText(body)
	if resp.StatusCode != http.StatusOK || !strings.Contains(text, first.Site.Archive[:8]) || !strings.Contains(text, "Kept in") ||
		!strings.Contains(text, "Unknown paths") || !strings.Contains(text, "Upload a new version") {
		t.Errorf("Configure › Source of the site app = %d, want the site, where it is kept, what unknown paths do and the upload link:\n%s", resp.StatusCode, text)
	}
	if strings.Contains(body, `name="image"`) {
		t.Errorf("Configure › Source of a site app has an image input")
	}
	resp, body = c.get(t, "/apps/"+appID+"/configure/services")
	if text = pageText(body); resp.StatusCode != http.StatusOK || !strings.Contains(text, "Served by Caddy") {
		t.Errorf("Configure › Services of the site app = %d, want \"Served by Caddy\":\n%s", resp.StatusCode, text)
	}

	// 7. Delete.
	delReq, _ := http.NewRequest(http.MethodDelete, g.target.API+"/v1/apps/"+appID, nil)
	delReq.Header.Set("Authorization", "Bearer "+g.target.APIToken)
	del, err := g.client().Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, del.Body)
	del.Body.Close()
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete %s = %d, want 204", appID, del.StatusCode)
	}
	waitFor(t, appID+"'s Nomad job to be gone", time.Minute, func() bool {
		_, _, err := g.target.Nomad.Jobs().Info(appID, nil)
		return err != nil
	})
}
