package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
	"github.com/cosmic-chimps/caravana/internal/app"
)

func originHeadersOf(r apitest.Recorded) map[string]string {
	out := map[string]string{}
	for _, name := range []string{app.HeaderOriginCommit, app.HeaderOriginRef, app.HeaderOriginActor, app.HeaderOriginRun, app.HeaderOriginRepository} {
		if v := r.Header.Get(name); v != "" {
			out[name] = v
		}
	}
	return out
}

func TestOriginFromEachCI(t *testing.T) {
	const sha = "0123456789ABCDEF0123456789abcdef01234567"
	const lower = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name string
		env  map[string]string
		want map[string]string
	}{
		{"none", map[string]string{}, map[string]string{}},
		{"github", map[string]string{
			"GITHUB_ACTIONS": "true", "GITHUB_SHA": sha, "GITHUB_REF_NAME": "main", "GITHUB_ACTOR": "ana",
			"GITHUB_SERVER_URL": "https://github.com", "GITHUB_REPOSITORY": "acme/shop", "GITHUB_RUN_ID": "42",
		}, map[string]string{
			app.HeaderOriginCommit: lower, app.HeaderOriginRef: "main", app.HeaderOriginActor: "ana",
			app.HeaderOriginRun: "https://github.com/acme/shop/actions/runs/42", app.HeaderOriginRepository: "acme/shop",
		}},
		{"gitlab", map[string]string{
			"GITLAB_CI": "true", "CI_COMMIT_SHA": sha, "CI_COMMIT_REF_NAME": "release", "GITLAB_USER_LOGIN": "ben",
			"CI_PIPELINE_URL": "https://gitlab.com/acme/shop/-/pipelines/7", "CI_PROJECT_PATH": "acme/shop",
		}, map[string]string{
			app.HeaderOriginCommit: lower, app.HeaderOriginRef: "release", app.HeaderOriginActor: "ben",
			app.HeaderOriginRun: "https://gitlab.com/acme/shop/-/pipelines/7", app.HeaderOriginRepository: "acme/shop",
		}},
		{"bitbucket branch, no actor", map[string]string{
			"BITBUCKET_BUILD_NUMBER": "88", "BITBUCKET_COMMIT": sha, "BITBUCKET_BRANCH": "main",
			"BITBUCKET_REPO_FULL_NAME": "acme/shop", "BITBUCKET_STEP_TRIGGERER_UUID": "{1234}",
		}, map[string]string{
			app.HeaderOriginCommit: lower, app.HeaderOriginRef: "main",
			app.HeaderOriginRun: "https://bitbucket.org/acme/shop/pipelines/results/88", app.HeaderOriginRepository: "acme/shop",
		}},
		{"bitbucket tag", map[string]string{
			"BITBUCKET_BUILD_NUMBER": "89", "BITBUCKET_COMMIT": sha, "BITBUCKET_TAG": "v1.2.0", "BITBUCKET_REPO_FULL_NAME": "acme/shop",
		}, map[string]string{
			app.HeaderOriginCommit: lower, app.HeaderOriginRef: "v1.2.0",
			app.HeaderOriginRun: "https://bitbucket.org/acme/shop/pipelines/results/89", app.HeaderOriginRepository: "acme/shop",
		}},
		{"github wins over the others", map[string]string{
			"GITHUB_ACTIONS": "true", "GITHUB_SHA": sha, "GITLAB_CI": "true", "CI_COMMIT_SHA": "ffffffffff", "BITBUCKET_BUILD_NUMBER": "1",
		}, map[string]string{app.HeaderOriginCommit: lower}},
		{"GITHUB_ACTIONS not true is not github", map[string]string{"GITHUB_ACTIONS": "false", "GITHUB_SHA": sha}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := apitest.NewFake(t)
			f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d1", "web", "pending", ""))
			res := run(t, f, setup{env: tt.env}, "redeploy", "web")
			if res.code != 0 || res.stderr != "" {
				t.Fatalf("code %d stderr %q", res.code, res.stderr)
			}
			if got := originHeadersOf(f.Requests()[0]); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("origin headers = %v\nwant %v", got, tt.want)
			}
		})
	}
}

// A CI variable the API would refuse is dropped with a line on stderr naming
// the header; the deploy goes on with the rest.
func TestBadOriginPartsAreDropped(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d1", "web", "pending", ""))
	env := map[string]string{
		"GITLAB_CI": "true", "CI_COMMIT_SHA": "not-hex", "CI_COMMIT_REF_NAME": "main", "GITLAB_USER_LOGIN": strings.Repeat("a", 101),
		"CI_PIPELINE_URL": "http://insecure.example.com/1", "CI_PROJECT_PATH": "acme/shop",
	}
	res := run(t, f, setup{env: env}, "redeploy", "web")
	if res.code != 0 {
		t.Fatalf("code = %d: %s", res.code, res.stderr)
	}
	want := map[string]string{app.HeaderOriginRef: "main", app.HeaderOriginRepository: "acme/shop"}
	if got := originHeadersOf(f.Requests()[0]); !reflect.DeepEqual(got, want) {
		t.Errorf("headers = %v, want %v", got, want)
	}
	for _, header := range []string{app.HeaderOriginCommit, app.HeaderOriginActor, app.HeaderOriginRun} {
		if !strings.Contains(res.stderr, "not sending "+header+":") {
			t.Errorf("stderr doesn't say %s was dropped:\n%s", header, res.stderr)
		}
	}
	if strings.Contains(res.stderr, "not-hex") || strings.Contains(res.stderr, "insecure") {
		t.Errorf("stderr echoes a value:\n%s", res.stderr)
	}
}

func TestNoOriginAndWhereOriginGoes(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordOne)
	f.Reply("POST /v1/apps/web/deployments", 202, deploymentJSON("d1", "web", "pending", ""))
	f.Reply("POST /v1/apps/web/compose", 202, deploymentJSON("d1", "web", "pending", ""))
	f.Reply("POST /v1/apps/web/deployments/d0/redeploy", 202, deploymentJSON("d2", "web", "pending", ""))
	f.Reply("POST /v1/apps/web/promote/preview", 200, previewJSON)
	f.Reply("POST /v1/apps/web/promote", 202, deploymentJSON("d3", "web", "pending", ""))
	env := map[string]string{"GITLAB_CI": "true", "CI_COMMIT_SHA": "abcdef1234", "CI_COMMIT_REF_NAME": "main"}
	files := map[string]string{"c.yaml": "services: {}"}

	for _, tt := range []struct {
		name   string
		path   string
		args   []string
		origin bool
	}{
		{"deploy image", "/v1/apps/web/deployments", []string{"deploy", "web", "--image", "a:1"}, true},
		{"deploy compose", "/v1/apps/web/compose", []string{"deploy", "web", "--compose", "c.yaml"}, true},
		{"redeploy", "/v1/apps/web/deployments", []string{"redeploy", "web"}, true},
		{"promote", "/v1/apps/web/promote", []string{"promote", "web", "--to", "production"}, true},
		// redeployDeployment takes no origin headers in the contract.
		{"rollback", "/v1/apps/web/deployments/d0/redeploy", []string{"redeploy", "web", "--version", "d0"}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := len(requestsTo(f, "POST", tt.path))
			if res := run(t, f, setup{env: env, files: files}, tt.args...); res.code != 0 {
				t.Fatalf("code %d: %s", res.code, res.stderr)
			}
			if res := run(t, f, setup{env: env, files: files}, append(tt.args, "--no-origin")...); res.code != 0 {
				t.Fatalf("--no-origin: code %d: %s", res.code, res.stderr)
			}
			reqs := requestsTo(f, "POST", tt.path)[before:]
			if got := len(originHeadersOf(reqs[0])) > 0; got != tt.origin {
				t.Errorf("origin sent = %v, want %v", got, tt.origin)
			}
			if got := originHeadersOf(reqs[1]); len(got) != 0 {
				t.Errorf("--no-origin sent %v", got)
			}
		})
	}
}
