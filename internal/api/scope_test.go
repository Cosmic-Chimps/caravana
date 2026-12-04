package api

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// allowedForDeployTokens is the contract's table (specs/020-deploy-from-ci/
// contracts/api.md): the only routes a deploy token may use. It is written out
// here on purpose, apart from scopeRules, so that allowing one more route takes
// two edits and a reviewer sees both.
var allowedForDeployTokens = []string{
	"GET /v1/apps/{id}",                                                 // getApp
	"GET /v1/apps/{id}/compose",                                         // getCompose
	"GET /v1/apps/{id}/deployments",                                     // listDeployments
	"GET /v1/apps/{id}/deployments/{deploymentId}",                      // getDeployment
	"POST /v1/apps/{id}/deployments",                                    // deployApp
	"POST /v1/apps/{id}/compose",                                        // deployCompose
	"PUT /v1/apps/{id}/site",                                            // deploySite (feature 064)
	"POST /v1/apps/{id}/promote/preview",                                // previewPromotion
	"POST /v1/apps/{id}/promote",                                        // promoteApp
	"POST /v1/apps/{id}/secrets/refresh",                                // refreshSecrets (feature 037)
	"POST /v1/apps/{id}/image-updates",                                  // updateImages (feature 066)
	"POST /v1/apps",                                                     // createApp
	"POST /v1/projects/{project}/environments/{environment}/apps",       // createEnvironmentApp
	"GET /v1/projects/{project}/environments/{environment}/apps/{name}", // getEnvironmentApp
	// The listings (feature 068): they name a project, not an app, see TestScopedTokenListing.
	"GET /v1/apps", // listApps
	"GET /v1/projects/{project}/environments/{environment}/apps", // listEnvironmentApps
	// Previews (feature 049), each narrower than "its own app": see TestScopedTokenPreviewRoutes.
	"POST /v1/projects/{project}/environments",                 // createEnvironment, a preview name in the token's project
	"DELETE /v1/projects/{project}/environments/{environment}", // deleteEnvironment, a preview of the token's project
	"DELETE /v1/apps/{id}",                                     // deleteApp, the token's own app inside a preview
}

// previewScoped are the routes of allowedForDeployTokens that are not "an app of the scope in any
// place of it": the generic walk skips them and TestScopedTokenPreviewRoutes has their shapes.
var previewScoped = []string{
	"POST /v1/projects/{project}/environments",
	"DELETE /v1/projects/{project}/environments/{environment}",
	"DELETE /v1/apps/{id}",
}

// listingRoutes name a project (and an environment), not an app: the walk skips them and
// TestScopedTokenListing has their shapes.
var listingRoutes = []string{
	"GET /v1/apps",
	"GET /v1/projects/{project}/environments/{environment}/apps",
}

// scopedToken makes a deploy token for app name in project and returns the
// Authorization header value.
func scopedToken(t *testing.T, e *testEnv, project, name string) string {
	t.Helper()
	return scopedTokenFor(t, e, service.TokenScope{Project: project, App: name})
}

// scopedTokenFor makes a deploy token with any scope and returns the Authorization header value.
func scopedTokenFor(t *testing.T, e *testEnv, sc service.TokenScope) string {
	t.Helper()
	name := strings.Join(slices.DeleteFunc([]string{sc.Project, sc.Environment, cmp.Or(sc.App, "all"), "ci"}, func(p string) bool { return p == "" }), "-")
	created, err := e.Auth.CreateScopedAPIToken(context.Background(), e.OwnerID, name, nil, &sc)
	if err != nil {
		t.Fatalf("CreateScopedAPIToken(%+v): %v", sc, err)
	}
	return "Bearer " + created.Token
}

// shopProject makes project shop with a staging environment, through the API.
func shopProject(t *testing.T, e *testEnv) {
	t.Helper()
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/projects", "application/json", `{"name": "shop"}`); status != http.StatusCreated {
		t.Fatalf("create project = %d %s", status, raw)
	}
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/projects/shop/environments", "application/json", `{"name": "staging"}`); status != http.StatusCreated {
		t.Fatalf("create environment = %d %s", status, raw)
	}
}

func TestScopeRulesAreTheContract(t *testing.T) {
	var ruled []string
	for key := range scopeRules {
		ruled = append(ruled, key)
	}
	slices.Sort(ruled)
	want := slices.Clone(allowedForDeployTokens)
	slices.Sort(want)
	if !slices.Equal(ruled, want) {
		t.Errorf("scopeRules allows\n  %s\nbut the contract's table is\n  %s", strings.Join(ruled, "\n  "), strings.Join(want, "\n  "))
	}

	routes := map[string]route{}
	for _, rt := range (&server{}).routes() {
		routes[rt.method+" "+rt.path] = rt
	}
	for _, key := range ruled {
		if rt, ok := routes[key]; !ok || rt.public {
			t.Errorf("scopeRules has %q, which is not a protected route", key)
		}
	}
}

// TestScopedTokenWalksEveryRoute tries every protected route with a deploy token, for three scopes:
// one app of shop, every app of shop, and every app of shop in staging. The routes outside the
// contract's table answer 403 token_scope whatever the request says, the ones in it answer 403 for
// a place outside the scope, and don't for a place inside it.
func TestScopedTokenWalksEveryRoute(t *testing.T) {
	type target struct {
		id, project, environment, name string
	}
	stagingWeb := target{"shop--staging--web", "shop", "staging", "web"}
	stagingOther := target{"shop--staging--other", "shop", "staging", "other"}
	productionWeb := target{"shop--production--web", "shop", "production", "web"}
	otherProject := target{"other--staging--web", "other", "staging", "web"}
	defaultWeb := target{"web", "default", "production", "web"}
	notAnID := target{"a--b", "shop", "staging", "a--b"}

	tests := []struct {
		name   string
		scope  service.TokenScope
		inside []target
		out    map[string]target
	}{
		{"one app", service.TokenScope{Project: "shop", App: "web"}, []target{stagingWeb, productionWeb}, map[string]target{
			"another name": stagingOther, "another project": otherProject, "default project": defaultWeb, "not an app ID": notAnID,
		}},
		{"every app of the project", service.TokenScope{Project: "shop"}, []target{stagingWeb, stagingOther, productionWeb}, map[string]target{
			"another project": otherProject, "default project": defaultWeb,
		}},
		{"one environment", service.TokenScope{Project: "shop", Environment: "staging"}, []target{stagingWeb, stagingOther}, map[string]target{
			"production": productionWeb, "another project": otherProject, "default project": defaultWeb,
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := newTestEnv(t, "")
			shopProject(t, e)
			auth := scopedTokenFor(t, e, tc.scope)

			fill := func(path string, tg target) string {
				r := strings.NewReplacer("{id}", tg.id, "{project}", tg.project, "{environment}", tg.environment,
					"{name}", tg.name)
				return pathParam.ReplaceAllString(r.Replace(path), "x") // any other parameter: a filler
			}
			// bodyFor is a body that names the target the way each call reads it. A promotion goes
			// to the target's own environment, so only the app and its environment are judged.
			bodyFor := func(rt route, tg target) string {
				switch rt.path {
				case "/v1/apps":
					return `{"id": "` + tg.id + `"}`
				case "/v1/projects/{project}/environments/{environment}/apps":
					return `{"appName": "` + tg.name + `"}`
				case "/v1/apps/{id}/promote", "/v1/apps/{id}/promote/preview":
					return `{"to": "` + tg.environment + `"}`
				}
				return `{}`
			}
			send := func(rt route, tg target) (int, string) {
				status, _, raw := callWith(t, auth, rt.method, e.RawURL+fill(rt.path, tg), "application/json", bodyFor(rt, tg))
				return status, string(raw)
			}
			isScopeError := func(status int, raw string) bool {
				return status == http.StatusForbidden && strings.Contains(raw, `"token_scope"`) &&
					strings.Contains(raw, tc.scope.Describe())
			}

			for _, rt := range protectedRoutes(t) {
				key := rt.method + " " + rt.path
				t.Run(key, func(t *testing.T) {
					if slices.Contains(previewScoped, key) || slices.Contains(listingRoutes, key) {
						return // their own tests: TestScopedTokenPreviewRoutes and TestScopedTokenListing
					}
					if !slices.Contains(allowedForDeployTokens, key) {
						if status, raw := send(rt, stagingWeb); !isScopeError(status, raw) {
							t.Errorf("%s with a deploy token = %d %s, want 403 token_scope", key, status, raw)
						}
						return
					}
					for _, tg := range tc.inside {
						if status, raw := send(rt, tg); status == http.StatusForbidden {
							t.Errorf("%s for %s = %d %s, want it allowed", key, tg.id, status, raw)
						}
					}
					for name, tg := range tc.out {
						if status, raw := send(rt, tg); !isScopeError(status, raw) {
							t.Errorf("%s for %s = %d %s, want 403 token_scope", key, name, status, raw)
						}
					}
				})
			}
		})
	}
}

func TestScopedTokenErrorBody(t *testing.T) {
	e := newTestEnv(t, "")
	shopProject(t, e)
	auth := scopedToken(t, e, "shop", "web")

	status, _, raw := callWith(t, auth, http.MethodGet, e.RawURL+"/v1/apps", "", "")
	body := wantError(t, "listApps with a deploy token", status, raw, http.StatusForbidden, codeTokenScope, "")
	if body.Error.Message != "this token can only deploy app web of project shop" {
		t.Errorf("message = %q", body.Error.Message)
	}
	// A request without credentials is still the one 401, before any scope.
	status, _, raw = callWith(t, "", http.MethodGet, e.RawURL+"/v1/apps", "", "")
	if status != http.StatusUnauthorized {
		t.Errorf("no credentials = %d %s, want 401", status, raw)
	}
	// A full token is not limited.
	status, _, raw = callWith(t, "Bearer "+e.Token, http.MethodGet, e.RawURL+"/v1/apps", "", "")
	if status != http.StatusOK {
		t.Errorf("full token on listApps = %d %s, want 200", status, raw)
	}
}

func TestDeployTokenWorkflow(t *testing.T) {
	e := newTestEnv(t, "")
	shopProject(t, e)

	// Created through the API, with the scope in the answer and the list.
	status, _, raw := call(t, http.MethodPost, e.URL+"/v1/tokens", "application/json",
		`{"name": "shop-web-ci", "scope": {"project": "shop", "app": "web"}}`)
	if status != http.StatusCreated {
		t.Fatalf("createToken with a scope = %d %s", status, raw)
	}
	checkSchema(t, loadContract(t), raw, "CreatedToken")
	created := decodeAs[struct {
		Token string `json:"token"`
		Scope *struct {
			Project string `json:"project"`
			App     string `json:"app"`
		} `json:"scope"`
	}](t, raw)
	if created.Scope == nil || created.Scope.Project != "shop" || created.Scope.App != "web" {
		t.Fatalf("scope in the answer = %+v", created.Scope)
	}
	auth := "Bearer " + created.Token
	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/tokens", "", "")
	if status != http.StatusOK || !strings.Contains(string(raw), `"scope":{"app":"web","project":"shop"}`) && !strings.Contains(string(raw), `"scope":{"project":"shop","app":"web"}`) {
		t.Errorf("listTokens = %d %s, want the scope shown", status, raw)
	}
	checkSchema(t, loadContract(t), raw, "TokenList")

	with := func(method, path, body string) (int, []byte) {
		status, _, raw := callWith(t, auth, method, e.RawURL+path, "application/json", body)
		return status, raw
	}
	mustBe := func(what string, status int, raw []byte, want int) {
		t.Helper()
		if status != want {
			t.Errorf("%s = %d %s, want %d", what, status, raw, want)
		}
	}

	// It creates its app without deploying, in an environment of its project,
	// reads it, and deploys it (staging, then production by promotion).
	status, raw = with(http.MethodPost, "/v1/projects/shop/environments/staging/apps?deploy=false", shopBody("web"))
	mustBe("createEnvironmentApp", status, raw, http.StatusCreated)
	status, raw = with(http.MethodGet, "/v1/projects/shop/environments/staging/apps/web", "")
	mustBe("getEnvironmentApp", status, raw, http.StatusOK)
	status, raw = with(http.MethodGet, "/v1/apps/shop--staging--web", "")
	mustBe("getApp", status, raw, http.StatusOK)
	status, raw = with(http.MethodPost, "/v1/apps/shop--staging--web/deployments", webApp("staging"))
	mustBe("deployApp", status, raw, http.StatusAccepted)
	d := decodeAs[deployment](t, raw)
	waitHealthy(t, e, "shop--staging--web", d.ID)
	status, raw = with(http.MethodGet, "/v1/apps/shop--staging--web/deployments", "")
	mustBe("listDeployments", status, raw, http.StatusOK)
	status, raw = with(http.MethodGet, "/v1/apps/shop--staging--web/deployments/"+d.ID, "")
	mustBe("getDeployment", status, raw, http.StatusOK)

	// Production: created by the full token (the promotion needs the target to
	// exist), then promoted with the deploy token.
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/projects/shop/environments/production/apps?deploy=false", "application/json", shopBody("web")); status != http.StatusCreated {
		t.Fatalf("create production web = %d %s", status, raw)
	}
	status, raw = with(http.MethodPost, "/v1/apps/shop--staging--web/promote/preview", `{"to": "production"}`)
	mustBe("previewPromotion", status, raw, http.StatusOK)
	status, raw = with(http.MethodPost, "/v1/apps/shop--staging--web/promote", `{"to": "production"}`)
	mustBe("promoteApp", status, raw, http.StatusAccepted)
	p := decodeAs[deployment](t, raw)
	waitHealthy(t, e, "shop--production--web", p.ID)

	// Never anything else.
	for _, c := range []struct{ method, path string }{
		{http.MethodGet, "/v1/apps"},
		{http.MethodGet, "/v1/tokens"},
		{http.MethodPost, "/v1/tokens"},
		{http.MethodGet, "/v1/apps/shop--staging--other"},
		{http.MethodGet, "/v1/apps/web"},
		{http.MethodDelete, "/v1/apps/shop--staging--web"},
		{http.MethodPost, "/v1/apps/shop--staging--web/stop"},
		{http.MethodPost, "/v1/apps/shop--staging--web/webhook"},
		{http.MethodGet, "/v1/projects"},
		{http.MethodPut, "/v1/registries/ghcr.io"},
	} {
		status, raw = with(c.method, c.path, `{"name": "x"}`)
		mustBe(c.method+" "+c.path, status, raw, http.StatusForbidden)
	}
}

// TestDeployTokenCreateAppReadsTheBody checks createApp is held to the body's
// id, and that the handler still gets the whole body after the middleware
// looked at it.
func TestDeployTokenCreateAppReadsTheBody(t *testing.T) {
	e := newTestEnv(t, "")
	auth := scopedToken(t, e, "default", "whoami")
	send := func(body string) (int, []byte) {
		status, _, raw := callWith(t, auth, http.MethodPost, e.RawURL+"/v1/apps", "application/json", body)
		return status, raw
	}

	status, raw := send(strings.Replace(whoamiBody, "{", `{"id": "whoami",`, 1))
	if status != http.StatusAccepted {
		t.Fatalf("createApp for the token's app = %d %s, want 202 (the handler must see the body)", status, raw)
	}
	for name, body := range map[string]string{
		"another app":       strings.Replace(whoamiBody, "{", `{"id": "other",`, 1),
		"no id":             whoamiBody,
		"not JSON":          `not json`,
		"a duplicated id":   `{"id": "whoami", "id": "other"}`,
		"id of another env": strings.Replace(whoamiBody, "{", `{"id": "shop--staging--whoami",`, 1),
	} {
		status, raw := send(body)
		if status != http.StatusForbidden || !strings.Contains(string(raw), codeTokenScope) {
			t.Errorf("createApp (%s) = %d %s, want 403 token_scope", name, status, raw)
		}
	}
}

func TestCreateTokenScopeErrors(t *testing.T) {
	e := newTestEnv(t, "")
	shopProject(t, e)
	tests := []struct {
		name, body, code, field string
		status                  int
	}{
		{"unknown project", `{"name": "a", "scope": {"project": "nope", "app": "web"}}`, codeInvalidField, "scope.project", 400},
		{"project not a name", `{"name": "a", "scope": {"project": "Shop", "app": "web"}}`, codeInvalidField, "scope.project", 400},
		{"app not a name", `{"name": "a", "scope": {"project": "shop", "app": "web--x"}}`, codeInvalidField, "scope.app", 400},
		{"environment not a name", `{"name": "a", "scope": {"project": "shop", "environment": "Staging"}}`, codeInvalidField, "scope.environment", 400},
		{"unknown environment", `{"name": "a", "scope": {"project": "shop", "environment": "qa"}}`, codeInvalidField, "scope.environment", 400},
		{"a preview environment", `{"name": "a", "scope": {"project": "shop", "environment": "pr-3"}}`, codeInvalidField, "scope.environment", 400},
		{"unknown scope field", `{"name": "a", "scope": {"project": "shop", "app": "web", "x": 1}}`, codeUnknownField, "scope.x", 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, _, raw := call(t, http.MethodPost, e.URL+"/v1/tokens", "application/json", tt.body)
			wantError(t, tt.name, status, raw, tt.status, tt.code, tt.field)
		})
	}
	// The app and the environment are optional: a project alone is a token for every app of it.
	for name, body := range map[string]string{
		"project only":        `{"name": "p", "scope": {"project": "shop"}}`,
		"project and staging": `{"name": "s", "scope": {"project": "shop", "environment": "staging"}}`,
	} {
		status, _, raw := call(t, http.MethodPost, e.URL+"/v1/tokens", "application/json", body)
		if status != http.StatusCreated {
			t.Errorf("%s = %d %s, want 201", name, status, raw)
			continue
		}
		checkSchema(t, loadContract(t), raw, "CreatedToken")
	}
	// The app need not exist, and a null scope is a full token.
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/tokens", "application/json", `{"name": "ok", "scope": {"project": "shop", "app": "later"}}`); status != http.StatusCreated {
		t.Errorf("a scope for an app that doesn't exist yet = %d %s, want 201", status, raw)
	}
	status, _, raw := call(t, http.MethodPost, e.URL+"/v1/tokens", "application/json", `{"name": "full", "scope": null}`)
	if status != http.StatusCreated || strings.Contains(string(raw), `"scope"`) {
		t.Errorf("a null scope = %d %s, want a full token without a scope", status, raw)
	}
}

// TestScopedTokenPreviewRoutes is the walk's other half for the three calls a
// deploy token may make only for a preview of its own project (spec 049 D5): its
// own project's pr-<n> is allowed, everything else is 403 token_scope.
func TestScopedTokenPreviewRoutes(t *testing.T) {
	e := newTestEnv(t, "")
	shopProject(t, e)
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/projects", "application/json", `{"name": "other"}`); status != http.StatusCreated {
		t.Fatalf("create project other = %d %s", status, raw)
	}
	auth := scopedToken(t, e, "shop", "web")
	send := func(method, path, body string) (int, string) {
		status, _, raw := callWith(t, auth, method, e.RawURL+path, "application/json", body)
		return status, string(raw)
	}
	denied := func(what, method, path, body string) {
		t.Helper()
		status, raw := send(method, path, body)
		if status != http.StatusForbidden || !strings.Contains(raw, `"token_scope"`) {
			t.Errorf("%s = %d %s, want 403 token_scope", what, status, raw)
		}
	}
	allowed := func(what, method, path, body string, want int) {
		t.Helper()
		if status, raw := send(method, path, body); status != want {
			t.Errorf("%s = %d %s, want %d", what, status, raw, want)
		}
	}

	// Opening a preview: only pr-<n>, only in the token's project.
	for _, name := range []string{"qa", "staging", "pr-07", "pr-", "pr-12-old", "PR-12", ""} {
		denied("create environment "+name, http.MethodPost, "/v1/projects/shop/environments", `{"name": "`+name+`"}`)
	}
	for what, body := range map[string]string{"no name": `{}`, "not JSON": `not json`, "a duplicated name": `{"name": "pr-1", "name": "pr-2"}`} {
		denied("create environment with "+what, http.MethodPost, "/v1/projects/shop/environments", body)
	}
	denied("create pr-12 in another project", http.MethodPost, "/v1/projects/other/environments", `{"name": "pr-12"}`)
	denied("create pr-12 in Default", http.MethodPost, "/v1/projects/default/environments", `{"name": "pr-12"}`)
	allowed("create pr-12", http.MethodPost, "/v1/projects/shop/environments", `{"name": "pr-12"}`, http.StatusCreated)

	// Its own app in the preview, and the environment closes after it.
	allowed("create the app in pr-12", http.MethodPost, "/v1/projects/shop/environments/pr-12/apps?deploy=false", shopBody("web"), http.StatusCreated)
	allowed("delete the environment while it has the app", http.MethodDelete, "/v1/projects/shop/environments/pr-12", "", http.StatusConflict)
	denied("delete another app of pr-12", http.MethodDelete, "/v1/apps/shop--pr-12--other", "")
	denied("delete the app of another project", http.MethodDelete, "/v1/apps/other--pr-12--web", "")
	denied("delete Default's web", http.MethodDelete, "/v1/apps/web", "")
	denied("delete the app in staging", http.MethodDelete, "/v1/apps/shop--staging--web", "")
	denied("delete an ID that is no place", http.MethodDelete, "/v1/apps/a--b", "")
	allowed("delete its app in pr-12", http.MethodDelete, "/v1/apps/shop--pr-12--web", "", http.StatusNoContent)

	// Closing the environment: preview names of its own project only.
	denied("delete staging", http.MethodDelete, "/v1/projects/shop/environments/staging", "")
	denied("delete production", http.MethodDelete, "/v1/projects/shop/environments/production", "")
	denied("delete pr-07", http.MethodDelete, "/v1/projects/shop/environments/pr-07", "")
	denied("delete another project's pr-12", http.MethodDelete, "/v1/projects/other/environments/pr-12", "")
	allowed("delete pr-12", http.MethodDelete, "/v1/projects/shop/environments/pr-12", "", http.StatusNoContent)

	// What stays the owner's.
	denied("getPreviews", http.MethodGet, "/v1/projects/shop/previews", "")
	denied("putPreviewSettings", http.MethodPut, "/v1/projects/shop/previews/settings", `{"limit": 20}`)
	denied("closePreview", http.MethodDelete, "/v1/projects/shop/previews/pr-12", "")
}

// withToken sends one request with a deploy token and returns the status and the body.
func withToken(t *testing.T, e *testEnv, auth, method, path, body string) (int, string) {
	t.Helper()
	status, _, raw := callWith(t, auth, method, e.RawURL+path, "application/json", body)
	return status, string(raw)
}

// isTokenScope says whether an answer is the 403 of a deploy token's scope.
func isTokenScope(status int, raw string) bool {
	return status == http.StatusForbidden && strings.Contains(raw, `"token_scope"`)
}

// shopWithApps makes shop with web and worker in staging and web in production, saved without
// deploying, and project other.
func shopWithApps(t *testing.T, e *testEnv) {
	t.Helper()
	shopProject(t, e)
	if status, _, raw := call(t, http.MethodPost, e.URL+"/v1/projects", "application/json", `{"name": "other"}`); status != http.StatusCreated {
		t.Fatalf("create project other = %d %s", status, raw)
	}
	for _, c := range []struct{ env, name string }{{"staging", "web"}, {"staging", "worker"}, {"production", "web"}} {
		path := "/v1/projects/shop/environments/" + c.env + "/apps?deploy=false"
		if status, _, raw := call(t, http.MethodPost, e.URL+path, "application/json", shopBody(c.name)); status != http.StatusCreated {
			t.Fatalf("create %s/%s = %d %s", c.env, c.name, status, raw)
		}
	}
}

// TestScopedTokenListing is the walk's other half for the two listings (feature 068): the request
// names the token's project (and environment), and the answer holds only the apps in scope.
func TestScopedTokenListing(t *testing.T) {
	e := newTestEnv(t, "")
	shopWithApps(t, e)

	// The answers differ: listApps wraps the list in {"apps": [...]}, listEnvironmentApps is bare.
	type summary struct {
		App struct {
			ID string `json:"id"`
		} `json:"app"`
	}
	ids := func(raw string) []string {
		t.Helper()
		var list []summary
		var wrapped struct {
			Apps []summary `json:"apps"`
		}
		if err := json.Unmarshal([]byte(raw), &wrapped); err == nil {
			list = wrapped.Apps
		} else if err := json.Unmarshal([]byte(raw), &list); err != nil {
			t.Fatalf("not an app list: %s", raw)
		}
		out := []string{}
		for _, a := range list {
			out = append(out, a.App.ID)
		}
		slices.Sort(out)
		return out
	}
	const (
		stagingWeb, stagingWorker, productionWeb = "shop--staging--web", "shop--staging--worker", "shop--production--web"
	)
	tests := []struct {
		name   string
		scope  service.TokenScope
		path   string
		status int // 200 or 403
		want   []string
	}{
		{"project: its project", service.TokenScope{Project: "shop"}, "/v1/apps?project=shop", 200, []string{productionWeb, stagingWeb, stagingWorker}},
		{"project: an environment", service.TokenScope{Project: "shop"}, "/v1/apps?project=shop&environment=staging", 200, []string{stagingWeb, stagingWorker}},
		{"project: no project", service.TokenScope{Project: "shop"}, "/v1/apps", 403, nil},
		{"project: an empty project", service.TokenScope{Project: "shop"}, "/v1/apps?project=", 403, nil},
		{"project: another project", service.TokenScope{Project: "shop"}, "/v1/apps?project=other", 403, nil},
		{"project: an environment alone", service.TokenScope{Project: "shop"}, "/v1/apps?environment=staging", 403, nil},
		{"project: the environment's list", service.TokenScope{Project: "shop"}, "/v1/projects/shop/environments/production/apps", 200, []string{productionWeb}},
		{"project: another project's list", service.TokenScope{Project: "shop"}, "/v1/projects/other/environments/production/apps", 403, nil},
		{"environment: its project, filtered", service.TokenScope{Project: "shop", Environment: "staging"}, "/v1/apps?project=shop", 200, []string{stagingWeb, stagingWorker}},
		{"environment: its environment", service.TokenScope{Project: "shop", Environment: "staging"}, "/v1/apps?project=shop&environment=staging", 200, []string{stagingWeb, stagingWorker}},
		{"environment: production", service.TokenScope{Project: "shop", Environment: "staging"}, "/v1/apps?project=shop&environment=production", 403, nil},
		{"environment: its list", service.TokenScope{Project: "shop", Environment: "staging"}, "/v1/projects/shop/environments/staging/apps", 200, []string{stagingWeb, stagingWorker}},
		{"environment: production's list", service.TokenScope{Project: "shop", Environment: "staging"}, "/v1/projects/shop/environments/production/apps", 403, nil},
		{"app: filtered to the app", service.TokenScope{Project: "shop", App: "web"}, "/v1/apps?project=shop", 200, []string{productionWeb, stagingWeb}},
		{"app: its environment's list", service.TokenScope{Project: "shop", App: "web"}, "/v1/projects/shop/environments/staging/apps", 200, []string{stagingWeb}},
	}
	tokens := map[service.TokenScope]string{} // a token's name is its scope's, so one per scope
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			auth, ok := tokens[tt.scope]
			if !ok {
				auth = scopedTokenFor(t, e, tt.scope)
				tokens[tt.scope] = auth
			}
			status, raw := withToken(t, e, auth, http.MethodGet, tt.path, "")
			if tt.status == 403 {
				if !isTokenScope(status, raw) || !strings.Contains(raw, tt.scope.Describe()) {
					t.Errorf("GET %s = %d %s, want 403 token_scope saying %q", tt.path, status, raw, tt.scope.Describe())
				}
				return
			}
			if status != http.StatusOK || !slices.Equal(ids(raw), tt.want) {
				t.Errorf("GET %s = %d %s, want the apps %v", tt.path, status, raw, tt.want)
			}
		})
	}
}

// TestProjectTokenWorkflow is what a CI job holding one token for a project does: it makes several
// apps in the project, in any environment, and nothing outside the project.
func TestProjectTokenWorkflow(t *testing.T) {
	e := newTestEnv(t, "")
	shopWithApps(t, e)
	auth := scopedTokenFor(t, e, service.TokenScope{Project: "shop"})

	for _, c := range []struct{ env, name string }{{"staging", "db"}, {"production", "worker"}} {
		status, raw := withToken(t, e, auth, http.MethodPost, "/v1/projects/shop/environments/"+c.env+"/apps?deploy=false", shopBody(c.name))
		if status != http.StatusCreated {
			t.Errorf("create %s/%s = %d %s, want 201", c.env, c.name, status, raw)
		}
	}
	status, raw := withToken(t, e, auth, http.MethodPost, "/v1/apps?deploy=false", strings.Replace(whoamiBody, "{", `{"id": "shop--staging--later",`, 1))
	if status != http.StatusCreated {
		t.Errorf("createApp for an app of the project = %d %s, want 201", status, raw)
	}
	for _, id := range []string{"shop--staging--web", "shop--production--web", "shop--production--worker"} {
		if status, raw := withToken(t, e, auth, http.MethodGet, "/v1/apps/"+id, ""); status != http.StatusOK {
			t.Errorf("getApp %s = %d %s, want 200", id, status, raw)
		}
	}
	status, raw = withToken(t, e, auth, http.MethodPost, "/v1/projects/other/environments/production/apps?deploy=false", shopBody("web"))
	if !isTokenScope(status, raw) || !strings.Contains(raw, "this token can only deploy apps of project shop") {
		t.Errorf("create in another project = %d %s, want 403 token_scope with the project words", status, raw)
	}
	// A preview of the project: the token has no environment, so it may open one and close it.
	if status, raw := withToken(t, e, auth, http.MethodPost, "/v1/projects/shop/environments", `{"name": "pr-5"}`); status != http.StatusCreated {
		t.Errorf("open a preview = %d %s, want 201", status, raw)
	}
	if status, raw := withToken(t, e, auth, http.MethodDelete, "/v1/projects/shop/environments/pr-5", ""); status != http.StatusNoContent {
		t.Errorf("close a preview = %d %s, want 204", status, raw)
	}
	// What a deploy token never does, project-wide or not.
	for _, c := range []struct{ method, path string }{
		{http.MethodDelete, "/v1/apps/shop--staging--web"},
		{http.MethodPost, "/v1/apps/shop--staging--web/stop"},
		{http.MethodGet, "/v1/projects"},
		{http.MethodGet, "/v1/projects/shop"},
		{http.MethodPost, "/v1/tokens"},
	} {
		if status, raw := withToken(t, e, auth, c.method, c.path, `{"name": "x"}`); !isTokenScope(status, raw) {
			t.Errorf("%s %s = %d %s, want 403 token_scope", c.method, c.path, status, raw)
		}
	}
}

// TestEnvironmentTokenStaysOutOfProduction is the second story of the feature: a token for staging
// reaches staging and nothing else, and promotes only into staging.
func TestEnvironmentTokenStaysOutOfProduction(t *testing.T) {
	e := newTestEnv(t, "")
	shopWithApps(t, e)
	staging := scopedTokenFor(t, e, service.TokenScope{Project: "shop", Environment: "staging"})
	production := scopedTokenFor(t, e, service.TokenScope{Project: "shop", Environment: "production"})
	const words = "this token can only deploy apps of project shop in staging"

	denied := func(what, auth, method, path, body string) {
		t.Helper()
		status, raw := withToken(t, e, auth, method, path, body)
		if !isTokenScope(status, raw) {
			t.Errorf("%s = %d %s, want 403 token_scope", what, status, raw)
		}
	}
	notDenied := func(what, auth, method, path, body string) {
		t.Helper()
		if status, raw := withToken(t, e, auth, method, path, body); isTokenScope(status, raw) {
			t.Errorf("%s = %d %s, want it past the scope", what, status, raw)
		}
	}

	status, raw := withToken(t, e, staging, http.MethodGet, "/v1/apps/shop--production--web", "")
	if !isTokenScope(status, raw) || !strings.Contains(raw, words) {
		t.Errorf("read production with the staging token = %d %s, want 403 token_scope saying %q", status, raw, words)
	}
	notDenied("read staging", staging, http.MethodGet, "/v1/apps/shop--staging--web", "")
	denied("deploy production", staging, http.MethodPost, "/v1/apps/shop--production--web/deployments", webApp("production"))
	denied("create in production", staging, http.MethodPost, "/v1/projects/shop/environments/production/apps?deploy=false", shopBody("db"))
	if status, raw := withToken(t, e, staging, http.MethodPost, "/v1/projects/shop/environments/staging/apps?deploy=false", shopBody("db")); status != http.StatusCreated {
		t.Errorf("create in staging = %d %s, want 201", status, raw)
	}

	// Promotion needs the target in scope too.
	denied("preview a promotion into production", staging, http.MethodPost, "/v1/apps/shop--staging--web/promote/preview", `{"to": "production"}`)
	denied("promote into production", staging, http.MethodPost, "/v1/apps/shop--staging--web/promote", `{"to": "production"}`)
	denied("promote with no target", staging, http.MethodPost, "/v1/apps/shop--staging--web/promote", `{}`)
	denied("promote with a body that isn't JSON", staging, http.MethodPost, "/v1/apps/shop--staging--web/promote", `not json`)
	notDenied("promote into production with the production token", production, http.MethodPost, "/v1/apps/shop--staging--web/promote", `{"to": "production"}`)
	denied("promote out of production with the production token, into staging", production, http.MethodPost, "/v1/apps/shop--production--web/promote", `{"to": "staging"}`)
	denied("promote another app's name", production, http.MethodPost, "/v1/apps/other--staging--web/promote", `{"to": "production"}`)

	// No previews for a token that has an environment.
	denied("open a preview", staging, http.MethodPost, "/v1/projects/shop/environments", `{"name": "pr-12"}`)
	denied("close a preview", staging, http.MethodDelete, "/v1/projects/shop/environments/pr-12", "")
	denied("delete an app in a preview", staging, http.MethodDelete, "/v1/apps/shop--pr-12--web", "")
}
