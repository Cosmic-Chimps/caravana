package ui

import (
	"context"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

func TestAppPageTitle(t *testing.T) {
	pl := places{Projects: []service.Project{{ID: "default", DisplayName: "Default"}, {ID: "shop", DisplayName: "Shop"}}}
	for _, tc := range []struct {
		name, id string
		place    app.Place
		want     string
	}{
		{"at home", "whoami", app.Place{Project: "default", Environment: "production", Name: "whoami"}, "whoami · Deployments"},
		{"no place stored", "whoami", app.Place{}, "whoami · Deployments"},
		{"elsewhere", "shop--staging--web", app.Place{Project: "shop", Environment: "staging", Name: "web"}, "web (Shop › staging) · Deployments"},
		{"a project the places don't know", "toys--dev--web", app.Place{Project: "toys", Environment: "dev", Name: "web"}, "web (toys › dev) · Deployments"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := appPageTitle(tc.id, tc.place, pl, "Deployments"); got != tc.want {
				t.Errorf("appPageTitle = %q, want %q", got, tc.want)
			}
		})
	}
}

// appTitleDownloads are the app routes that answer a file, not a page.
var appTitleDownloads = map[string]bool{
	"/apps/{id}/jobspec":                            true,
	"/apps/{id}/deployments/{deploymentId}/jobspec": true,
	"/apps/{id}/deployments/{deploymentId}/compose": true,
	"/apps/{id}/copies/{copyId}/files/download":     true,
}

var titleRe = regexp.MustCompile(`<title>([^<]*)</title>`)

// TestAppPagesTitleTheAppByName walks every page of an app outside Default ›
// production: each title names the app and its place, never its ID.
func TestAppPagesTitleTheAppByName(t *testing.T) {
	e := newConsoleEnv(t)
	ctx := context.Background()
	if _, err := e.Svc.CreateProject(ctx, "shop", "Shop"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CreateEnvironment(ctx, "shop", "staging"); err != nil {
		t.Fatal(err)
	}
	const id = "shop--staging--web"
	a := whoamiApp()
	a.ID = id
	a.Services[0].Domains[0].Host = "web.staging.example.com"
	rec, err := e.Svc.Deploy(ctx, a, app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	e.waitDeploy(t, rec.Deployment.ID)
	e.Nomad.SetCopies(id, api.AllocationListStub{ID: actCopy1, TaskGroup: "web", ClientStatus: "running", JobVersion: 0})
	stored, err := e.Store.GetApp(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.CreateDeploymentWithBuild(ctx, id, app.Deployment{ID: "built1", Trigger: app.TriggerConsole}, &stored.App, nil, "",
		store.BuildRecord{ID: "b-built1", Service: "web", Repository: uiShopRepo, Branch: "main", Image: uiShopImage}); err != nil {
		t.Fatalf("CreateDeploymentWithBuild: %v", err)
	}

	e.setAddon(t, store.AddonInstalled, "") // so the app has its Security tab

	fill := strings.NewReplacer("{id}", id, "{deploymentId}", "built1", "{copyId}", actCopy1)
	query := map[string]string{"/apps/{id}/promote": "?to=production"}
	walked := 0
	for _, rt := range Routes() {
		if rt.Method != http.MethodGet || !strings.HasPrefix(rt.Path, "/apps/{id}") || appTitleDownloads[rt.Path] {
			continue
		}
		path := fill.Replace(rt.Path) + query[rt.Path]
		resp, body := e.get(t, path)
		walked++
		if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
			t.Errorf("GET %s = %d %s: not a page (a download belongs in appTitleDownloads)", path, resp.StatusCode, ct)
			continue
		}
		m := titleRe.FindStringSubmatch(body)
		if m == nil {
			t.Errorf("GET %s = %d: no <title>", path, resp.StatusCode)
			continue
		}
		title := html.UnescapeString(m[1])
		if strings.Contains(title, "--") {
			t.Errorf("GET %s: the title %q holds the app's ID", path, title)
		}
		if !strings.HasPrefix(title, "web (Shop › staging) · ") || !strings.HasSuffix(title, " · caravana") {
			t.Errorf("GET %s = %d: the title %q doesn't name the app and its place", path, resp.StatusCode, title)
		}
	}
	if walked < 15 {
		t.Errorf("walked %d app pages: the walk lost its routes", walked)
	}

	for path, want := range map[string]string{
		"/apps/" + id:                                       "web (Shop › staging) · Running · caravana",
		"/apps/" + id + "/configure":                        "web (Shop › staging) · Configure · caravana",
		"/apps/" + id + "/configure/services":               "web (Shop › staging) · Configure · Services · caravana",
		"/apps/" + id + "/stop":                             "web (Shop › staging) · Stop the app · caravana",
		"/apps/" + id + "/promote?to=production":            "web (Shop › staging) · Promote to production · caravana",
		"/apps/" + id + "/promote":                          "web (Shop › staging) · Promote · caravana",
		"/apps/" + id + "/variables":                        "web (Shop › staging) · Configure · Variables & secrets · caravana",
		"/apps/" + id + "/copies/" + actCopy1 + "/terminal": "web (Shop › staging) · Terminal in copy " + shortID(actCopy1) + " · caravana",
	} {
		_, body := e.get(t, path)
		if m := titleRe.FindStringSubmatch(body); m == nil || html.UnescapeString(m[1]) != want {
			t.Errorf("GET %s: title = %v, want %q", path, m, want)
		}
	}
}
