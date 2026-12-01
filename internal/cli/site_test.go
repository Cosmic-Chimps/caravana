package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

const siteExtra = `,"site":{"archive":"` +
	"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + `","size":120,"files":1}`

// siteFake answers a deploy of a site to app web, which doesn't exist (404).
func siteFake(t *testing.T) *apitest.Fake {
	t.Helper()
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 404, errorJSON("not_found", "app not found"))
	f.Reply("PUT /v1/apps/web/site", 202, deploymentJSON("d9", "web", "pending", siteExtra))
	return f
}

func TestDeploySiteFileCreatesTheApp(t *testing.T) {
	f := siteFake(t)
	res := run(t, f, setup{files: map[string]string{"page.html": "<h1>hello</h1>"}}, "deploy", "web", "--site", "page.html")
	if res.code != 0 || res.stdout != "deployment d9 of web: pending\n" {
		t.Fatalf("deploy --site = %d %q %q", res.code, res.stdout, res.stderr)
	}
	puts := requestsTo(f, "PUT", "/v1/apps/web/site")
	if len(puts) != 1 {
		t.Fatalf("%d uploads, want 1", len(puts))
	}
	p := puts[0]
	if p.Body != "<h1>hello</h1>" || p.Header.Get("Content-Type") != "text/html" || p.Header.Get("If-None-Match") != "*" ||
		p.Header.Get("If-Match") != "" || p.Query != "" {
		t.Errorf("upload = %+v", p)
	}
}

func TestDeploySiteChangesAnAppOnItsRevisionAndRetriesOnce(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordOne)
	var n atomic.Int32
	f.On("PUT /v1/apps/web/site", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusPreconditionFailed)
			io.WriteString(w, errorJSON("app_changed", "app web changed"))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		io.WriteString(w, deploymentJSON("d9", "web", "pending", siteExtra))
	})
	res := run(t, f, setup{files: map[string]string{"site.zip": "PK-pretend-zip"}}, "deploy", "web", "--site", "site.zip")
	if res.code != 0 {
		t.Fatalf("deploy --site = %d %q %q", res.code, res.stdout, res.stderr)
	}
	puts := requestsTo(f, "PUT", "/v1/apps/web/site")
	if len(puts) != 2 {
		t.Fatalf("%d uploads, want 2 (one retry)", len(puts))
	}
	for _, p := range puts {
		if p.Header.Get("If-Match") != `"`+revision+`"` || p.Header.Get("If-None-Match") != "" || p.Header.Get("Content-Type") != "application/zip" {
			t.Errorf("upload headers = %v", p.Header)
		}
	}
	if n := len(requestsTo(f, "GET", "/v1/apps/web")); n != 2 {
		t.Errorf("the app was read %d times, want 2 (again after the 412)", n)
	}

	// A second 412 is the answer.
	f.Reply("PUT /v1/apps/web/site", 412, errorJSON("app_changed", "app web changed"))
	res = run(t, f, setup{files: map[string]string{"site.zip": "x"}}, "deploy", "web", "--site", "site.zip")
	if res.code != 1 || !strings.Contains(res.stderr, "app_changed") {
		t.Errorf("a second 412 = %d %q", res.code, res.stderr)
	}
}

func TestDeploySiteOptionsAndContentTypes(t *testing.T) {
	files := map[string]string{"a.HTM": "x", "b.tgz": "x", "c.tar.gz": "x", "d.zip": "x"}
	for name, contentType := range map[string]string{"a.HTM": "text/html", "b.tgz": "application/gzip",
		"c.tar.gz": "application/gzip", "d.zip": "application/zip"} {
		f := siteFake(t)
		if res := run(t, f, setup{files: files}, "deploy", "web", "--site", name); res.code != 0 {
			t.Fatalf("%s = %d %s", name, res.code, res.stderr)
		}
		if got := requestsTo(f, "PUT", "/v1/apps/web/site")[0].Header.Get("Content-Type"); got != contentType {
			t.Errorf("%s sent as %q, want %q", name, got, contentType)
		}
	}

	for _, tt := range []struct {
		args      []string
		wantQuery string
	}{
		{nil, ""},
		{[]string{"--single-page"}, "singlePage=true"},
		{[]string{"--single-page=false"}, "singlePage=false"},
		{[]string{"--destination", "offsite"}, "destination=offsite"},
		{[]string{"--single-page", "--destination", "offsite"}, "destination=offsite&singlePage=true"},
		{[]string{"--domain", "www.example.com"}, "domain=www.example.com"},
		{[]string{"--domain", "WWW.Example.com", "--single-page"}, "domain=WWW.Example.com&singlePage=true"},
	} {
		f := siteFake(t)
		args := append([]string{"deploy", "web", "--site", "d.zip"}, tt.args...)
		if res := run(t, f, setup{files: files}, args...); res.code != 0 {
			t.Fatalf("%v = %d %s", args, res.code, res.stderr)
		}
		if got := requestsTo(f, "PUT", "/v1/apps/web/site")[0].Query; got != tt.wantQuery {
			t.Errorf("%v: query = %q, want %q", tt.args, got, tt.wantQuery)
		}
	}
}

// untar lists the names and contents of the tar.gz the command made.
func untar(t *testing.T, packed string) map[string]string {
	t.Helper()
	gz, err := gzip.NewReader(strings.NewReader(packed))
	if err != nil {
		t.Fatalf("not a gzip: %v", err)
	}
	out := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			t.Errorf("entry %s is type %c, want a regular file", h.Name, h.Typeflag)
		}
		data, _ := io.ReadAll(tr)
		out[h.Name] = string(data)
	}
}

func TestDeploySiteFolderIsPacked(t *testing.T) {
	f := siteFake(t)
	dist := fstest.MapFS{
		"index.html":    {Data: []byte("<h1>home</h1>")},
		"css/app.css":   {Data: []byte("h1{}")},
		"img/logo/a.js": {Data: []byte("1")},
	}
	res := run(t, f, setup{dirs: map[string]fstest.MapFS{"dist": dist}}, "deploy", "web", "--site", "dist")
	if res.code != 0 {
		t.Fatalf("deploy --site folder = %d %q", res.code, res.stderr)
	}
	p := requestsTo(f, "PUT", "/v1/apps/web/site")[0]
	if p.Header.Get("Content-Type") != "application/gzip" {
		t.Errorf("Content-Type = %q", p.Header.Get("Content-Type"))
	}
	got := untar(t, p.Body)
	want := map[string]string{"index.html": "<h1>home</h1>", "css/app.css": "h1{}", "img/logo/a.js": "1"}
	if len(got) != len(want) {
		t.Fatalf("the archive holds %v, want %v", got, want)
	}
	for name, content := range want {
		if got[name] != content {
			t.Errorf("%s = %q, want %q", name, got[name], content)
		}
	}
}

func TestDeploySiteFolderRefusals(t *testing.T) {
	for name, tt := range map[string]struct {
		dir  fstest.MapFS
		want string
	}{
		"a symbolic link": {fstest.MapFS{"index.html": {Data: []byte("x")}, "docs/link": {Mode: fs.ModeSymlink, Data: []byte("../x")}},
			`docs/link is a symbolic link: a site is files and folders only`},
		"a special file": {fstest.MapFS{"index.html": {Data: []byte("x")}, "pipe": {Mode: fs.ModeNamedPipe}},
			"pipe is a special file"},
		"no files": {fstest.MapFS{"empty": {Mode: fs.ModeDir}}, "the folder holds no files"},
	} {
		t.Run(name, func(t *testing.T) {
			f := siteFake(t)
			res := run(t, f, setup{dirs: map[string]fstest.MapFS{"dist": tt.dir}}, "deploy", "web", "--site", "dist")
			if res.code != 2 || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("= %d %q, want a usage error with %q", res.code, res.stderr, tt.want)
			}
			if len(f.Requests()) != 0 {
				t.Errorf("a refused folder made requests: %v", f.Requests())
			}
		})
	}
}

func TestDeploySiteTooLargeIsRefusedBeforeSending(t *testing.T) {
	f := siteFake(t)
	huge := strings.Repeat("a", 50<<20+1)
	res := run(t, f, setup{files: map[string]string{"big.zip": huge}}, "deploy", "web", "--site", "big.zip")
	if res.code != 2 || !strings.Contains(res.stderr, "more than the 50 MB a site may be") {
		t.Errorf("= %d %q", res.code, res.stderr)
	}
	if len(f.Requests()) != 0 {
		t.Errorf("an oversized site made requests: %v", f.Requests())
	}
	// A folder whose packed size is over the limit: incompressible content (a block of pseudo-random bytes).
	data := make([]byte, 1<<20)
	x := uint32(1)
	for i := range data {
		x = x*1664525 + 1013904223
		data[i] = byte(x >> 24)
	}
	dir := fstest.MapFS{}
	for i := 0; i < 52; i++ {
		dir["f"+string(rune('a'+i%26))+string(rune('a'+i/26))] = &fstest.MapFile{Data: data}
	}
	res = run(t, f, setup{dirs: map[string]fstest.MapFS{"dist": dir}}, "deploy", "web", "--site", "dist")
	if res.code != 2 || !strings.Contains(res.stderr, "the most a site may be") && !strings.Contains(res.stderr, "more than the 50 MB") {
		t.Errorf("a big folder = %d %q", res.code, res.stderr)
	}
	if len(f.Requests()) != 0 {
		t.Errorf("an oversized folder made requests: %v", f.Requests())
	}
}

func TestDeploySiteUsageErrors(t *testing.T) {
	files := map[string]string{"page.html": "x", "notes.txt": "x"}
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"with --image":         {[]string{"--site", "page.html", "--image", "a:1"}, "can't be used together"},
		"with --compose":       {[]string{"--site", "page.html", "--compose", "c.yaml"}, "can't be used together"},
		"single-page alone":    {[]string{"--image", "a:1", "--single-page"}, "go with --site"},
		"destination alone":    {[]string{"--image", "a:1", "--destination", "main"}, "go with --site"},
		"domain alone":         {[]string{"--image", "a:1", "--domain", "www.example.com"}, "go with --site"},
		"a bad domain":         {[]string{"--site", "page.html", "--domain", "not a host"}, "not a host name"},
		"a bad destination":    {[]string{"--site", "page.html", "--destination", "Off Site"}, "not a destination"},
		"an unknown extension": {[]string{"--site", "notes.txt"}, "--site takes a .html"},
		"a missing file":       {[]string{"--site", "missing.html"}, "no such file"},
	} {
		t.Run(name, func(t *testing.T) {
			f := siteFake(t)
			res := run(t, f, setup{files: files}, append([]string{"deploy", "web"}, tt.args...)...)
			if res.code != 2 || !strings.Contains(res.stderr, tt.want) {
				t.Errorf("= %d %q, want a usage error with %q", res.code, res.stderr, tt.want)
			}
			if len(f.Requests()) != 0 {
				t.Errorf("made requests: %v", f.Requests())
			}
		})
	}
}

func TestDeploySiteRefusedByTheAPI(t *testing.T) {
	f := siteFake(t)
	f.Reply("PUT /v1/apps/web/site", 422, `{"error":{"code":"site_refused","message":"\"../x\" climbs out of the site's folder.","field":"site"}}`)
	res := run(t, f, setup{files: map[string]string{"s.zip": "x"}}, "deploy", "web", "--site", "s.zip")
	if res.code != 1 || !strings.Contains(res.stderr, "site_refused") || !strings.Contains(res.stderr, "climbs out") ||
		!strings.Contains(res.stderr, "(field site)") {
		t.Errorf("= %d %q", res.code, res.stderr)
	}
}

func TestDeploySiteWaitAndJSON(t *testing.T) {
	f := siteFake(t)
	f.Reply("GET /v1/apps/web/deployments/d9", 200, deploymentJSON("d9", "web", "healthy", siteExtra))
	res := run(t, f, setup{files: map[string]string{"p.html": "x"}}, "deploy", "web", "--site", "p.html", "--wait")
	if res.code != 0 || !strings.Contains(res.stdout, "healthy") {
		t.Errorf("--wait = %d %q %q", res.code, res.stdout, res.stderr)
	}
	res = run(t, f, setup{files: map[string]string{"p.html": "x"}}, "deploy", "web", "--site", "p.html", "--json")
	if res.code != 0 || !strings.Contains(res.stdout, `"site":{`) {
		t.Errorf("--json = %d %q", res.code, res.stdout)
	}
}

func TestSiteContentType(t *testing.T) {
	for name, want := range map[string]string{"a.html": "text/html", "A.HTML": "text/html", "a.htm": "text/html", "a.zip": "application/zip",
		"a.tar.gz": "application/gzip", "a.tgz": "application/gzip", "a.TGZ": "application/gzip"} {
		if got, ok := siteContentType(name); !ok || got != want {
			t.Errorf("siteContentType(%q) = %q, %v", name, got, ok)
		}
	}
	for _, name := range []string{"a.gz", "a.tar", "a", "a.html.txt", "a.7z"} {
		if _, ok := siteContentType(name); ok {
			t.Errorf("siteContentType(%q) was accepted", name)
		}
	}
}

func TestPackSiteIsInWalkOrder(t *testing.T) {
	packed, err := packSite(fstest.MapFS{"b.html": {Data: []byte("b")}, "a/z.js": {Data: []byte("z")}, "a/a.js": {Data: []byte("a")}})
	if err != nil {
		t.Fatal(err)
	}
	gz, _ := gzip.NewReader(bytes.NewReader(packed))
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	if want := []string{"a/a.js", "a/z.js", "b.html"}; !slices.Equal(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
}
