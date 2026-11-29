package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

func TestImagesByService(t *testing.T) {
	two := []string{"web", "worker"}
	tests := []struct {
		name    string
		values  []string
		want    map[string]string
		wantErr string
	}{
		{"named", []string{"web=ghcr.io/o/web:2"}, map[string]string{"web": "ghcr.io/o/web:2"}, ""},
		{"two named", []string{"web=a:2", "worker=b:2"}, map[string]string{"web": "a:2", "worker": "b:2"}, ""},
		{"unnamed", []string{"ghcr.io/o/web:2"}, map[string]string{"": "ghcr.io/o/web:2"}, ""},
		{"a name before = that is no service", []string{"db=a:1"}, nil, `the app has no service "db"; its services are: web, worker`},
		{"a service name before = wins", []string{"web=x=y"}, map[string]string{"web": "x=y"}, ""},
		{"same service twice", []string{"web=a", "web=b"}, nil, "two images for service web"},
		{"two unnamed", []string{"a:1", "b:1"}, nil, "two images without a service name"},
		{"unnamed with named", []string{"a:1", "worker=b:1"}, nil, "can't be given with others"},
		{"image with a space", []string{"web=a b"}, nil, "not an image reference"},
		{"empty image", []string{"web="}, nil, "not an image reference"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := imagesByService(tt.values, two)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}

func lastBody(t *testing.T, f *apitest.Fake, path string) map[string]any {
	t.Helper()
	reqs := requestsTo(f, "POST", path)
	if len(reqs) == 0 {
		t.Fatalf("no POST %s", path)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(reqs[len(reqs)-1].Body), &v); err != nil {
		t.Fatalf("body %q: %v", reqs[len(reqs)-1].Body, err)
	}
	return v
}

func imageOf(def map[string]any, service string) string {
	for _, s := range def["services"].([]any) {
		m := s.(map[string]any)
		if m["name"] == service {
			return m["image"].(string)
		}
	}
	return ""
}

func TestDeployImage(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordTwo)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d9", "web", "pending", `,"warnings":[{"field":"services[0].image","message":"a\nwarning"}]`))

	res := run(t, f, setup{}, "deploy", "web", "--image", "web=ghcr.io/o/web:2")
	if res.code != 0 || res.stdout != "deployment d9 of web: pending\nwarning: services[0].image: a warning\n" {
		t.Errorf("deploy = %d %q %q", res.code, res.stdout, res.stderr)
	}
	post := requestsTo(f, "POST", "/v1/apps/web/deployments")[0]
	if got := post.Header.Get("If-Match"); got != `"`+revision+`"` {
		t.Errorf("If-Match = %s, want the quoted revision", got)
	}
	def := lastBody(t, f, "/v1/apps/web/deployments")
	if imageOf(def, "web") != "ghcr.io/o/web:2" || imageOf(def, "worker") != "ghcr.io/o/worker:1" {
		t.Errorf("images = %v", def["services"])
	}
	if _, ok := def["futureField"]; !ok {
		t.Error("a member of the app the binary doesn't know was dropped")
	}

	// --json is the answer as it came.
	res = run(t, f, setup{}, "deploy", "web", "--json", "--image", "worker=ghcr.io/o/worker:2")
	if !strings.HasPrefix(res.stdout, `{"id":"d9"`) || strings.Count(res.stdout, "\n") != 1 {
		t.Errorf("--json = %q", res.stdout)
	}

	// Flags may come after the app, and several images in one deploy.
	run(t, f, setup{}, "deploy", "web", "--image=web=a:3", "--image", "worker=b:3")
	def = lastBody(t, f, "/v1/apps/web/deployments")
	if imageOf(def, "web") != "a:3" || imageOf(def, "worker") != "b:3" {
		t.Errorf("two images in one deploy = %v", def["services"])
	}
}

func TestDeployImageOneService(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordOne)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d9", "web", "pending", ""))

	if res := run(t, f, setup{}, "deploy", "web", "--image", "ghcr.io/o/web:2"); res.code != 0 {
		t.Fatalf("code = %d: %s", res.code, res.stderr)
	}
	if got := imageOf(lastBody(t, f, "/v1/apps/web/deployments"), "web"); got != "ghcr.io/o/web:2" {
		t.Errorf("image = %q", got)
	}
}

func TestDeployImageMistakes(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordTwo)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d9", "web", "pending", ""))

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"an unknown service", []string{"deploy", "web", "--image", "db=a:1"}, `the app has no service "db"`},
		{"no name with two services", []string{"deploy", "web", "--image", "a:1"}, "has 2 services (web, worker)"},
		{"no app", []string{"deploy", "--image", "a:1"}, "missing argument"},
		{"a bad app ID", []string{"deploy", "Web App", "--image", "a:1"}, "not an app ID"},
		{"nothing to deploy", []string{"deploy", "web"}, "--image, --compose or --site"},
		{"both", []string{"deploy", "web", "--image", "a:1", "--compose", "c.yaml"}, "can't be used together"},
		{"overlay without compose", []string{"deploy", "web", "--image", "a:1", "--overlay", "o.json"}, "go with --compose"},
		{"bad timeout", []string{"deploy", "web", "--image", "a:1", "--timeout", "0s"}, "--timeout must be longer than zero"},
		{"an unknown flag", []string{"deploy", "web", "--token", "x"}, "flag provided but not defined"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := run(t, f, setup{}, tt.args...)
			if res.code != 2 || !strings.Contains(res.stderr, tt.want) || res.stdout != "" {
				t.Errorf("code %d stdout %q stderr %q, want 2 and %q", res.code, res.stdout, res.stderr, tt.want)
			}
		})
	}
	if n := len(requestsTo(f, "POST", "/v1/apps/web/deployments")); n != 0 {
		t.Errorf("a refused command line still deployed %d times", n)
	}
}

// A 412 means somebody changed the app between the read and the deploy: read again and try once more, and no more.
func TestDeployImageRetriesOnce(t *testing.T) {
	f := apitest.NewFake(t)
	var gets, posts counter
	f.On("GET /v1/apps/web", gets.handler(200, recordTwo))
	f.On("POST /v1/apps/web/deployments", posts.handler(412, errorJSON("app_changed", "the app changed")))

	res := run(t, f, setup{}, "deploy", "web", "--image", "web=a:2")
	if res.code != 1 || !strings.Contains(res.stderr, "app_changed") || gets.n.Load() != 2 || posts.n.Load() != 2 {
		t.Errorf("two 412s: code %d, %d reads, %d deploys, stderr %q", res.code, gets.n.Load(), posts.n.Load(), res.stderr)
	}

	// One 412, then it works.
	f = apitest.NewFake(t)
	var gets2, posts2 counter
	f.On("GET /v1/apps/web", gets2.handler(200, recordTwo))
	f.On("POST /v1/apps/web/deployments", func(w http.ResponseWriter, r *http.Request) {
		if posts2.n.Add(1) == 1 {
			w.WriteHeader(412)
			io.WriteString(w, errorJSON("app_changed", "the app changed"))
			return
		}
		w.WriteHeader(202)
		io.WriteString(w, deploymentJSON("d9", "web", "pending", ""))
	})
	res = run(t, f, setup{}, "deploy", "web", "--image", "web=a:2")
	if res.code != 0 || gets2.n.Load() != 2 || posts2.n.Load() != 2 {
		t.Errorf("one 412: code %d, %d reads, %d deploys, stderr %q", res.code, gets2.n.Load(), posts2.n.Load(), res.stderr)
	}
}

func TestDeployCompose(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("POST /v1/apps/web/compose", 202, deploymentJSON("d9", "web", "pending", ""))
	file := "# my file\nservices:\n  web:\n    image: traefik/whoami\n"
	overlay := `{"web":{"domains":[{"host":"web.example.com"}]}}`

	res := run(t, f, setup{files: map[string]string{"c.yaml": file, "o.json": overlay}},
		"deploy", "web", "--compose", "c.yaml", "--overlay", "o.json", "--name", "The web")
	if res.code != 0 || res.stdout != "deployment d9 of web: pending\n" {
		t.Fatalf("deploy = %d %q %q", res.code, res.stdout, res.stderr)
	}
	body := lastBody(t, f, "/v1/apps/web/compose")
	want := map[string]any{"compose": file, "name": "The web", "services": map[string]any{"web": map[string]any{"domains": []any{map[string]any{"host": "web.example.com"}}}}}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("body = %v\nwant %v", body, want)
	}
	if got := requestsTo(f, "POST", "/v1/apps/web/compose")[0].Header.Get("If-Match"); got != "" {
		t.Errorf("a Compose deploy sent If-Match %q", got)
	}

	// The file from standard input, no overlay and no name.
	res = run(t, f, setup{stdin: file}, "deploy", "web", "--compose", "-")
	body = lastBody(t, f, "/v1/apps/web/compose")
	if res.code != 0 || !reflect.DeepEqual(body, map[string]any{"compose": file}) {
		t.Errorf("stdin deploy = %d, body %v", res.code, body)
	}
}

func TestDeployComposeMistakes(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("POST /v1/apps/web/compose", 400, errorJSON("invalid_field", "services.web.build is not supported"))

	res := run(t, f, setup{files: map[string]string{"c.yaml": "x", "o.json": `["not", "an object"]`, "big.yaml": strings.Repeat("a", 524289)}},
		"deploy", "web", "--compose", "c.yaml", "--overlay", "o.json")
	if res.code != 2 || !strings.Contains(res.stderr, "must be a JSON object") {
		t.Errorf("overlay not an object = %d %q", res.code, res.stderr)
	}
	res = run(t, f, setup{}, "deploy", "web", "--compose", "missing.yaml")
	if res.code != 2 || !strings.Contains(res.stderr, "missing.yaml: no such file") {
		t.Errorf("missing file = %d %q", res.code, res.stderr)
	}
	res = run(t, f, setup{files: map[string]string{"big.yaml": strings.Repeat("a", 524289)}}, "deploy", "web", "--compose", "big.yaml")
	if res.code != 2 || !strings.Contains(res.stderr, "larger than 512 KiB") {
		t.Errorf("big file = %d %q", res.code, res.stderr)
	}
	// The API's refusal names the field.
	res = run(t, f, setup{files: map[string]string{"c.yaml": "x"}}, "deploy", "web", "--compose", "c.yaml")
	if res.code != 1 || !strings.Contains(res.stderr, "invalid_field") {
		t.Errorf("refusal = %d %q", res.code, res.stderr)
	}
}

func TestRedeploy(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d1", "web", "pending", ""))
	f.Reply("POST /v1/apps/web/deployments/d0/redeploy", 202, deploymentJSON("d2", "web", "pending", ""))

	res := run(t, f, setup{}, "redeploy", "web")
	if res.code != 0 || res.stdout != "deployment d1 of web: pending\n" {
		t.Errorf("redeploy = %d %q", res.code, res.stdout)
	}
	if reqs := requestsTo(f, "POST", "/v1/apps/web/deployments"); reqs[0].Body != "" {
		t.Errorf("a redeploy sent a body: %q", reqs[0].Body)
	}

	res = run(t, f, setup{}, "redeploy", "web", "--version", "d0")
	if res.code != 0 || res.stdout != "deployment d2 of web: pending\n" {
		t.Errorf("rollback = %d %q", res.code, res.stdout)
	}

	f.Reply("POST /v1/apps/web/deployments", 409, errorJSON("app_not_defined", "the app has no services yet"))
	if res := run(t, f, setup{}, "redeploy", "web"); res.code != 1 || !strings.Contains(res.stderr, "app_not_defined") {
		t.Errorf("an undefined app = %d %q", res.code, res.stderr)
	}
	if res := run(t, f, setup{}, "redeploy", "web", "--version", "a/b"); res.code != 2 {
		t.Errorf("a bad version = %d, want 2", res.code)
	}
}

const previewJSON = `{"from":"shop--staging--web","to":"web","fromEnvironment":"staging","toEnvironment":"production","fromDeployment":"d1",` +
	`"services":[],"added":[],"warnings":[],"targetRevision":"fedcba9876543210"}`

func TestPromote(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("POST /v1/apps/shop--staging--web/promote/preview", 200, previewJSON)
	f.Reply("POST /v1/apps/shop--staging--web/promote", 202, deploymentJSON("d7", "web", "pending", ""))

	res := run(t, f, setup{}, "promote", "shop--staging--web", "--to", "production")
	if res.code != 0 || res.stdout != "deployment d7 of web: pending\n" {
		t.Fatalf("promote = %d %q %q", res.code, res.stdout, res.stderr)
	}
	post := requestsTo(f, "POST", "/v1/apps/shop--staging--web/promote")[0]
	if got := post.Header.Get("If-Match"); got != `"fedcba9876543210"` {
		t.Errorf("If-Match = %s, want the preview's targetRevision, quoted", got)
	}
	if post.Body != `{"to":"production"}` {
		t.Errorf("body = %s", post.Body)
	}

	if res := run(t, f, setup{}, "promote", "shop--staging--web"); res.code != 2 || !strings.Contains(res.stderr, "--to is required") {
		t.Errorf("no --to = %d %q", res.code, res.stderr)
	}

	f.Reply("POST /v1/apps/shop--staging--web/promote", 412, errorJSON("app_changed", "the target changed"))
	res = run(t, f, setup{}, "promote", "shop--staging--web", "--to", "production")
	if res.code != 1 || !strings.Contains(res.stderr, "the target changed after the preview") || len(requestsTo(f, "POST", "/v1/apps/shop--staging--web/promote")) != 2 {
		t.Errorf("412 = %d %q", res.code, res.stderr)
	}

	f.Reply("POST /v1/apps/shop--staging--web/promote/preview", 409, errorJSON("promotion_removes_service", "the target has a service the source lacks"))
	if res := run(t, f, setup{}, "promote", "shop--staging--web", "--to", "production"); res.code != 1 || !strings.Contains(res.stderr, "promotion_removes_service") {
		t.Errorf("a refused preview = %d %q", res.code, res.stderr)
	}
}
