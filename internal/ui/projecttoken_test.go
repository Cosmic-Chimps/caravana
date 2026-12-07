package ui

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Task kptz: the project's Deploy token section (/projects/{project}/settings), the form that makes the
// deploy token Settings › API tokens makes with Deploy only and no app name, and the app panel's pointer to it.

var deployTokenSectionPattern = regexp.MustCompile(`(?s)<section id="deploy-token".*?</section>`)

// tokenSettingsEnv is shopConsole with a preview environment, pr-4.
func tokenSettingsEnv(t *testing.T) *consoleEnv {
	t.Helper()
	e := shopConsole(t)
	if _, err := e.Svc.CreateEnvironment(context.Background(), "shop", "pr-4"); err != nil {
		t.Fatal(err)
	}
	return e
}

// sectionAs is the Deploy token section of shop's settings page as the person drawn by cookie sees it.
func (e *consoleEnv) sectionAs(t *testing.T, c *http.Cookie) string {
	t.Helper()
	resp, body := e.do(t, request{path: "/projects/shop/settings", cookies: []*http.Cookie{c}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /projects/shop/settings = %d", resp.StatusCode)
	}
	return deployTokenSectionPattern.FindString(body)
}

// tokenNamed is the owner's token with that name.
func (e *consoleEnv) tokenNamed(t *testing.T, name string) service.APITokenInfo {
	t.Helper()
	tokens, err := e.Auth.ListAPITokens(context.Background(), e.OwnerID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tk := range tokens {
		if tk.Name == name {
			return tk
		}
	}
	t.Fatalf("no token named %q in %+v", name, tokens)
	return service.APITokenInfo{}
}

func TestProjectDeployTokenSectionWords(t *testing.T) {
	e := tokenSettingsEnv(t)
	resp, body := e.get(t, "/projects/shop/settings")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d", resp.StatusCode)
	}
	section := deployTokenSectionPattern.FindString(body)
	if section == "" {
		t.Fatalf("the page has no Deploy token section:\n%s", body)
	}
	got := text(section)
	for _, want := range []string{
		// R6, R7, the Name and Expires hints (Settings' own), R9
		"A token for CI. It can create apps in project shop, deploy them, read their deployments and promote them, and nothing else: not other projects, not settings, not tokens.",
		"Every environment includes ones added later. A token for one environment promotes only into it and can't open previews. A token acts as you.",
		"Where it is used, e.g. ci-github.", "End of that day, UTC.",
		"Your tokens are listed, and revoked, in Settings › API tokens.",
		"Name", "Expires (optional)", "Deploy to", "Create a deploy token for this project",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the section lacks %q:\n%s", want, got)
		}
	}
	for _, want := range []string{
		`<section id="deploy-token" aria-labelledby="deploy-token-title" class="cv-narrow flex flex-col gap-2">`,
		`<h2 id="deploy-token-title" class="cv-label">Deploy token</h2>`,
		`<p class="text-base text-fg-2">A token for CI. It can create apps in project <span class="cv-inline-mono">shop</span>, deploy`,
		`<form method="post" action="/projects/shop/deploy-token#deploy-token" class="flex flex-col gap-3" autocomplete="off">`,
		`<input class="cv-field cv-field-mono" type="text" id="token-name" name="name" value="" maxlength="64" autocomplete="off" autocapitalize="off" spellcheck="false" required>`,
		`<input class="cv-field cv-field-mono" type="date" id="token-expires" name="expires" value="">`,
		`<span class="cv-data-muted cv-hint">Where it is used, e.g. ci-github.</span>`,
		`<span class="cv-data-muted cv-hint">End of that day, UTC.</span>`,
		`<p class="cv-data-muted cv-hint">Your tokens are listed, and revoked, in <a class="cv-conn-link whitespace-nowrap" href="/settings/tokens">Settings › API tokens</a>.</p>`,
		`<div><button type="submit" class="cv-btn cv-btn-secondary">Create a deploy token for this project</button></div>`,
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks the markup %q", want)
		}
	}
	// The section sits between Backups go to and Previews: here Previews follows and Display name, Environments precede.
	pos := func(s string) int { return strings.Index(body, s) }
	if !(pos(`id="display-title"`) < pos(`id="envs-title"`) && pos(`id="envs-title"`) < pos(`id="deploy-token"`) &&
		pos(`id="deploy-token"`) < pos(`id="previews"`) && pos(`id="previews"`) < pos(`id="add-environment"`) &&
		pos(`id="add-environment"`) < pos(`id="delete-title"`)) {
		t.Error("the sections aren't in the order Display name, Environments, Deploy token, Previews, Add environment, Delete project")
	}
	// Name starts empty and is required; Every environment is the first option and preselected; no preview.
	selectOf := regexp.MustCompile(`(?s)<select.*?</select>`).FindString(section)
	opts := regexp.MustCompile(`<option value="([^"]*)"( selected)?>([^<]*)</option>`).FindAllStringSubmatch(selectOf, -1)
	var offered []string
	for _, o := range opts {
		offered = append(offered, o[1]+"="+o[3])
	}
	if strings.Join(offered, ",") != "=Every environment,production=production,staging=staging" {
		t.Errorf("the select offers %v", offered)
	}
	if len(opts) == 0 || opts[0][2] != " selected" {
		t.Errorf("Every environment isn't preselected: %v", opts)
	}
	if strings.Contains(section, "pr-4") {
		t.Error("the select offers a preview")
	}
}

func TestProjectDeployTokenSectionFollowsTheRole(t *testing.T) {
	e := tokenSettingsEnv(t)
	maintainer := e.personCookie(t, "max@example.com", "member", nil, []store.ProjectRoleRecord{{Project: "shop", Role: "maintain"}})
	maintainsButOnlyStaging := e.personCookie(t, "mel@example.com", "member", nil, []store.ProjectRoleRecord{
		{Project: "shop", Role: "maintain", Environments: map[string]string{"production": "view"}}})
	deployer := e.personCookie(t, "dee@example.com", "member", nil, []store.ProjectRoleRecord{{Project: "shop", Role: "deploy"}})
	viewer := e.personCookie(t, "vic@example.com", "member", nil, []store.ProjectRoleRecord{{Project: "shop", Role: "view"}})
	viewsButDeploysStaging := e.personCookie(t, "val@example.com", "member", nil, []store.ProjectRoleRecord{
		{Project: "shop", Role: "view", Environments: map[string]string{"staging": "deploy"}}})

	option := func(section, env string) bool { return strings.Contains(section, `<option value="`+env+`"`) }

	t.Run("a maintainer gets the form", func(t *testing.T) {
		s := e.sectionAs(t, maintainer)
		if !strings.Contains(s, `action="/projects/shop/deploy-token#deploy-token"`) || !option(s, "production") || !option(s, "staging") {
			t.Errorf("the maintainer's section:\n%s", s)
		}
	})
	t.Run("an environment below deploy is not offered", func(t *testing.T) {
		s := e.sectionAs(t, maintainsButOnlyStaging)
		if !strings.Contains(s, "<form") || option(s, "production") || !option(s, "staging") {
			t.Errorf("the section of a maintainer who only views production:\n%s", s)
		}
	})
	for name, c := range map[string]*http.Cookie{"a deployer": deployer, "a viewer who deploys in staging": viewsButDeploysStaging} {
		t.Run(name+" gets the sentence only", func(t *testing.T) {
			s := e.sectionAs(t, c)
			if !strings.Contains(text(s), "Making one here is for people who maintain the project. You deploy in it, so you can make one in Settings › API tokens: choose Deploy only, then this project.") {
				t.Errorf("the section lacks the R12(b) sentence:\n%s", s)
			}
			for _, absent := range []string{"<form", "<button", "<input", "<select"} {
				if strings.Contains(s, absent) {
					t.Errorf("a person below maintain sees %s:\n%s", absent, s)
				}
			}
			for _, want := range []string{`<h2 id="deploy-token-title" class="cv-label">Deploy token</h2>`, `<div class="cv-panel p-4">`,
				`<p class="text-base text-fg-2">Making one here is for people who maintain the project. You deploy in it, so you can make one in <a class="cv-conn-link whitespace-nowrap" href="/settings/tokens#new">Settings › API tokens</a>: choose Deploy only, then this project.</p>`} {
				if !strings.Contains(s, want) {
					t.Errorf("the section lacks %q:\n%s", want, s)
				}
			}
		})
	}
	t.Run("a viewer, who deploys nowhere, gets no section", func(t *testing.T) {
		if s := e.sectionAs(t, viewer); s != "" {
			t.Errorf("a viewer sees the section:\n%s", s)
		}
	})
	// A viewer is also refused the post: it is a maintain route.
	if resp, _ := e.post(t, viewer, "/projects/shop/deploy-token", url.Values{"name": {"nope"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a viewer's POST = %d, want 403", resp.StatusCode)
	}
	if resp, _ := e.post(t, deployer, "/projects/shop/deploy-token", url.Values{"name": {"nope"}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a deployer's POST = %d, want 403", resp.StatusCode)
	}
	if tokens, _ := e.Auth.ListAPITokens(context.Background(), e.OwnerID); len(tokens) != 0 {
		t.Errorf("a refused post made tokens: %+v", tokens)
	}
}

func TestProjectDeployTokenIsMadeLikeSettingsMakesIt(t *testing.T) {
	ctx := context.Background()
	e := tokenSettingsEnv(t)
	// A token for every environment, with no expiry.
	resp, body := e.postForm(t, "/projects/shop/deploy-token", url.Values{"name": {"ci-github"}, "environment": {""}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST = %d:\n%s", resp.StatusCode, text(body))
	}
	section := deployTokenSectionPattern.FindString(body)
	got := text(section)
	if !strings.Contains(got, "Token ci-github is ready. Copy it now. It won't be shown again.") ||
		!strings.Contains(section, `<p class="text-base text-fg-1">Token <span class="font-mono">ci-github</span> is ready. Copy it now. It won't be shown again.</p>`) {
		t.Errorf("the shown-once line:\n%s", section)
	}
	if !strings.Contains(section, `<code class="cv-cmd" id="project-token-value">`+tokenIn(t, body)+`</code>`) ||
		!strings.Contains(section, `data-copy="project-token-value" hidden>Copy token</button>`) ||
		!strings.Contains(section, `<div class="flex flex-col gap-3" role="status">`) {
		t.Errorf("the token block:\n%s", section)
	}
	if !regexp.MustCompile(`Add it to your repository's secrets as CARAVANA_TOKEN and deploy with Cosmic-Chimps/caravana-action@v1 \(url: http://[^,]+, project: shop\) and each app's environment and name\.`).MatchString(got) {
		t.Errorf("the action line for every environment:\n%s", got)
	}
	if strings.Contains(got, "app:") || strings.Contains(got, "environment: ") {
		t.Errorf("the line names an input it shouldn't:\n%s", got)
	}
	for _, want := range []string{`<span class="font-mono">CARAVANA_TOKEN</span>`, `<span class="font-mono">Cosmic-Chimps/caravana-action@v1</span>`,
		`<span class="font-mono">project: shop</span>`, `each app's <span class="font-mono">environment</span> and <span class="font-mono">name</span>.`} {
		if !strings.Contains(section, want) {
			t.Errorf("the action line lacks %q:\n%s", want, section)
		}
	}
	who, err := e.Auth.CheckAPIToken(ctx, tokenIn(t, body))
	if err != nil {
		t.Fatalf("the token doesn't work: %v", err)
	}
	if who.Scope == nil || *who.Scope != (service.TokenScope{Project: "shop"}) {
		t.Errorf("scope = %+v, want {shop}: the project, every environment, no app", who.Scope)
	}
	if tk := e.tokenNamed(t, "ci-github"); tk.ExpiresAt != nil {
		t.Errorf("no Expires should never expire, got %v", tk.ExpiresAt)
	}
	// The token isn't there again: a fresh visit to the page shows none.
	if _, again := e.get(t, "/projects/shop/settings"); deployTokenPattern.MatchString(again) {
		t.Error("the token is shown again on a later visit")
	}
	// The form comes back empty after a success.
	if !strings.Contains(section, `id="token-name" name="name" value=""`) {
		t.Errorf("the form should be empty after a success:\n%s", section)
	}

	// A token for one environment, ending at the end of the day UTC.
	resp, body = e.postForm(t, "/projects/shop/deploy-token", url.Values{"name": {"ci-staging"}, "expires": {"2026-12-31"}, "environment": {"staging"}})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST = %d:\n%s", resp.StatusCode, text(body))
	}
	got = text(deployTokenSectionPattern.FindString(body))
	if !regexp.MustCompile(`Add it to your repository's secrets as CARAVANA_TOKEN and deploy with Cosmic-Chimps/caravana-action@v1 \(url: http://[^,]+, project: shop, environment: staging\) and each app's name\.`).MatchString(got) {
		t.Errorf("the action line for one environment:\n%s", got)
	}
	if strings.Contains(got, "and each app's environment") {
		t.Errorf("the one-environment line still asks for an environment:\n%s", got)
	}
	who, err = e.Auth.CheckAPIToken(ctx, tokenIn(t, body))
	if err != nil {
		t.Fatal(err)
	}
	if who.Scope == nil || *who.Scope != (service.TokenScope{Project: "shop", Environment: "staging"}) {
		t.Errorf("scope = %+v, want {shop, staging}", who.Scope)
	}
	tk := e.tokenNamed(t, "ci-staging")
	if want := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC); tk.ExpiresAt == nil || !tk.ExpiresAt.Equal(want) {
		t.Errorf("expires = %v, want %v (the end of that day, UTC)", tk.ExpiresAt, want)
	}
	// The name is what was typed, trimmed; Settings' table says what it can do.
	_ = e.postFormOK(t, "/projects/shop/deploy-token", url.Values{"name": {"  spaced  "}})
	e.tokenNamed(t, "spaced")
	_, list := e.get(t, "/settings/tokens")
	for _, want := range []string{"ci-github", "ci-staging", "Deploy · apps of project shop", "Deploy · apps of project shop in staging"} {
		if !strings.Contains(text(list), want) {
			t.Errorf("Settings' table lacks %q:\n%s", want, text(list))
		}
	}
}

// postFormOK posts and fails the test unless the answer is 200.
func (e *consoleEnv) postFormOK(t *testing.T, path string, form url.Values) string {
	t.Helper()
	resp, body := e.postForm(t, path, form)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST %s %v = %d:\n%s", path, form, resp.StatusCode, text(body))
	}
	return body
}

func TestProjectDeployTokenLeavesSettingsEntry(t *testing.T) {
	e := tokenSettingsEnv(t)
	e.postFormOK(t, "/projects/shop/deploy-token", url.Values{"name": {"ci-audit"}, "environment": {"staging"}})
	ev := e.auditOf(t, audit.ActionCreated, audit.KindToken)
	if ev.Door != audit.DoorConsole || ev.Actor.Email != testEmail || ev.Actor.Kind != audit.ActorPerson || ev.Fallback {
		t.Errorf("the entry = %+v: want door console, the owner, no fallback", ev)
	}
	if ev.Resource.Name != "ci-audit" || ev.Resource.Project != "shop" {
		t.Errorf("the entry's resource = %+v: want the token ci-audit in project shop", ev.Resource)
	}
	paths := map[string]string{}
	for _, c := range ev.Changes {
		paths[c.Path] = c.To
	}
	if paths["name"] != "ci-audit" || paths["owner"] != testEmail || !strings.Contains(strings.Join(keysOf(paths), " "), "scope") {
		t.Errorf("the entry's changes = %+v: want name, owner and the scope", ev.Changes)
	}
	// Exactly the entry Settings leaves for the same token.
	e.postFormOK(t, "/settings/tokens", url.Values{"name": {"ci-audit-2"}, "tokenKind": {"deploy"}, "scopeTo": {"shop/staging"}})
	var settings audit.Event
	for _, x := range e.auditEntries(t) {
		if x.Resource.Name == "ci-audit-2" {
			settings = x
		}
	}
	if settings.Resource.Name == "" {
		t.Fatal("Settings left no entry")
	}
	norm := func(ev audit.Event) string {
		var parts []string
		for _, c := range ev.Changes {
			parts = append(parts, c.Path+"="+strings.ReplaceAll(c.To, "ci-audit-2", "ci-audit"))
		}
		return string(ev.Action) + " " + string(ev.Resource.Kind) + " " + ev.Resource.Project + " " + strings.Join(parts, "|")
	}
	if norm(ev) != norm(settings) {
		t.Errorf("the entry differs from Settings':\n%s\n%s", norm(ev), norm(settings))
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestProjectDeployTokenRefusals(t *testing.T) {
	ctx := context.Background()
	// No preview: a preview takes the project's role whatever the overrides say, so it would count as a
	// place where the person who deploys nowhere deploys.
	e := shopConsole(t)
	e.postFormOK(t, "/projects/shop/deploy-token", url.Values{"name": {"taken"}})
	if _, err := e.Svc.CreateEnvironment(ctx, "shop", "qa"); err != nil {
		t.Fatal(err)
	}
	if err := e.Svc.DeleteEnvironment(ctx, "shop", "qa"); err != nil {
		t.Fatal(err)
	}
	// A maintainer who deploys nowhere (every environment overridden to view), and one who views only staging.
	nowhere := e.personCookie(t, "nia@example.com", "member", nil, []store.ProjectRoleRecord{
		{Project: "shop", Role: "maintain", Environments: map[string]string{"production": "view", "staging": "view"}}})
	notStaging := e.personCookie(t, "ned@example.com", "member", nil, []store.ProjectRoleRecord{
		{Project: "shop", Role: "maintain", Environments: map[string]string{"staging": "view"}}})

	tests := []struct {
		name   string
		who    *http.Cookie
		form   url.Values
		field  string // the input the refusal is under
		want   string
		status int
	}{
		{"a name taken", nil, url.Values{"name": {"taken"}, "environment": {"staging"}, "expires": {"2026-12-31"}}, "token-name", "An active token already has that name.", 422},
		{"a name that isn't one", nil, url.Values{"name": {"bad name!"}, "environment": {"staging"}}, "token-name", "The name may only use letters, digits, '.', '_' and '-', and must start with a letter or digit.", 422},
		{"no name", nil, url.Values{"name": {""}, "environment": {"staging"}}, "token-name", "The name must be 1 to 64 characters.", 422},
		{"not a date", nil, url.Values{"name": {"d1"}, "expires": {"soon"}, "environment": {"staging"}}, "token-expires", "The expiry must be a date.", 422},
		{"a refused date", nil, url.Values{"name": {"d2"}, "expires": {"2020-01-01"}, "environment": {"staging"}}, "token-expires", "The expiry must be in the future.", 422},
		{"an environment that has gone", nil, url.Values{"name": {"d3"}, "environment": {"qa"}}, "token-environment", "The environment qa isn't in project shop.", 422},
		{"a role refusal for one environment", notStaging, url.Values{"name": {"d4"}, "environment": {"staging"}}, "token-environment", "You don't deploy in staging, so a token can't either.", 422},
		{"a role refusal for every environment", nowhere, url.Values{"name": {"d5"}}, "token-environment", "You don't deploy in any environment of shop, so a token can't either.", 422},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			who := tc.who
			if who == nil {
				who = e.Cookie
			}
			resp, body := e.post(t, who, "/projects/shop/deploy-token", tc.form)
			if resp.StatusCode != tc.status {
				t.Fatalf("POST = %d, want %d:\n%s", resp.StatusCode, tc.status, text(body))
			}
			section := deployTokenSectionPattern.FindString(body)
			if deployTokenPattern.MatchString(body) {
				t.Error("a refusal shows a token")
			}
			// The refusal is under its own field, with aria-invalid, aria-describedby and the cursor.
			errID := tc.field + "-error"
			if !strings.Contains(section, `id="`+errID+`" role="alert" class="cv-error"`) || !strings.Contains(text(section), tc.want) {
				t.Fatalf("the section lacks %q under %s:\n%s", tc.want, tc.field, section)
			}
			input := regexp.MustCompile(`<(?:input|select)[^>]*id="` + tc.field + `"[^>]*>`).FindString(section)
			for _, want := range []string{`aria-invalid="true"`, `aria-describedby="` + errID + `"`, ` autofocus`} {
				if !strings.Contains(input, want) {
					t.Errorf("%s lacks %s: %s", tc.field, want, input)
				}
			}
			// Only that field is flagged: one refusal at a time.
			if n := strings.Count(section, `class="cv-error"`); n != 1 {
				t.Errorf("%d refusals drawn, want 1", n)
			}
			// What was typed stays.
			if n := tc.form.Get("name"); n != "" && !strings.Contains(section, `name="name" value="`+n+`"`) {
				t.Errorf("the name %q was not kept", n)
			}
			if d := tc.form.Get("expires"); d != "" && !strings.Contains(section, `name="expires" value="`+d+`"`) {
				t.Errorf("the date %q was not kept", d)
			}
		})
	}
	// A refused post keeps the chosen environment, when the page still offers it.
	_, body := e.post(t, e.Cookie, "/projects/shop/deploy-token", url.Values{"name": {"taken"}, "environment": {"staging"}})
	if !strings.Contains(deployTokenSectionPattern.FindString(body), `<option value="staging" selected>`) {
		t.Error("a refused post didn't keep staging chosen")
	}
	// When it no longer offers it, the select asks for a choice again rather than falling back to Every
	// environment, so a second press can't make a wider token than the one asked for.
	_, body = e.post(t, e.Cookie, "/projects/shop/deploy-token", url.Values{"name": {"d6"}, "environment": {"qa"}})
	sel := regexp.MustCompile(`(?s)<select[^>]*id="token-environment".*?</select>`).FindString(body)
	if !strings.Contains(sel, ` required`) || !strings.Contains(sel, `<option value="" disabled selected>Choose an environment</option>`) ||
		strings.Contains(sel, `<option value="" selected>Every environment</option>`) {
		t.Errorf("the select after a gone environment:\n%s", sel)
	}
	_, body = e.get(t, "/projects/shop/settings")
	if sel := regexp.MustCompile(`(?s)<select[^>]*id="token-environment".*?</select>`).FindString(body); strings.Contains(sel, "Choose an environment") || strings.Contains(sel, " required") {
		t.Errorf("a plain visit's select asks for a choice:\n%s", sel)
	}
	// A project that isn't there is the page's own not-found.
	if resp, _ := e.postForm(t, "/projects/nope/deploy-token", url.Values{"name": {"x"}}); resp.StatusCode != http.StatusNotFound {
		t.Errorf("POST for a missing project = %d, want 404", resp.StatusCode)
	}
}

// The app's Deploy token panel points to the project's, for a person who could use it.
func TestAppDeployTokenPanelPointsToTheProjectToken(t *testing.T) {
	e := tokenSettingsEnv(t)
	a := shopWeb("staging", "latest")
	e.seed(t, a, seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1, Definition: &a})
	maintainer := e.personCookie(t, "max@example.com", "member", nil, []store.ProjectRoleRecord{{Project: "shop", Role: "maintain"}})
	deployer := e.personCookie(t, "dee@example.com", "member", nil, []store.ProjectRoleRecord{{Project: "shop", Role: "deploy"}})
	nowhere := e.personCookie(t, "nia@example.com", "member", nil, []store.ProjectRoleRecord{
		{Project: "shop", Role: "maintain", Environments: map[string]string{"production": "view", "staging": "view"}}})

	const pointer = `<p class="cv-note">A token for every app of project <span class="cv-inline-mono">shop</span> is made in its <a class="cv-conn-link" href="/projects/shop/settings#deploy-token">project settings</a>.</p>`
	page := func(c *http.Cookie) string {
		resp, body := e.do(t, request{path: "/apps/shop--staging--web/configure/integrations", cookies: []*http.Cookie{c}})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET = %d", resp.StatusCode)
		}
		return body
	}
	body := page(e.Cookie)
	if !strings.Contains(body, pointer) || !strings.Contains(text(body), "A token for every app of project shop is made in its project settings.") {
		t.Errorf("the owner's Integrations lacks the pointer:\n%s", text(body))
	}
	// It comes after the button, and the panel's own sentence and button are as before.
	if strings.Index(body, pointer) < strings.Index(body, "Create a deploy token for this app") {
		t.Error("the pointer is before the button")
	}
	if !strings.Contains(text(body), "A token for CI. It can deploy web in any environment of project shop, read its deployments and promote it, and nothing else: not other apps, not settings, not tokens.") {
		t.Error("the app panel's sentence changed")
	}
	if !strings.Contains(page(maintainer), pointer) {
		t.Error("a maintainer's Integrations lacks the pointer")
	}
	for name, c := range map[string]*http.Cookie{"a deployer": deployer, "a maintainer who deploys nowhere": nowhere} {
		resp, body := e.do(t, request{path: "/apps/shop--staging--web/configure/integrations", cookies: []*http.Cookie{c}})
		if resp.StatusCode == http.StatusOK && strings.Contains(body, "project settings</a>") {
			t.Errorf("%s sees the pointer", name)
		}
	}
}
