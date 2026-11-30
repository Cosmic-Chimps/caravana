package ui

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/s3/s3test"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Feature 064, phase C: the console's side of static sites (specs/064-static-sites/contracts/console.md §6).
// The service's own tests cover the upload, the archive and the bucket; these cover what the pages say in
// each state, who may post, and that no key reaches a page.

// staticDigest is the digest of the built-in static site image, which no page of a site draws.
var staticDigest = nomadjob.ImageDigest(nomadjob.DefaultStaticImage)

const siteSecretKey = "s3cret-sentinel-064-ui-destination"

// siteEnv is a console with a fake bucket as its default backup destination "main", project shop with
// staging, and a registry that knows the static site image.
type siteEnv struct {
	*consoleEnv
	main *s3test.Server
}

func newSiteEnv(t *testing.T) *siteEnv {
	t.Helper()
	e := &siteEnv{consoleEnv: newConsoleEnvWith(t, func(s *service.Service, n *deploytest.Nomad) {
		s.SetSelfBackupPassGap(24 * 3600e9) // no backup of Caravana's own while the test runs
	})}
	e.Reg.AddPinned(nomadjob.DefaultStaticImage) // the built-in static site image
	e.main = s3test.New()
	e.main.SecretAccessKey = siteSecretKey
	t.Cleanup(e.main.Close)
	ctx := context.Background()
	if _, err := e.Svc.CreateProject(ctx, "shop", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CreateEnvironment(ctx, "shop", "staging"); err != nil {
		t.Fatal(err)
	}
	return e
}

// addDestination saves a fake bucket as a backup destination.
func (e *siteEnv) addDestination(t *testing.T, name string, b *s3test.Server) {
	t.Helper()
	secret := b.SecretAccessKey
	if _, err := e.Svc.SaveBackupDestination(context.Background(), name, service.DestinationInput{Endpoint: b.URL, Region: b.Region,
		Bucket: b.Bucket, Prefix: "caravana", AccessKeyID: b.AccessKeyID, SecretAccessKey: &secret}); err != nil {
		t.Fatalf("save destination %s: %v", name, err)
	}
}

// page is a one-file site that is different for each n.
func sitePage(n string) []byte {
	return []byte("<!doctype html><title>" + n + "</title><h1>hello " + n + "</h1>")
}

// siteZip is a zip of the files, in the order given.
func siteZip(t *testing.T, files ...[2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		fw, err := w.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// field is one text field of a multipart form, in the order a browser sends it.
type field struct{ name, value string }

// multipartBody is a browser's multipart form: the fields in order, then the file (when there is one).
func multipartBody(t *testing.T, fields []field, file []byte) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		if err := w.WriteField(f.name, f.value); err != nil {
			t.Fatal(err)
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="site"; filename="site.bin"`)
	h.Set("Content-Type", "application/octet-stream")
	fw, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(file); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

// postSite posts a multipart site form as the cookie's person.
func (e *siteEnv) postSite(t *testing.T, c *http.Cookie, path string, fields []field, file []byte) (*http.Response, string) {
	t.Helper()
	body, ct := multipartBody(t, fields, file)
	return e.postRaw(t, c, path, body, ct)
}

func (e *siteEnv) postRaw(t *testing.T, c *http.Cookie, path string, body []byte, contentType string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(c)
	resp, err := noRedirects.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(raw)
}

// newSite posts the New app form for a site as the owner and returns the answer.
func (e *siteEnv) newSite(t *testing.T, name, domain string, file []byte, more ...field) (*http.Response, string) {
	t.Helper()
	fields := append([]field{{"name", name}}, more...)
	fields = append(fields, field{"domain", domain})
	return e.postSite(t, e.Cookie, "/apps/new/site", fields, file)
}

// waitSite waits until the app's newest deployment ends and says it was healthy.
func (e *siteEnv) waitSite(t *testing.T, id string) store.DeploymentRecord {
	t.Helper()
	recs := e.deployments(t, id)
	if len(recs) == 0 {
		t.Fatalf("app %s has no deployment", id)
	}
	e.waitDeploy(t, recs[0].Deployment.ID)
	rec, err := e.Store.GetDeployment(context.Background(), recs[0].Deployment.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status != store.StatusHealthy {
		t.Fatalf("deployment of %s = %s (%s), want healthy", id, rec.Status, rec.Error)
	}
	return rec
}

// runSite makes the app's copies healthy at the version of its newest deployment, as Nomad would report them.
func (e *siteEnv) runSite(t *testing.T, id string) {
	t.Helper()
	rec := e.waitSite(t, id)
	healthy := true
	if rec.JobVersion == nil {
		t.Fatalf("deployment %s of %s has no job version", rec.Deployment.ID, id)
	}
	e.Nomad.SetCopies(id, api.AllocationListStub{TaskGroup: "web", JobVersion: *rec.JobVersion, ClientStatus: "running", NodeName: "node-1",
		DeploymentStatus: &api.AllocDeploymentStatus{Healthy: &healthy}})
}

// storedSite is the site of a stored site app.
func (e *siteEnv) storedSite(t *testing.T, id string) *app.Site {
	t.Helper()
	st, ok := siteOf(e.storedApp(t, id))
	if !ok {
		t.Fatalf("app %s has no site", id)
	}
	return st
}

var tabPattern = regexp.MustCompile(`<a href="([^"]*)" class="cv-tab"( aria-current="page")?>([^<]*)</a>`)

func TestNewAppStaticSiteTab(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)

	t.Run("it is the fifth of six tabs, current on its own address", func(t *testing.T) {
		resp, body := e.get(t, "/apps/new?from=site")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /apps/new?from=site = %d:\n%s", resp.StatusCode, body)
		}
		var labels []string
		current := ""
		for _, m := range tabPattern.FindAllStringSubmatch(body, -1) {
			labels = append(labels, m[3])
			if m[2] != "" {
				current += m[3]
			}
		}
		want := []string{"Image", "Compose file", "GitHub repository", "Build from Git", "Static site", "Template"}
		if strings.Join(labels, "|") != strings.Join(want, "|") {
			t.Errorf("tabs = %v, want %v", labels, want)
		}
		if current != "Static site" {
			t.Errorf("current tab = %q, want Static site", current)
		}
		// Six tabs are wider than the form's column: the row wraps, so the current one stays in sight.
		if !strings.Contains(body, `<nav aria-label="What to deploy" class="cv-tabs cv-tabs-wrap">`) {
			t.Errorf("New app's tab row doesn't wrap")
		}
		if !strings.Contains(body, `href="/apps/new?from=site" class="cv-tab" aria-current="page">Static site</a>`) {
			t.Errorf("the Static site tab isn't at /apps/new?from=site:\n%s", body)
		}
		// The other tabs aren't current there, and none has the Image tab's form.
		_, image := e.get(t, "/apps/new")
		if !strings.Contains(image, `href="/apps/new?from=site" class="cv-tab">Static site</a>`) {
			t.Errorf("the Image tab doesn't link the Static site tab:\n%s", image)
		}
	})

	t.Run("the form has the contract's fields, words and one button", func(t *testing.T) {
		_, body := e.get(t, "/apps/new?from=site")
		for _, want := range []string{
			`action="/apps/new/site"`, `enctype="multipart/form-data"`,
			`type="file" name="site"`, `class="cv-file"`, `accept=".html,.htm,.zip,.tar.gz,.tgz"`,
			`name="domain"`, `name="singlePage"`, `>Upload and deploy</button>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the tab lacks %q", want)
			}
		}
		page := text(body)
		for _, want := range []string{
			"One HTML file, or a .zip or .tar.gz of the folder your build makes (dist, public, build). Up to 50 MB. The index.html at its top is the home page.",
			"HTTPS is set up for it.",
			"Every path the site doesn't have serves /index.html, for apps that route in the browser. Off, an unknown path answers 404, with your 404.html if the site has one.",
			"A large upload takes a while: keep this page open until the app's page loads.",
		} {
			if !strings.Contains(page, want) {
				t.Errorf("the tab lacks %q:\n%s", want, page)
			}
		}
		for _, not := range []string{"Create without deploying", "Create and deploy", "hx-post", `name="healthPath"`, `name="image"`} {
			if strings.Contains(body, not) {
				t.Errorf("the tab has %q", not)
			}
		}
		// The checkbox starts off.
		if m := regexp.MustCompile(`<input type="checkbox" id="singlePage"[^>]*>`).FindString(body); m == "" || strings.Contains(m, "checked") {
			t.Errorf("the single-page checkbox = %q, want one that is off", m)
		}
	})

	t.Run("with one destination there is no Kept in field", func(t *testing.T) {
		_, body := e.get(t, "/apps/new?from=site")
		if strings.Contains(body, `name="destination"`) || strings.Contains(text(body), "Kept in") {
			t.Errorf("the tab draws Kept in with one destination:\n%s", body)
		}
	})
}

func TestNewAppStaticSiteKeptIn(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)
	offsite := s3test.New()
	t.Cleanup(offsite.Close)
	e.addDestination(t, "offsite", offsite)
	if _, err := e.Svc.UpdateProject(context.Background(), "shop", service.ProjectChanges{BackupDestination: new("offsite")}); err != nil {
		t.Fatal(err)
	}

	selected := func(body string) (options []string, chosen string) {
		for _, m := range regexp.MustCompile(`<option value="([^"]*)"( selected)?>([^<]*)</option>`).FindAllStringSubmatch(body, -1) {
			if m[1] == "main" || m[1] == "offsite" {
				options = append(options, m[3])
				if m[2] != "" {
					chosen = m[1]
				}
			}
		}
		return options, chosen
	}

	t.Run("two destinations draw it, on the default", func(t *testing.T) {
		_, body := e.get(t, "/apps/new?from=site")
		options, chosen := selected(body)
		if strings.Join(options, "|") != "main (default)|offsite" || chosen != "main" {
			t.Errorf("Kept in = %v on %q, want main (default) and offsite, main chosen:\n%s", options, chosen, body)
		}
		if !strings.Contains(text(body), "Kept in") || !strings.Contains(text(body), "The site is stored in this destination's bucket and read from there on every start.") {
			t.Errorf("the field has no label or hint:\n%s", text(body))
		}
	})

	t.Run("the project's own destination is preselected for its place", func(t *testing.T) {
		_, body := e.get(t, "/apps/new?from=site&project=shop&environment=staging")
		if _, chosen := selected(body); chosen != "offsite" {
			t.Errorf("Kept in = %q for shop › staging, want offsite (the project's):\n%s", chosen, body)
		}
	})

	t.Run("a post that leaves it on the preselected one lets the place's rule decide", func(t *testing.T) {
		resp, body := e.newSite(t, "web", "web.example.com", sitePage("a"),
			field{"place", "shop/staging"}, field{"destination", "main"}, field{"destinationDefault", "main"})
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST /apps/new/site = %d:\n%s", resp.StatusCode, body)
		}
		id := "shop--staging--web"
		e.waitSite(t, id)
		if got := e.storedSite(t, id).Destination; got != "offsite" {
			t.Errorf("the site is kept in %q, want offsite (the project's, since the form left Kept in on what the page preselected)", got)
		}
	})

	t.Run("a chosen destination is the one used", func(t *testing.T) {
		resp, body := e.newSite(t, "docs", "docs.example.com", sitePage("b"),
			field{"destination", "offsite"}, field{"destinationDefault", "main"})
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("POST /apps/new/site = %d:\n%s", resp.StatusCode, body)
		}
		e.waitSite(t, "docs")
		if got := e.storedSite(t, "docs").Destination; got != "offsite" {
			t.Errorf("the site is kept in %q, want offsite", got)
		}
	})

	t.Run("a destination that doesn't exist is refused at the field", func(t *testing.T) {
		resp, body := e.newSite(t, "nope", "nope.example.com", sitePage("c"), field{"destination", "ghost"}, field{"destinationDefault", "main"})
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="destination-error"`) {
			t.Errorf("POST = %d, want 422 with the error at Kept in:\n%s", resp.StatusCode, body)
		}
	})
}

func TestNewAppStaticSiteWithNoDestination(t *testing.T) {
	e := newSiteEnv(t)
	// A person who makes apps in shop but isn't an admin.
	maker := e.person(t, "maker@example.com", service.PersonInput{Email: "maker@example.com", OrgRole: service.OrgMember,
		Projects: []service.ProjectRole{{Project: "shop", Role: service.RoleMaintain}}})

	check := func(t *testing.T, c *http.Cookie, adminSentence bool) {
		t.Helper()
		resp, body := e.do(t, request{path: "/apps/new?from=site&project=shop&environment=staging", cookies: []*http.Cookie{c}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET = %d:\n%s", resp.StatusCode, body)
		}
		page := text(body)
		if !strings.Contains(page, "A static site is kept in a backup destination's bucket, and there is none yet.") {
			t.Errorf("the tab doesn't say there is no destination:\n%s", page)
		}
		if strings.Contains(body, `action="/apps/new/site"`) || strings.Contains(body, `type="file"`) || strings.Contains(body, "Upload and deploy") {
			t.Errorf("the tab draws a form with no destination:\n%s", body)
		}
		// The tab stays in the row.
		if !strings.Contains(body, `class="cv-tab" aria-current="page">Static site</a>`) {
			t.Errorf("the Static site tab isn't current:\n%s", body)
		}
		link := `<a href="/settings/backup-storage">Settings › Backup storage</a>`
		if adminSentence {
			if !strings.Contains(body, link) || !strings.Contains(page, "Add one in Settings › Backup storage, then come back to this tab.") {
				t.Errorf("an admin isn't told where to add one:\n%s", page)
			}
			return
		}
		if strings.Contains(body, link) || strings.Contains(body, `href="/settings/backup-storage"`) || !strings.Contains(page, "Ask an admin to add a backup destination.") {
			t.Errorf("a member is shown the admin's way, or not told to ask:\n%s", page)
		}
	}
	t.Run("an admin gets the link", func(t *testing.T) { check(t, e.Cookie, true) })
	t.Run("anyone else is told to ask", func(t *testing.T) { check(t, maker, false) })

	t.Run("a post with no destination draws the panel", func(t *testing.T) {
		resp, body := e.newSite(t, "web", "web.example.com", sitePage("a"))
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("POST /apps/new/site = %d, want 409:\n%s", resp.StatusCode, body)
		}
		if !strings.Contains(text(body), "A static site is kept in a backup destination's bucket, and there is none yet.") || strings.Contains(body, `type="file"`) {
			t.Errorf("the answer isn't the no-destination panel:\n%s", text(body))
		}
		if _, err := e.Store.GetApp(context.Background(), "web"); err == nil {
			t.Error("an app was made with nowhere to keep its site")
		}
	})
}

// person makes a person with the input and returns their session.
func (e *siteEnv) person(t *testing.T, email string, in service.PersonInput) *http.Cookie {
	t.Helper()
	ctx := context.Background()
	inv, err := e.Svc.InvitePerson(ctx, in)
	if err != nil {
		t.Fatalf("invite %s: %v", email, err)
	}
	accepted, err := e.Svc.AcceptInvite(ctx, inv.Token, "a long enough password 1", "203.0.113.5")
	if err != nil {
		t.Fatalf("accept %s: %v", email, err)
	}
	sess, err := e.Auth.StartSessionFor(ctx, accepted.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "caravana_session", Value: sess.Value}
}

func TestCreateStaticSite(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)

	t.Run("an upload makes the app, kept in the bucket, and lands on its Deployments tab", func(t *testing.T) {
		resp, body := e.newSite(t, "home", "home.example.com", siteZip(t, [2]string{"index.html", "<h1>hi</h1>"}, [2]string{"css/site.css", "body{}"}),
			field{"singlePage", "on"})
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/apps/home/deployments" {
			t.Fatalf("POST /apps/new/site = %d to %q, want 303 to /apps/home/deployments:\n%s", resp.StatusCode, resp.Header.Get("Location"), body)
		}
		e.waitSite(t, "home")
		got := e.storedApp(t, "home")
		st := e.storedSite(t, "home")
		if got.Source.Kind != app.SourceSite || st.Files != 2 || !st.SinglePage || st.Destination != "main" ||
			len(got.Services[0].Domains) != 1 || got.Services[0].Domains[0].Host != "home.example.com" {
			t.Errorf("stored app = %+v, site %+v, want a two-file single-page site at home.example.com kept in main", got, st)
		}
		if keys := e.main.Keys(); len(keys) != 1 || !strings.Contains(keys[0], "/_sites/home/"+st.Archive+".tar.gz") {
			t.Errorf("bucket keys = %v, want the archive of the site", keys)
		}
		if recs := e.deployments(t, "home"); len(recs) != 1 || recs[0].Deployment.Trigger != app.TriggerConsole {
			t.Errorf("deployments = %+v, want one started from the console", recs)
		}
	})

	t.Run("the domain is required here", func(t *testing.T) {
		resp, body := e.newSite(t, "nodomain", "", sitePage("x"))
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="domain-error"`) || !strings.Contains(text(body), "Enter the domain the site is served at.") {
			t.Errorf("POST = %d, want 422 with the error at Domain:\n%s", resp.StatusCode, text(body))
		}
	})

	t.Run("no file is refused at the Site field", func(t *testing.T) {
		resp, body := e.newSite(t, "nofile", "nofile.example.com", nil)
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="site-error"`) {
			t.Errorf("POST = %d, want 422 with the error at Site:\n%s", resp.StatusCode, text(body))
		}
	})

	t.Run("a refusal of a site is drawn at the Site field with the entry in mono", func(t *testing.T) {
		resp, body := e.newSite(t, "evil", "evil.example.com", siteZip(t, [2]string{"index.html", "x"}, [2]string{"assets/../../etc", "x"}))
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("POST = %d, want 422:\n%s", resp.StatusCode, text(body))
		}
		if !strings.Contains(body, `<span class="cv-inline-mono text-fg-1">assets/../../etc</span> climbs out of the site&#39;s folder.`) &&
			!strings.Contains(body, `<span class="cv-inline-mono text-fg-1">assets/../../etc</span> climbs out of the site's folder.`) {
			t.Errorf("the entry isn't drawn in mono with its reason:\n%s", body)
		}
		input := regexp.MustCompile(`<input class="cv-file"[^>]*>`).FindString(body)
		if !strings.Contains(input, `aria-invalid="true"`) || !strings.Contains(input, "autofocus") {
			t.Errorf("the Site input = %q, want it invalid and focused", input)
		}
		if _, err := e.Store.GetApp(context.Background(), "evil"); err == nil {
			t.Error("an app was made from a refused site")
		}
		if strings.Contains(text(body), "Choose the file again") {
			t.Error("a refusal at the file says to choose it again as well")
		}
	})

	t.Run("a zip that can't be read is refused at the Site field", func(t *testing.T) {
		resp, body := e.newSite(t, "broken", "broken.example.com", append([]byte("PK\x03\x04"), "not really a zip"...))
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="site-error"`) ||
			!strings.Contains(text(body), "The upload looks like a zip, but it can't be read as one.") {
			t.Errorf("POST = %d, want 422 at Site:\n%s", resp.StatusCode, text(body))
		}
	})

	t.Run("a refusal for another field keeps what was typed and asks for the file again", func(t *testing.T) {
		long := strings.Repeat("a", 40)
		resp, body := e.newSite(t, long, "keep.example.com", sitePage("k"), field{"singlePage", "on"})
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="name-error"`) {
			t.Fatalf("POST = %d, want 422 at Name:\n%s", resp.StatusCode, text(body))
		}
		if !strings.Contains(body, `value="`+long+`"`) || !strings.Contains(body, `value="keep.example.com"`) {
			t.Errorf("the form lost the name or the domain:\n%s", body)
		}
		if m := regexp.MustCompile(`<input type="checkbox" id="singlePage"[^>]*>`).FindString(body); !strings.Contains(m, "checked") {
			t.Errorf("the single-page choice was lost: %q", m)
		}
		if !strings.Contains(text(body), "Choose the file again: the browser doesn't keep it.") {
			t.Errorf("the Site field doesn't ask for the file again:\n%s", text(body))
		}
	})

	t.Run("a name that is taken is refused at the name", func(t *testing.T) {
		resp, body := e.newSite(t, "home", "other.example.com", sitePage("again"))
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text(body), "An app called home already exists.") {
			t.Errorf("POST = %d, want 422 at Name:\n%s", resp.StatusCode, text(body))
		}
	})

	t.Run("a bucket that fails is a notice and nothing is saved", func(t *testing.T) {
		e.main.Fail("PUT", http.StatusServiceUnavailable)
		defer e.main.Fail("PUT", 0)
		resp, body := e.newSite(t, "wet", "wet.example.com", sitePage("wet"))
		if resp.StatusCode != http.StatusBadGateway || !strings.Contains(text(body), `couldn't store the site in the backup destination "main"`) {
			t.Errorf("POST = %d, want 502 saying the destination failed:\n%s", resp.StatusCode, text(body))
		}
		if _, err := e.Store.GetApp(context.Background(), "wet"); err == nil {
			t.Error("an app was saved though the upload failed")
		}
		if strings.Contains(body, siteSecretKey) {
			t.Error("the page shows the destination's key")
		}
	})
}

func TestStaticSiteRoles(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)
	deployer := e.person(t, "deployer@example.com", service.PersonInput{Email: "deployer@example.com", OrgRole: service.OrgMember,
		Projects: []service.ProjectRole{{Project: "shop", Role: service.RoleView, Environments: map[string]service.Role{"staging": service.RoleDeploy}}}})
	maker := e.person(t, "maker@example.com", service.PersonInput{Email: "maker@example.com", OrgRole: service.OrgMember,
		Projects: []service.ProjectRole{{Project: "shop", Role: service.RoleMaintain}}})

	t.Run("the place is read from a multipart form without reading the file", func(t *testing.T) {
		// Deploy in staging isn't enough to make an app there; maintain in shop is, and only there.
		if resp, _ := e.postSite(t, deployer, "/apps/new/site", []field{{"name", "d"}, {"place", "shop/staging"}, {"domain", "d.example.com"}}, sitePage("d")); resp.StatusCode != http.StatusForbidden {
			t.Errorf("deploy-level person making a site = %d, want 403", resp.StatusCode)
		}
		if resp, _ := e.postSite(t, maker, "/apps/new/site", []field{{"name", "m"}, {"place", "other/production"}, {"domain", "m.example.com"}}, sitePage("m")); resp.StatusCode != http.StatusForbidden {
			t.Errorf("maintain in shop making a site in another project = %d, want 403", resp.StatusCode)
		}
		resp, body := e.postSite(t, maker, "/apps/new/site", []field{{"name", "m"}, {"place", "shop/staging"}, {"domain", "m.example.com"}}, sitePage("m"))
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("maintain in shop making a site in shop = %d, want 303:\n%s", resp.StatusCode, text(body))
		}
		e.waitSite(t, "shop--staging--m")
	})

	t.Run("a place after the file is refused", func(t *testing.T) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		fw, _ := w.CreateFormFile("site", "site.html")
		fw.Write(sitePage("late"))
		w.WriteField("name", "late")
		w.WriteField("place", "shop/staging")
		w.WriteField("domain", "late.example.com")
		w.Close()
		resp, body := e.postRaw(t, maker, "/apps/new/site", buf.Bytes(), w.FormDataContentType())
		if resp.StatusCode == http.StatusSeeOther {
			t.Errorf("a post with its place after the file was accepted:\n%s", text(body))
		}
	})

	t.Run("an upload to an app is deploy-level", func(t *testing.T) {
		id := "shop--staging--m"
		rev := e.revisionOf(t, id)
		resp, body := e.postSite(t, deployer, "/apps/"+id+"/site", []field{{"revision", rev}}, sitePage("new"))
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("deploy-level person uploading to staging = %d, want 303:\n%s", resp.StatusCode, text(body))
		}
		other := "shop--production--p"
		if _, err := e.Svc.DeploySite(context.Background(), other, bytes.NewReader(sitePage("p")), "", service.SiteOptions{}, service.Condition{IfNew: true}, app.TriggerManual); err != nil {
			t.Fatal(err)
		}
		if resp, _ := e.postSite(t, deployer, "/apps/"+other+"/site", []field{{"revision", e.revisionOf(t, other)}}, sitePage("no")); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a view-only person uploading to production = %d, want 403", resp.StatusCode)
		}
	})
}

func (e *siteEnv) revisionOf(t *testing.T, id string) string {
	t.Helper()
	rec, err := e.Store.GetApp(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Revision
}

func TestPeekMultipartKeepsTheBody(t *testing.T) {
	body, ct := multipartBody(t, []field{{"name", "web"}, {"place", "shop/staging"}}, bytes.Repeat([]byte("file bytes "), 5000))
	r := httptest.NewRequest(http.MethodPost, "/apps/new/site", bytes.NewReader(body))
	r.Header.Set("Content-Type", ct)
	v := peekForm(r)
	if v.Get("place") != "shop/staging" || v.Get("name") != "web" {
		t.Errorf("peeked %v, want the place and the name", v)
	}
	again, err := io.ReadAll(r.Body)
	if err != nil || !bytes.Equal(again, body) {
		t.Errorf("the body after the peek is %d bytes (%v), want the original %d", len(again), err, len(body))
	}
}

func TestReadSiteUploadStopsAtTheLimit(t *testing.T) {
	big := bytes.Repeat([]byte("a"), app.MaxSiteBytes+1)
	body, ct := multipartBody(t, []field{{"name", "web"}}, big)
	r := httptest.NewRequest(http.MethodPost, "/apps/new/site", bytes.NewReader(body))
	r.Header.Set("Content-Type", ct)
	up, err := readSiteUpload(httptest.NewRecorder(), r)
	if err != nil || !up.tooBig {
		t.Fatalf("readSiteUpload = tooBig %v, %v; want a file over the limit", up.tooBig, err)
	}
	if len(up.file) != 0 {
		t.Errorf("an over-limit file was kept (%d bytes)", len(up.file))
	}
	if up.fields.Get("name") != "web" {
		t.Errorf("fields = %v, want the name before the file", up.fields)
	}
}

func TestSiteAppPages(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)
	resp, body := e.newSite(t, "home", "home.example.com", siteZip(t, [2]string{"index.html", "<h1>hi</h1>"}, [2]string{"a.css", "x{}"}, [2]string{"b.js", "1"}))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("make the site: %d\n%s", resp.StatusCode, body)
	}
	e.waitSite(t, "home")
	st := e.storedSite(t, "home")
	short := st.Archive[:8]
	facts := siteFacts(st)

	t.Run("with no copy running the form says it isn't deployed yet", func(t *testing.T) {
		_, body := e.get(t, "/apps/home/deployments")
		if !strings.Contains(text(body), "Not deployed yet.") || strings.Contains(text(body), "Live: site") {
			t.Errorf("the form's first line isn't \"Not deployed yet.\":\n%s", text(body))
		}
	})
	e.runSite(t, "home")

	t.Run("Deployments has the upload form, the live line, no image input and the site in the history", func(t *testing.T) {
		resp, body := e.get(t, "/apps/home/deployments")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET = %d:\n%s", resp.StatusCode, body)
		}
		page := text(body)
		for _, want := range []string{
			"Live: site " + short + " · " + facts + ".",
			"One HTML file, or a .zip or .tar.gz of the folder. Up to 50 MB.",
			"A large upload takes a while: keep this page open until the app's page loads.",
			"site " + short + " · " + facts,
		} {
			if !strings.Contains(page, want) {
				t.Errorf("the tab lacks %q:\n%s", want, page)
			}
		}
		for _, want := range []string{`action="/apps/home/site"`, `enctype="multipart/form-data"`, `name="revision" value="` + e.revisionOf(t, "home") + `"`,
			`type="file" name="site"`, `>Upload and deploy</button>`, `title="` + st.Archive + `"`,
			`Live: site <span class="cv-inline-mono" title="` + st.Archive + `">` + short + `</span>`} {
			if !strings.Contains(body, want) {
				t.Errorf("the tab lacks %q", want)
			}
		}
		for _, not := range []string{`name="image.`, `aria-label="Images as deployed"`, staticDigest, "Keep the image"} {
			if strings.Contains(body, not) {
				t.Errorf("the tab has %q", not)
			}
		}
		// Redeploying and exporting a version stay.
		if !strings.Contains(body, "Redeploy this version") || !strings.Contains(body, "Export jobspec") {
			t.Errorf("the history entry lost Redeploy or Export")
		}
	})

	t.Run("the single-page box shows what is live", func(t *testing.T) {
		_, body := e.get(t, "/apps/home/deployments")
		if m := regexp.MustCompile(`<input type="checkbox" id="singlePage"[^>]*>`).FindString(body); m == "" || strings.Contains(m, "checked") {
			t.Errorf("the box = %q, want it off for a site that isn't single-page", m)
		}
	})

	t.Run("an upload replaces the site, and the box is the form's", func(t *testing.T) {
		resp, body := e.postSite(t, e.Cookie, "/apps/home/site", []field{{"revision", e.revisionOf(t, "home")}, {"singlePage", "on"}}, siteZip(t, [2]string{"index.html", "<h1>two</h1>"}))
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(resp.Header.Get("Location"), "/apps/home/deployments#deployment-") {
			t.Fatalf("POST /apps/home/site = %d to %q:\n%s", resp.StatusCode, resp.Header.Get("Location"), text(body))
		}
		e.waitSite(t, "home")
		got := e.storedSite(t, "home")
		if got.Archive == st.Archive || got.Files != 1 || !got.SinglePage || got.Destination != "main" {
			t.Errorf("site after the upload = %+v, want one new single-page file kept in main", got)
		}
		if got := e.storedApp(t, "home"); got.Services[0].Domains[0].Host != "home.example.com" {
			t.Errorf("the upload changed the domain: %+v", got.Services[0].Domains)
		}
		_, page := e.get(t, "/apps/home/deployments")
		if m := regexp.MustCompile(`<input type="checkbox" id="singlePage"[^>]*>`).FindString(page); !strings.Contains(m, "checked") {
			t.Errorf("the box = %q, want it on now", m)
		}
		if !strings.Contains(text(page), "site "+got.Archive[:8]) || !strings.Contains(text(page), "site "+short) {
			t.Errorf("the history lacks both versions' site lines:\n%s", text(page))
		}
	})

	t.Run("a stale page is refused and drawn again", func(t *testing.T) {
		resp, body := e.postSite(t, e.Cookie, "/apps/home/site", []field{{"revision", "0000000000000000"}}, sitePage("stale"))
		if resp.StatusCode != http.StatusConflict || !strings.Contains(text(body), changedSincePage) {
			t.Errorf("POST with an old revision = %d, want 409 with %q:\n%s", resp.StatusCode, changedSincePage, text(body))
		}
		if !strings.Contains(body, `name="revision" value="`+e.revisionOf(t, "home")+`"`) {
			t.Error("the redrawn form doesn't carry the current revision")
		}
	})

	t.Run("a refused site is drawn at the Site field of the tab", func(t *testing.T) {
		resp, body := e.postSite(t, e.Cookie, "/apps/home/site", []field{{"revision", e.revisionOf(t, "home")}}, siteZip(t, [2]string{"/etc/passwd", "x"}))
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="site-error"`) ||
			!strings.Contains(body, `<span class="cv-inline-mono text-fg-1">/etc/passwd</span>`) {
			t.Errorf("POST = %d, want 422 with the entry in mono at Site:\n%s", resp.StatusCode, text(body))
		}
		if strings.Contains(text(body), "Choose the file again") {
			t.Error("a refusal at the file says to choose it again as well")
		}
	})

	t.Run("no file asks for one at the Site field", func(t *testing.T) {
		resp, body := e.postSite(t, e.Cookie, "/apps/home/site", []field{{"revision", e.revisionOf(t, "home")}}, nil)
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `id="site-error"`) {
			t.Errorf("POST with no file = %d, want 422 at Site:\n%s", resp.StatusCode, text(body))
		}
	})

	t.Run("an app that isn't a site refuses an upload", func(t *testing.T) {
		e.seed(t, blogApp())
		resp, body := e.postSite(t, e.Cookie, "/apps/blog/site", []field{{"revision", e.revisionOf(t, "blog")}}, sitePage("x"))
		if resp.StatusCode != http.StatusConflict || !strings.Contains(text(body), "This app isn't a static site") {
			t.Errorf("POST = %d, want 409 saying it isn't a site:\n%s", resp.StatusCode, text(body))
		}
	})

	t.Run("an image app's Deployments tab keeps its image form", func(t *testing.T) {
		_, body := e.get(t, "/apps/blog/deployments")
		if !strings.Contains(body, `name="image.`) || strings.Contains(body, `type="file"`) {
			t.Errorf("the image app's tab changed:\n%s", body)
		}
	})
}

func TestSiteAppConfigure(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)
	if resp, body := e.newSite(t, "home", "home.example.com", sitePage("c"), field{"singlePage", "on"}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("make the site: %d\n%s", resp.StatusCode, body)
	}
	e.waitSite(t, "home")
	st := e.storedSite(t, "home")
	short, facts := st.Archive[:8], siteFacts(st)

	t.Run("Overview says Static site, the site and where it is kept, and links to the upload", func(t *testing.T) {
		_, body := e.get(t, "/apps/home/configure")
		page := text(body)
		for _, want := range []string{"Static site", "Site " + short + " · " + facts + ", kept in main.", "Upload a new version", "Served by Caddy"} {
			if !strings.Contains(page, want) {
				t.Errorf("Overview lacks %q:\n%s", want, page)
			}
		}
		if !strings.Contains(body, `href="/apps/home/deployments#deploy"`) {
			t.Errorf("the button doesn't lead to the upload form:\n%s", body)
		}
		if strings.Contains(body, staticDigest) || strings.Contains(page, "No domain yet") {
			t.Errorf("Overview shows the site's image, or says there is no domain:\n%s", page)
		}
	})

	t.Run("Source is read-only with its four rows", func(t *testing.T) {
		_, body := e.get(t, "/apps/home/configure/source")
		page := text(body)
		for _, want := range []string{"Static site", "Site " + short, "Size " + facts, "Kept in main", "Unknown paths serve /index.html (single-page app)"} {
			if !strings.Contains(page, want) {
				t.Errorf("Source lacks %q:\n%s", want, page)
			}
		}
		if !strings.Contains(body, `title="`+st.Archive+`"`) || !strings.Contains(body, `<a href="/settings/backup-storage" class="cv-inline-mono">main</a>`) {
			t.Errorf("Source lacks the full digest in a title, or the admin's link to Backup storage:\n%s", body)
		}
		if !strings.Contains(body, `<a href="/apps/home/deployments#deploy" class="cv-btn cv-btn-secondary cv-btn-sm">Upload a new version</a>`) {
			t.Errorf("Source lacks the Upload a new version link")
		}
		for _, not := range []string{`name="svc.`, "Deploy from Compose", staticDigest, `name="image`} {
			if strings.Contains(body, not) {
				t.Errorf("Source has %q", not)
			}
		}
		if strings.Contains(body, `action="/apps/home/configure`) || strings.Contains(body, `action="/apps/home/compose`) {
			t.Errorf("Source has a form to change the app:\n%s", body)
		}
	})

	t.Run("a site that answers 404 says so", func(t *testing.T) {
		if resp, body := e.newSite(t, "plain", "plain.example.com", sitePage("p")); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("make the site: %d\n%s", resp.StatusCode, body)
		}
		e.waitSite(t, "plain")
		_, body := e.get(t, "/apps/plain/configure/source")
		if !strings.Contains(text(body), "Unknown paths answer 404") {
			t.Errorf("Source doesn't say an unknown path answers 404:\n%s", text(body))
		}
	})

	t.Run("Services says Served by Caddy and has no image input", func(t *testing.T) {
		_, body := e.get(t, "/apps/home/configure/services")
		if !strings.Contains(text(body), "Served by Caddy") {
			t.Errorf("Services doesn't say Served by Caddy:\n%s", text(body))
		}
		for _, not := range []string{staticDigest, `id="image`, `name="svc.web.image"`, "library/caddy"} {
			if strings.Contains(body, not) {
				t.Errorf("Services shows %q", not)
			}
		}
		// Copies, memory and the health check's timing are still the form's; its path is Caddy's.
		if !strings.Contains(text(body), "Copies & size") || !strings.Contains(text(body), "Health check") {
			t.Errorf("Services lost its size or health fields:\n%s", text(body))
		}
		if !strings.Contains(text(body), "GET /.well-known/caravana-health, answered by Caddy.") {
			t.Errorf("Services doesn't draw the health path as Caddy's:\n%s", text(body))
		}
		for _, not := range []string{`name="svc.web.healthPath"`, "/etc/caddy/Caddyfile", "Edited through the API or a Compose file"} {
			if strings.Contains(body, not) {
				t.Errorf("Services shows %q for a site", not)
			}
		}
		if !strings.Contains(body, `name="svc.web.healthInterval"`) {
			t.Errorf("Services lost the health check's interval")
		}
		// Only the request is a value; Every and Timeout stay side by side without the Path input.
		if !strings.Contains(body, `<span class="cv-inline-mono">GET /.well-known/caravana-health</span>, answered by Caddy.`) ||
			!strings.Contains(body, `class="grid grid-cols-2 gap-[13px] items-start"`) {
			t.Errorf("Services' health check for a site isn't drawn as ruled:\n%s", body)
		}
	})

	t.Run("a Services save keeps Caddy's health path", func(t *testing.T) {
		resp, body := e.postForm(t, "/apps/home/configure", url.Values{
			"revision": {e.revisionOf(t, "home")}, "section": {"services"}, "svc.web.form": {"1"},
			"svc.web.copies": {"1"}, "svc.web.healthInterval": {"20"}, "svc.web.healthTimeout": {"3"},
		})
		if resp.StatusCode >= 400 {
			t.Fatalf("save: %d\n%s", resp.StatusCode, text(body))
		}
		rec, err := e.Svc.GetApp(context.Background(), "home")
		if err != nil {
			t.Fatal(err)
		}
		h := rec.App.Services[0].Health
		if h == nil || h.Path != "/.well-known/caravana-health" || h.Interval != 20e9 {
			t.Errorf("health = %+v, want Caddy's path with the new interval", h)
		}
	})

	t.Run("a site with no domain says so on Overview", func(t *testing.T) {
		if _, err := e.Svc.DeploySite(context.Background(), "bare", bytes.NewReader(sitePage("b")), "", service.SiteOptions{}, service.Condition{IfNew: true}, app.TriggerManual); err != nil {
			t.Fatal(err)
		}
		e.waitSite(t, "bare")
		_, body := e.get(t, "/apps/bare/configure")
		page := text(body)
		if !strings.Contains(page, "No domain yet: add one to reach the site.") || strings.Contains(page, "No domains. Copies are reachable only inside the app.") {
			t.Errorf("Overview's Domains panel doesn't say a site has no domain yet:\n%s", page)
		}
		if !strings.Contains(body, "Add domain") {
			t.Error("Add domain is gone")
		}
	})

	t.Run("the Apps home calls it a site", func(t *testing.T) {
		_, body := e.get(t, "/apps?kind=site")
		if !strings.Contains(body, `<a href="/apps/home" class="cv-app-name">home</a><span class="cv-kind">site</span>`) {
			t.Errorf("the Apps home doesn't word the app as a site:\n%s", text(body))
		}
		if !hasOption(kindOptions, kindSite) {
			t.Error("the kind filter has no Site option")
		}
	})
}

func TestStaticSiteKeyNeverShows(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)
	offsite := s3test.New()
	offsite.SecretAccessKey = siteSecretKey + "-offsite"
	t.Cleanup(offsite.Close)
	e.addDestination(t, "offsite", offsite)

	if resp, body := e.newSite(t, "home", "home.example.com", sitePage("k"), field{"destination", "offsite"}); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("make the site: %d\n%s", resp.StatusCode, body)
	}
	e.waitSite(t, "home")

	var pages []string
	for _, path := range []string{"/apps/new?from=site", "/apps/home", "/apps/home/deployments", "/apps/home/configure", "/apps/home/configure/source",
		"/apps/home/configure/services", "/apps/home/configure/integrations", "/apps/home/variables", "/apps/home/domains", "/apps/home/backups",
		"/apps", "/settings/backup-storage", "/apps/home/deployments/" + e.deployments(t, "home")[0].Deployment.ID + "/jobspec"} {
		_, body := e.get(t, path)
		pages = append(pages, body)
	}
	// Refusals draw the form again: they must not carry the key either.
	_, refused := e.newSite(t, "bad", "bad.example.com", siteZip(t, [2]string{"../x", "x"}))
	_, stored := e.postSite(t, e.Cookie, "/apps/home/site", []field{{"revision", e.revisionOf(t, "home")}}, nil)
	pages = append(pages, refused, stored)
	for i, body := range pages {
		for _, key := range []string{siteSecretKey, offsite.SecretAccessKey} {
			if strings.Contains(body, key) {
				t.Errorf("page %d shows a destination's secret key", i)
			}
		}
	}
	if logs := e.Logs.String(); strings.Contains(logs, siteSecretKey) || strings.Contains(logs, offsite.SecretAccessKey) {
		t.Error("the log shows a destination's secret key")
	}
}

// TestPeekMultipartReadsOnlyTheStart checks the access rule's look into a multipart body stops after
// multipartPeekTotal bytes, however many small fields come first, and leaves the whole body for the handler.
func TestPeekMultipartReadsOnlyTheStart(t *testing.T) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("place", "shop/staging"); err != nil {
		t.Fatal(err)
	}
	for i := range 5000 {
		if err := mw.WriteField(fmt.Sprintf("f%d", i), strings.Repeat("x", 100)); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	whole := body.Bytes()
	r := httptest.NewRequest(http.MethodPost, "/apps/new/site", bytes.NewReader(whole))
	r.Header.Set("Content-Type", mw.FormDataContentType())

	got := peekMultipart(r)
	if got.Get("place") != "shop/staging" {
		t.Errorf("place = %q", got.Get("place"))
	}
	if n := len(got); n*100 > multipartPeekTotal+4096 {
		t.Errorf("read %d fields, more than the first %d bytes hold", n, multipartPeekTotal)
	}
	rest, err := io.ReadAll(r.Body)
	if err != nil || !bytes.Equal(rest, whole) {
		t.Errorf("the body isn't whole after the peek (%d of %d bytes, %v)", len(rest), len(whole), err)
	}
}

// Redeploy this version of a site whose archive the clean-up removed is refused in the entry's confirmation, in
// the service's words, never the server-error page; and the confirmation names the site's files, not images.
func TestSiteRedeployOfARemovedVersion(t *testing.T) {
	e := newSiteEnv(t)
	e.addDestination(t, "main", e.main)
	ctx := context.Background()
	if resp, body := e.newSite(t, "home", "home.example.com", sitePage("one")); resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /apps/new/site = %d:\n%s", resp.StatusCode, text(body))
	}
	first := e.waitSite(t, "home")
	e.runSite(t, "home")
	firstSite := *e.storedSite(t, "home")
	if _, err := e.Svc.DeploySite(ctx, "home", bytes.NewReader(sitePage("two")), "", service.SiteOptions{}, service.Condition{}, app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	e.waitSite(t, "home")

	_, page := e.get(t, "/apps/home/deployments")
	if !strings.Contains(page, "its site&#39;s files, as they were uploaded,") && !strings.Contains(page, "its site's files, as they were uploaded,") {
		t.Errorf("the redeploy confirmation of a site version doesn't name its files:\n%s", text(page))
	}
	if strings.Contains(page, "the images below, pinned as they were") {
		t.Errorf("the redeploy confirmation of a site version speaks of images:\n%s", text(page))
	}

	for _, k := range e.main.Keys() {
		if strings.Contains(k, firstSite.Archive) {
			e.main.Remove(k)
		}
	}
	resp, body := e.postForm(t, "/apps/home/deployments/"+first.Deployment.ID+"/redeploy", url.Values{})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("POST redeploy = %d, want 409:\n%s", resp.StatusCode, text(body))
	}
	if !strings.Contains(text(body), "This version's site was removed from main: only the newest") {
		t.Errorf("the refusal doesn't say the site was removed:\n%s", text(body))
	}
	if strings.Contains(body, siteSecretKey) {
		t.Error("the page holds the destination's key")
	}
}
