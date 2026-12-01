package api

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/s3/s3test"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// siteKey is the destination's secret key: it must be in no answer.
const siteKey = "s3cret-sentinel-064-api-key"

// siteEnv is a test environment whose default backup destination "main" is a fake bucket.
func siteEnv(t *testing.T) (*testEnv, *s3test.Server) {
	t.Helper()
	e := newTestEnv(t, "")
	e.Registry.AddPinned(nomadjob.DefaultStaticImage) // the built-in static site image
	srv := s3test.New()
	srv.SecretAccessKey = siteKey
	t.Cleanup(srv.Close)
	secret := srv.SecretAccessKey
	if _, err := e.Service.SaveBackupDestination(context.Background(), "main", service.DestinationInput{Endpoint: srv.URL,
		Region: srv.Region, Bucket: srv.Bucket, Prefix: "caravana", AccessKeyID: srv.AccessKeyID, SecretAccessKey: &secret}); err != nil {
		t.Fatal(err)
	}
	return e, srv
}

// putSite sends a PUT /v1/apps/{id}/site to base (e.URL has the owner's token) with the headers given as pairs.
func putSite(t *testing.T, base, auth, id, query, contentType string, body []byte, headers ...string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPut, base+"/v1/apps/"+id+"/site"+query, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := noRedirects.Do(req)
	if err != nil {
		t.Fatalf("PUT site of %s: %v", id, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func sitePage(n string) []byte {
	return []byte("<!doctype html><title>" + n + "</title><h1>hello " + n + "</h1>")
}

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

// siteAppRecord is the part of getApp's answer a site app is checked by.
type siteAppRecord struct {
	App struct {
		Source   struct{ Kind string } `json:"source"`
		Services []struct {
			Site *struct {
				Archive     string `json:"archive"`
				Destination string `json:"destination"`
				SinglePage  bool   `json:"singlePage"`
			} `json:"site"`
		} `json:"services"`
	} `json:"app"`
}

type siteDeployment struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Site   *struct {
		Archive string `json:"archive"`
		Size    int64  `json:"size"`
		Files   int    `json:"files"`
	} `json:"site"`
	Origin *struct {
		Commit string `json:"commit"`
	} `json:"origin"`
	Warnings []struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	} `json:"warnings"`
}

func TestDeploySite(t *testing.T) {
	e, srv := siteEnv(t)
	doc := loadContract(t)

	// A new app: If-None-Match: * creates it. The answer is a deployment like deployApp's, with the site.
	status, hdr, raw := putSite(t, e.URL, "", "home", "?singlePage=true", "text/html", sitePage("one"),
		"If-None-Match", "*", "Caravana-Origin-Commit", "abc1234")
	if status != http.StatusAccepted {
		t.Fatalf("deploySite = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "Deployment")
	first := decodeAs[siteDeployment](t, raw)
	if hdr.Get("Location") != "/v1/apps/home/deployments/"+first.ID {
		t.Errorf("Location = %q", hdr.Get("Location"))
	}
	if first.Site == nil || len(first.Site.Archive) != 64 || first.Site.Files != 1 || first.Site.Size < 1 {
		t.Errorf("the deployment's site = %+v", first.Site)
	}
	if first.Origin == nil || first.Origin.Commit != "abc1234" {
		t.Errorf("origin = %+v", first.Origin)
	}
	waitHealthy(t, e, "home", first.ID)
	if keys := srv.Keys(); len(keys) != 1 || !strings.Contains(keys[0], "/_sites/home/"+first.Site.Archive+".tar.gz") {
		t.Errorf("the bucket holds %v, want the archive %s", keys, first.Site.Archive)
	}

	// The stored app serves it: Service.site, in the contract.
	status, hdr, raw = call(t, http.MethodGet, e.URL+"/v1/apps/home", "", "")
	if status != http.StatusOK {
		t.Fatalf("getApp = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "AppRecord")
	rec := decodeAs[siteAppRecord](t, raw)
	if rec.App.Source.Kind != "site" || len(rec.App.Services) != 1 || rec.App.Services[0].Site == nil ||
		rec.App.Services[0].Site.Archive != first.Site.Archive || rec.App.Services[0].Site.Destination != "main" || !rec.App.Services[0].Site.SinglePage {
		t.Fatalf("stored app = %+v", rec)
	}
	revision := strings.Trim(hdr.Get("ETag"), `"`)

	// A stale revision is 412 and stores nothing; the right one deploys a zip as octet-stream.
	zipped := siteZip(t, [2]string{"index.html", "<h1>two</h1>"}, [2]string{"app.js", "x"})
	status, _, raw = putSite(t, e.URL, "", "home", "", "application/zip", zipped, "If-Match", `"0000000000000000"`)
	wantError(t, "a stale If-Match", status, raw, http.StatusPreconditionFailed, codeAppChanged, "")
	if len(srv.Keys()) != 1 {
		t.Errorf("a refused upload left %v in the bucket", srv.Keys())
	}
	status, _, raw = putSite(t, e.URL, "", "home", "", "application/octet-stream", zipped, "If-Match", `"`+revision+`"`)
	if status != http.StatusAccepted {
		t.Fatalf("deploySite with the right revision = %d %s", status, raw)
	}
	second := decodeAs[siteDeployment](t, raw)
	if second.Site == nil || second.Site.Files != 2 || second.Site.Archive == first.Site.Archive {
		t.Errorf("second site = %+v", second.Site)
	}
	waitHealthy(t, e, "home", second.ID)

	// The same files again: the same archive, nothing new in the bucket.
	status, _, raw = putSite(t, e.URL, "", "home", "", "application/zip", zipped)
	if status != http.StatusAccepted {
		t.Fatalf("the same site again = %d %s", status, raw)
	}
	if again := decodeAs[siteDeployment](t, raw); again.Site == nil || again.Site.Archive != second.Site.Archive {
		t.Errorf("same files, another archive: %+v", again.Site)
	}
	if n := len(srv.Keys()); n > 2 {
		t.Errorf("the bucket holds %d archives, want at most 2: %v", n, srv.Keys())
	}

	// Refusals name themselves and store nothing.
	before := len(srv.Keys())
	status, _, raw = putSite(t, e.URL, "", "home", "", "application/zip", siteZip(t, [2]string{"../evil.html", "x"}))
	body := wantError(t, "a zip that climbs out", status, raw, http.StatusUnprocessableEntity, codeSiteRefused, "site")
	if !strings.Contains(body.Error.Message, "../evil.html") {
		t.Errorf("the refusal doesn't name the entry: %q", body.Error.Message)
	}
	status, _, raw = putSite(t, e.URL, "", "home", "", "text/html", nil)
	wantError(t, "an empty upload", status, raw, http.StatusUnprocessableEntity, codeSiteRefused, "site")
	if len(srv.Keys()) != before {
		t.Errorf("a refused site changed the bucket: %v", srv.Keys())
	}

	// If-None-Match: * on an app that exists is 409 app_exists; with If-Match, 400.
	status, _, raw = putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"), "If-None-Match", "*")
	wantError(t, "create over an existing app", status, raw, http.StatusConflict, codeAppExists, "id")
	status, _, raw = putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"), "If-None-Match", "*", "If-Match", `"abc"`)
	wantError(t, "both preconditions", status, raw, http.StatusBadRequest, codeInvalidField, "If-None-Match")

	// Nothing the destination's key says is in an answer.
	if strings.Contains(string(raw), siteKey) {
		t.Errorf("an answer holds the key: %s", raw)
	}
}

func TestDeploySiteRequestChecks(t *testing.T) {
	e, _ := siteEnv(t)

	status, _, raw := putSite(t, e.URL, "", "home", "", "application/json", []byte(`{}`))
	wantError(t, "a JSON body", status, raw, http.StatusUnsupportedMediaType, codeUnsupportedMediaType, "")
	status, _, raw = putSite(t, e.URL, "", "home", "", "", sitePage("x"))
	wantError(t, "no Content-Type", status, raw, http.StatusUnsupportedMediaType, codeUnsupportedMediaType, "")
	status, _, raw = putSite(t, e.URL, "", "home", "?singlePage=maybe", "text/html", sitePage("x"))
	wantError(t, "singlePage=maybe", status, raw, http.StatusBadRequest, codeInvalidField, "singlePage")
	status, _, raw = putSite(t, e.URL, "", "home", "?destination=nowhere", "text/html", sitePage("x"))
	wantError(t, "an unknown destination", status, raw, http.StatusBadRequest, codeInvalidField, "destination")
	status, _, raw = putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"), "Caravana-Origin-Commit", "not-hex!")
	wantError(t, "a bad origin", status, raw, http.StatusUnprocessableEntity, codeInvalidField, "Caravana-Origin-Commit")
	status, _, raw = putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"), "If-Match", "*")
	wantError(t, "If-Match: *", status, raw, http.StatusBadRequest, codeInvalidField, "If-Match")
	// If-Match for an app that isn't stored.
	status, _, raw = putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"), "If-Match", `"0123456789abcdef"`)
	if status != http.StatusNotFound && status != http.StatusPreconditionFailed {
		t.Errorf("If-Match for an app that isn't there = %d %s", status, raw)
	}
}

// The limit is on the body, whether or not the client says its length.
func TestDeploySiteTooLarge(t *testing.T) {
	e, srv := siteEnv(t)
	s := &server{svc: e.Service, log: e.log}
	big := bytes.Repeat([]byte{'a'}, app.MaxSiteBytes+1)
	for name, body := range map[string]io.Reader{
		"with a Content-Length": bytes.NewReader(big),
		"chunked":               io.NopCloser(bytes.NewReader(big)),
	} {
		r := httptest.NewRequest(http.MethodPut, "/v1/apps/home/site", body)
		r.Header.Set("Content-Type", "text/html")
		r.SetPathValue("id", "home")
		w := httptest.NewRecorder()
		err := s.deploySite(w, r)
		if err == nil {
			t.Fatalf("%s: an upload over the limit was accepted", name)
		}
		got := s.toAPIError(r, err)
		if got.Status != http.StatusRequestEntityTooLarge || got.Code != codeSiteTooLarge {
			t.Errorf("%s: %d %s %s, want 413 site_too_large", name, got.Status, got.Code, got.Message)
		}
	}
	if len(srv.Keys()) != 0 {
		t.Errorf("a refused upload left %v in the bucket", srv.Keys())
	}
}

func TestDeploySiteNoDestination(t *testing.T) {
	e := newTestEnv(t, "")
	status, _, raw := putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"))
	body := wantError(t, "no backup destination", status, raw, http.StatusConflict, codeNoBackupDestination, "")
	if !strings.HasPrefix(body.Error.Message, "Add a backup destination in Settings") || strings.Contains(body.Error.Message, "PUT /v1") {
		t.Errorf("message = %q, want the site's own words", body.Error.Message)
	}
}

func TestDeploySiteNotASite(t *testing.T) {
	e, srv := siteEnv(t)
	deployOK(t, e, "whoami", whoamiBody)
	status, _, raw := putSite(t, e.URL, "", "whoami", "", "text/html", sitePage("x"))
	wantError(t, "an upload to an image app", status, raw, http.StatusConflict, codeNotASite, "")
	if len(srv.Keys()) != 0 {
		t.Errorf("a refused upload left %v in the bucket", srv.Keys())
	}
}

func TestDeploySiteStoreDown(t *testing.T) {
	e, srv := siteEnv(t)
	srv.Close() // the bucket is gone
	status, _, raw := putSite(t, e.URL, "", "home", "", "text/html", sitePage("x"))
	body := wantError(t, "a bucket that is down", status, raw, http.StatusBadGateway, codeSiteStoreUnavail, "")
	for _, secret := range []string{siteKey, srv.URL} {
		if strings.Contains(body.Error.Message, secret) {
			t.Errorf("the message holds %q: %s", secret, body.Error.Message)
		}
	}
	// Nothing was saved.
	if status, _, _ := call(t, http.MethodGet, e.URL+"/v1/apps/home", "", ""); status != http.StatusNotFound {
		t.Errorf("getApp after a failed upload = %d, want 404", status)
	}
}

// A deploy token may upload for its own app and no other; a person below deploy may not upload at all.
func TestDeploySiteDeployToken(t *testing.T) {
	e, _ := siteEnv(t)
	shopProject(t, e)
	auth := scopedToken(t, e, "shop", "home")

	status, _, raw := putSite(t, e.RawURL, auth, "shop--staging--home", "", "text/html", sitePage("x"), "If-None-Match", "*")
	// The token may deploy it, but creating an app is the person's maintain, which the owner behind the token has.
	if status != http.StatusAccepted {
		t.Fatalf("a deploy token uploading its own site = %d %s", status, raw)
	}
	status, _, raw = putSite(t, e.RawURL, auth, "shop--staging--other", "", "text/html", sitePage("x"))
	wantError(t, "another app", status, raw, http.StatusForbidden, codeTokenScope, "")
	status, _, raw = putSite(t, e.RawURL, "", "home", "", "text/html", sitePage("x"))
	wantError(t, "no credentials", status, raw, http.StatusUnauthorized, codeUnauthorized, "")
}

// ?domain= gives a site its address: a deploy token creates its own site with one, a domain the site lacks is added,
// and every refusal about it is on the field "domain" (400 for the value, 409 domain_taken, 403 not_allowed below
// the app's configure level).
func TestDeploySiteDomain(t *testing.T) {
	e, _ := siteEnv(t)
	doc := loadContract(t)
	shopProject(t, e)
	const id = "shop--staging--home"

	for query, what := range map[string]string{
		"?domain=": "an empty domain",
		"?domain=a.example.com&domain=b.example.com": "two domains",
		"?domain=not%20a%20host":                     "a value that isn't a host name",
		"?domain=-x.example.com":                     "a label that starts with a dash",
	} {
		status, _, raw := putSite(t, e.URL, "", id, query, "text/html", sitePage("x"))
		wantError(t, what, status, raw, http.StatusBadRequest, codeInvalidField, "domain")
	}
	if status, _, _ := call(t, http.MethodGet, e.URL+"/v1/apps/"+id, "", ""); status != http.StatusNotFound {
		t.Errorf("a refused domain stored the app: getApp = %d", status)
	}

	domainsOf := func(appID string) []string {
		t.Helper()
		status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/"+appID, "", "")
		if status != http.StatusOK {
			t.Fatalf("getApp(%s) = %d %s", appID, status, raw)
		}
		checkSchema(t, doc, raw, "AppRecord")
		rec := decodeAs[struct {
			App struct {
				Services []struct {
					Domains []struct {
						Host string `json:"host"`
					} `json:"domains"`
				} `json:"services"`
			} `json:"app"`
		}](t, raw)
		var out []string
		for _, d := range rec.App.Services[0].Domains {
			out = append(out, d.Host)
		}
		return out
	}

	// A deploy token (the owner's) creates its own site with its address, as deployApp with a body does.
	auth := scopedToken(t, e, "shop", "home")
	status, _, raw := putSite(t, e.RawURL, auth, id, "?domain=Home.Example.com", "text/html", sitePage("one"), "If-None-Match", "*")
	if status != http.StatusAccepted {
		t.Fatalf("a deploy token creating its site with a domain = %d %s", status, raw)
	}
	waitHealthy(t, e, id, decodeAs[siteDeployment](t, raw).ID)
	if got := domainsOf(id); !slices.Equal(got, []string{"home.example.com"}) {
		t.Errorf("domains = %v, want [home.example.com]", got)
	}

	// A domain the site lacks is added; one it has changes nothing.
	status, _, raw = putSite(t, e.URL, "", id, "?domain=www.example.com", "text/html", sitePage("two"))
	if status != http.StatusAccepted {
		t.Fatalf("adding a domain = %d %s", status, raw)
	}
	waitHealthy(t, e, id, decodeAs[siteDeployment](t, raw).ID)
	if got := domainsOf(id); !slices.Equal(got, []string{"home.example.com", "www.example.com"}) {
		t.Errorf("domains = %v, want both", got)
	}

	// Another app's domain.
	status, _, raw = putSite(t, e.URL, "", "shop--staging--other", "?domain=www.example.com", "text/html", sitePage("x"))
	wantError(t, "another app's domain", status, raw, http.StatusConflict, "domain_taken", "domain")

	// A deploy-level member, and their deploy token, may upload but not add a domain.
	memberID, memberToken := memberOf(t, e, "dee@example.com", []store.ProjectRoleRecord{{Project: "shop", Role: "deploy"}})
	created, err := e.Auth.CreateScopedAPIToken(context.Background(), memberID, "dee-ci", nil, &service.TokenScope{Project: "shop", App: "home"})
	if err != nil {
		t.Fatal(err)
	}
	for name, a := range map[string]string{"the member": "Bearer " + memberToken, "the member's deploy token": "Bearer " + created.Token} {
		status, _, raw = putSite(t, e.RawURL, a, id, "?domain=new.example.com", "text/html", sitePage("three"))
		wantError(t, name+" adding a domain", status, raw, http.StatusForbidden, "not_allowed", "domain")
	}
	status, _, raw = putSite(t, e.RawURL, "Bearer "+created.Token, id, "?domain=www.example.com", "text/html", sitePage("three"))
	if status != http.StatusAccepted {
		t.Fatalf("the member's deploy token naming a domain the site has = %d %s", status, raw)
	}
	waitHealthy(t, e, id, decodeAs[siteDeployment](t, raw).ID)
	if got := domainsOf(id); len(got) != 2 {
		t.Errorf("domains = %v after the refusals", got)
	}
}
