package cli

import (
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

// TestImports: the commands are an API client only (constitution V). They may
// not import the service, the store, the deploy engine, the translator or
// anything of Nomad's. The Caravana packages they may use are the shared API
// client and internal/app (for the origin of a deploy).
func TestImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	const module = "github.com/cosmic-chimps/caravana/"
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(path, "nomad") {
				t.Errorf("%s imports %s: Nomad is reached through the API only", name, path)
			}
			if rest, ok := strings.CutPrefix(path, module); ok && rest != "internal/app" && rest != "internal/apiclient" {
				t.Errorf("%s imports %s: this package is an API client only", name, path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no source files to check")
	}
}

// TestTokenNeverAppears: against an API that does its worst (it echoes the
// Authorization header in its answers, errors, deployment reasons and log
// lines), no command prints the token, and it is in no URL.
func TestTokenNeverAppears(t *testing.T) {
	f := apitest.NewFake(t)
	echo := func(status int, format string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, strings.ReplaceAll(format, "AUTH", r.Header.Get("Authorization")))
		}
	}
	f.On("GET /v1/apps", echo(422, `{"error":{"code":"invalid_field","message":"AUTH","field":"x"}}`))
	f.On("GET /v1/apps/web", echo(502, `<html>AUTH</html>`))
	f.On("GET /v1/apps/old", echo(401, `{"error":{"code":"unauthorized","message":"AUTH"}}`))
	f.On("GET /v1/attention", echo(200, `{"items":[{"kind":"deploy_failed","appId":"web","at":"2026-11-02T10:00:00Z","detail":"AUTH"}]}`))
	f.On("GET /v1/apps/web/deployments/d1", echo(200, `{"id":"d1","appId":"web","status":"failed","error":"AUTH"}`))
	f.On("GET /v1/apps/web/deployments/d2", echo(200, `{"id":"d2","appId":"web","status":"running","warnings":[{"field":"AUTH","message":"AUTH"}]}`))
	f.On("GET /v1/apps/web/logs", echo(200, `{"lines":[{"copy":"c","service":"web","stream":"stdout","text":"the app printed AUTH"}]}`))
	f.On("POST /v1/apps/web/deployments", echo(202, `{"id":"d2","appId":"web","status":"pending","warnings":[{"field":"AUTH","message":"AUTH"}]}`))

	var seen strings.Builder
	for _, args := range [][]string{
		{"apps"}, {"app", "web"}, {"app", "old"}, {"status"}, {"wait", "web", "d1"}, {"logs", "web"}, {"redeploy", "web"},
		{"wait", "web", "d2", "--timeout", "10ms"}, {"app", "Bad ID"},
	} {
		res := run(t, f, setup{}, args...) // run itself fails when stdout or stderr holds the token
		seen.WriteString(res.stdout + res.stderr)
	}
	if !strings.Contains(seen.String(), "[redacted]") {
		t.Error("the echoed token was never replaced: the test did not exercise the redaction")
	}
	for _, r := range f.Requests() {
		if strings.Contains(r.Path+"?"+r.Query, apitest.Token) {
			t.Errorf("the token is in a URL: %s", r.Path)
		}
	}
}

// TestHelpAndUsage: -h prints the usage on stdout and exits 0 without any
// setting; a mistake prints it on stderr and exits 2, and the API is not called.
func TestHelpAndUsage(t *testing.T) {
	f := apitest.NewFake(t)
	for _, name := range Commands() {
		for _, flagName := range []string{"-h", "--help"} {
			var stdout, stderr strings.Builder
			code := Run(t.Context(), []string{name, flagName}, Env{Stdout: &stdout, Stderr: &stderr})
			if code != 0 || !strings.HasPrefix(stdout.String(), "usage: caravana "+name) || stderr.String() != "" {
				t.Errorf("%s %s = %d stdout %q stderr %q", name, flagName, code, stdout.String(), stderr.String())
			}
		}
	}
	// A flag after the positional arguments is still a flag, and a bad one is a usage error.
	res := run(t, f, setup{}, "app", "web", "--bogus")
	if res.code != 2 || !strings.Contains(res.stderr, "flag provided but not defined") || !strings.Contains(res.stderr, "usage: caravana app") {
		t.Errorf("a bad flag = %d %q", res.code, res.stderr)
	}
	if res := run(t, f, setup{}, "apps", "extra"); res.code != 2 || !strings.Contains(res.stderr, `unexpected argument "extra"`) {
		t.Errorf("extra argument = %d %q", res.code, res.stderr)
	}
	if res := run(t, f, setup{}, "nope"); res.code != 2 {
		t.Errorf("an unknown command = %d", res.code)
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("%d API calls for mistakes", n)
	}
}

// TestSettings: a missing or wrong setting is a usage error before any call,
// and the values are never echoed.
func TestSettings(t *testing.T) {
	f := apitest.NewFake(t)
	for _, tt := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no address", map[string]string{"CARAVANA_URL": ""}, "CARAVANA_URL is required"},
		{"http to a remote host", map[string]string{"CARAVANA_URL": "http://caravana.example.com"}, "token would travel in clear"},
		{"no token", map[string]string{"CARAVANA_TOKEN": ""}, "CARAVANA_TOKEN or CARAVANA_TOKEN_FILE is required"},
		{"both", map[string]string{"CARAVANA_TOKEN_FILE": "/tok"}, "only one of"},
		{"a bad token", map[string]string{"CARAVANA_TOKEN": "cvat_a b"}, "characters or a length"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, f, setup{env: tt.env}, "apps")
			if res.code != 2 || !strings.Contains(res.stderr, tt.want) || res.stdout != "" {
				t.Errorf("code %d stdout %q stderr %q, want 2 and %q", res.code, res.stdout, res.stderr, tt.want)
			}
		})
	}
	if n := len(f.Requests()); n != 0 {
		t.Errorf("%d API calls with wrong settings", n)
	}

	// The token may come from a file.
	f.Reply("GET /v1/apps", 200, `{"apps":[]}`)
	res := run(t, f, setup{env: map[string]string{"CARAVANA_TOKEN": "", "CARAVANA_TOKEN_FILE": "/run/tok"}, files: map[string]string{"/run/tok": apitest.Token + "\n"}}, "apps")
	if res.code != 0 {
		t.Fatalf("token file: %d %s", res.code, res.stderr)
	}
	if got := f.Requests()[0].Header.Get("Authorization"); got != "Bearer "+apitest.Token {
		t.Errorf("Authorization = %q", got)
	}
}
