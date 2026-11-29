package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

// TestRequestsAreInTheContract runs every command (and its options) and checks
// each request it makes against api/openapi.yaml: the operation exists, every
// query parameter and header it sends is declared, and a body matches the
// operation's schema.
func TestRequestsAreInTheContract(t *testing.T) {
	contract := apitest.LoadContract(t)

	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps", 200, appsJSON)
	// recordTwo has a member the contract lacks, to show unknown members are kept; the contract only takes real ones.
	f.Reply("GET /v1/apps/web", 200, strings.Replace(recordTwo, `"futureField":{"x":1},`, "", 1))
	f.Reply("GET /v1/attention", 200, `{"items":[],"copiesUnknown":false,"disksUnknown":false,"osUnknown":false}`)
	f.Reply("GET /v1/apps/web/deployments", 200, `{"deployments":[`+deploymentJSON("d1", "web", "healthy", "")+`]}`)
	f.Reply("GET /v1/apps/web/deployments/d1", 200, deploymentJSON("d1", "web", "healthy", ""))
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d1", "web", "healthy", ""))
	f.Reply("POST /v1/apps/web/compose", 202, deploymentJSON("d1", "web", "healthy", ""))
	f.Reply("PUT /v1/apps/web/site", 202, deploymentJSON("d1", "web", "healthy", siteExtra))
	f.Reply("GET /v1/apps/newsite", 404, errorJSON("not_found", "app not found"))
	f.Reply("PUT /v1/apps/newsite/site", 202, deploymentJSON("d1", "newsite", "healthy", siteExtra))
	f.Reply("POST /v1/apps/web/deployments/d1/redeploy", 202, deploymentJSON("d1", "web", "healthy", ""))
	f.Reply("POST /v1/apps/web/promote/preview", 200, previewJSON)
	f.Reply("POST /v1/apps/web/promote", 202, deploymentJSON("d1", "web", "healthy", ""))
	f.On("GET /v1/apps/web/logs", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("follow") == "true" {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: ended\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, logsJSON)
	})

	env := map[string]string{
		"GITHUB_ACTIONS": "true", "GITHUB_SHA": "0123456789abcdef", "GITHUB_REF_NAME": "main", "GITHUB_ACTOR": "ana",
		"GITHUB_SERVER_URL": "https://github.com", "GITHUB_REPOSITORY": "acme/shop", "GITHUB_RUN_ID": "42",
	}
	files := map[string]string{
		"c.yaml": "services:\n  web:\n    image: traefik/whoami\n",
		"o.json": `{"web":{"domains":[{"host":"web.example.com"}],"health":{"path":"/up"}}}`,
		"p.html": "<h1>x</h1>", "s.zip": "PK", "s.tgz": "x",
	}
	dirs := map[string]fstest.MapFS{"dist": {"index.html": {Data: []byte("x")}, "a/b.css": {Data: []byte("y")}}}
	commands := [][]string{
		{"apps"}, {"apps", "--project", "shop", "--environment", "staging"},
		{"app", "web"}, {"status"},
		{"deploy", "web", "--image", "web=ghcr.io/o/web:2", "--image", "worker=ghcr.io/o/worker:2"},
		{"deploy", "web", "--image", "web=ghcr.io/o/web:2", "--wait"},
		{"deploy", "web", "--compose", "c.yaml"},
		{"deploy", "web", "--compose", "c.yaml", "--overlay", "o.json", "--name", "Web", "--wait"},
		{"deploy", "web", "--site", "p.html"}, {"deploy", "web", "--site", "s.zip", "--single-page"},
		{"deploy", "web", "--site", "s.tgz", "--single-page=false", "--destination", "offsite", "--wait"},
		{"deploy", "web", "--site", "dist"}, {"deploy", "newsite", "--site", "p.html"},
		{"redeploy", "web"}, {"redeploy", "web", "--version", "d1"}, {"redeploy", "web", "--wait"},
		{"wait", "web"}, {"wait", "web", "d1"},
		{"logs", "web"}, {"logs", "web", "--lines", "20", "--copy", "c1", "--stream", "stdout"},
		{"logs", "web", "--follow", "--lines", "20", "--copy", "c1", "--stream", "both"},
		{"promote", "web", "--to", "production"}, {"promote", "web", "--to", "production", "--wait"},
	}
	for _, args := range commands {
		if res := run(t, f, setup{env: env, files: files, dirs: dirs}, args...); res.code != 0 {
			t.Fatalf("%v = %d: %s", args, res.code, res.stderr)
		}
	}
	contract.CheckRequests(t, f.Requests())

	// Every operation of the contract the commands used is one apiclient lists.
	known := map[string]bool{}
	for _, op := range apiclient.AllOperations {
		known[op.Method+" "+op.Path] = true
	}
	for _, r := range f.Requests() {
		template, _ := contract.Find(r.Method, r.Path)
		if !known[r.Method+" "+template] {
			t.Errorf("%s %s is not in apiclient.AllOperations", r.Method, template)
		}
	}
}

// The check above must be able to fail: a body that isn't an App, and a header
// the operation doesn't declare, are caught.
func TestContractCheckIsNotVacuous(t *testing.T) {
	contract := apitest.LoadContract(t)
	_, op := contract.Find("POST", "/v1/apps/web/deployments")
	if op == nil {
		t.Fatal("deployApp not found")
	}
	if contract.Declares("/v1/apps/{id}/deployments", op, "header", "X-Not-A-Header") {
		t.Error("an undeclared header was declared")
	}
	if !contract.Declares("/v1/apps/{id}/deployments", op, "header", "If-Match") {
		t.Error("If-Match is not declared on deployApp")
	}
	if err := op.RequestBody.Value.Content.Get("application/json").Schema.Value.VisitJSON(map[string]any{"id": "web"}); err == nil {
		t.Error("an app with no services was accepted by the schema")
	}
}
