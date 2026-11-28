package cli

import (
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/apiclient/apitest"
)

const appsJSON = `{"apps":[` +
	`{"app":{"id":"web","source":{"kind":"image"},"services":[{"name":"web","image":"ghcr.io/o/web:1"},{"name":"worker","image":"ghcr.io/o/w:1"}]},` +
	`"project":"default","environment":"production","appName":"web","createdAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-02T10:00:00Z",` +
	`"composeKept":false,"defined":true,"status":{"state":"healthy","wantedCopies":2,"healthyCopies":2},` +
	`"lastDeployment":` + `{"id":"d1","appId":"web","status":"healthy","updatedAt":"2026-11-02T10:05:00.123456789Z"}},` +
	`{"app":{"id":"blog","source":{"kind":"image"},"services":[{"name":"blog","image":"ghcr.io/o/blog:3"}]},` +
	`"project":"default","environment":"production","appName":"blog","createdAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-02T10:00:00Z",` +
	`"composeKept":false,"defined":true,"status":{"state":"not_running","wantedCopies":1,"healthyCopies":0}},` +
	`{"app":{"id":"empty","source":{"kind":"image"},"services":[]},"project":"default","environment":"production","appName":"empty",` +
	`"createdAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-02T10:00:00Z","composeKept":false,"defined":false,` +
	`"status":{"state":"not_running","wantedCopies":0,"healthyCopies":0}}]}`

func TestApps(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps", 200, appsJSON)

	res := run(t, f, setup{}, "apps")
	want := `APP    STATE           COPIES  IMAGE                           LAST DEPLOYMENT
web    healthy         2/2     ghcr.io/o/web:1 (+1 more)       healthy 2026-11-02 10:05:00Z
blog   never deployed  0/1     ghcr.io/o/blog:3                -
empty  not defined     0/0     -                               -
`
	if res.code != 0 || !sameTable(res.stdout, want) {
		t.Errorf("apps = %d\n%s\nwant\n%s", res.code, res.stdout, want)
	}
	if got := f.Requests()[0].Header.Get("User-Agent"); got != "caravana-cli/9.9.9" {
		t.Errorf("User-Agent = %q", got)
	}
	if got := f.Requests()[0].Query; got != "" {
		t.Errorf("a plain apps sent query %q", got)
	}

	// --json is the answer as it came.
	res = run(t, f, setup{}, "apps", "--json")
	if res.code != 0 || res.stdout != appsJSON+"\n" {
		t.Errorf("apps --json = %d %q", res.code, res.stdout)
	}

	// The filters are sent, and only when given; flags may come in any place.
	run(t, f, setup{}, "apps", "--project", "shop", "--environment=staging")
	reqs := f.Requests()
	if got := reqs[len(reqs)-1].Query; got != "environment=staging&project=shop" {
		t.Errorf("filters sent as %q", got)
	}
}

// sameTable compares two tables by their cells, since the column widths depend on the rows.
func sameTable(got, want string) bool {
	norm := func(s string) []string {
		var rows []string
		for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
			rows = append(rows, strings.Join(strings.Fields(l), " "))
		}
		return rows
	}
	g, w := norm(got), norm(want)
	if len(g) != len(w) {
		return false
	}
	for i := range g {
		if g[i] != w[i] {
			return false
		}
	}
	return true
}

func TestAppsEmptyAndErrors(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps", 200, `{"apps":[]}`)
	if res := run(t, f, setup{}, "apps"); res.code != 0 || res.stdout != "No apps.\n" {
		t.Errorf("empty = %d %q", res.code, res.stdout)
	}

	f.Reply("GET /v1/apps", 404, errorJSON("project_not_found", "no project nope"))
	res := run(t, f, setup{}, "apps", "--project", "nope")
	if res.code != 1 || res.stderr != "caravana apps: Caravana refused: project_not_found: no project nope (HTTP 404)\n" || res.stdout != "" {
		t.Errorf("refused = %d stdout %q stderr %q", res.code, res.stdout, res.stderr)
	}
	if res := run(t, f, setup{}, "apps", "--project", "Bad Name"); res.code != 2 {
		t.Errorf("a bad project name = %d, want 2 (%s)", res.code, res.stderr)
	}
}

func TestApp(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, recordTwo)

	res := run(t, f, setup{}, "app", "web")
	for _, want := range []string{
		"web\n", "place:     project default, environment production", "revision:  " + revision,
		"source:    image", "service web", "image:    ghcr.io/o/web:1", "copies:   2", "domains:  web.example.com",
		"service worker", "image:    ghcr.io/o/worker:1", "copies:   1",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("app output lacks %q:\n%s", want, res.stdout)
		}
	}
	if res.code != 0 {
		t.Errorf("code = %d", res.code)
	}

	res = run(t, f, setup{}, "app", "web", "--json")
	if res.stdout != recordTwo+"\n" {
		t.Errorf("--json = %q", res.stdout)
	}

	f.Reply("GET /v1/apps/web", 404, errorJSON("not_found", "no app web"))
	if res := run(t, f, setup{}, "app", "web"); res.code != 1 || !strings.Contains(res.stderr, "not_found") {
		t.Errorf("a missing app = %d %q", res.code, res.stderr)
	}
}

func TestAppStoppedAndUndefined(t *testing.T) {
	f := apitest.NewFake(t)
	f.Reply("GET /v1/apps/web", 200, `{"app":{"id":"web","source":{"kind":"compose"},"services":[]},"project":"default","environment":"production",`+
		`"appName":"web","createdAt":"2026-11-01T10:00:00Z","updatedAt":"2026-11-02T10:00:00Z","revision":"`+revision+`",`+
		`"composeKept":true,"defined":false,"stoppedAt":"2026-11-03T08:30:00Z"}`)
	res := run(t, f, setup{}, "app", "web")
	for _, want := range []string{"compose, Compose file kept", "stopped:   since 2026-11-03 08:30:00Z", "not defined yet"} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, res.stdout)
		}
	}
}

func TestStatus(t *testing.T) {
	f := apitest.NewFake(t)
	items := `{"items":[` +
		`{"kind":"deploy_failed","appId":"web","at":"2026-11-02T10:00:00Z","detail":"image not found\nin the registry"},` +
		`{"kind":"disk_nearly_full","level":"warning","server":"one","at":"2026-11-02T10:00:00Z","detail":"/ is 90% full"},` +
		`{"kind":"restarting","level":"failed","appId":"blog","service":"blog","at":"2026-11-02T10:00:00Z","detail":"3 restarts"}],` +
		`"copiesUnknown":false,"disksUnknown":false,"osUnknown":false}`
	f.Reply("GET /v1/attention", 200, items)

	res := run(t, f, setup{}, "status")
	want := `- deploy failed web image not found in the registry
warning disk nearly full server one / is 90% full
failed restarting blog/blog 3 restarts
`
	if res.code != 0 || !sameTable(res.stdout, want) {
		t.Errorf("status = %d\n%s\nwant\n%s", res.code, res.stdout, want)
	}
	if res := run(t, f, setup{}, "status", "--fail-on-items"); res.code != 1 {
		t.Errorf("--fail-on-items with items = %d, want 1", res.code)
	}
	if res := run(t, f, setup{}, "status", "--json"); res.code != 0 || res.stdout != items+"\n" {
		t.Errorf("--json = %d %q", res.code, res.stdout)
	}

	f.Reply("GET /v1/attention", 200, `{"items":[],"copiesUnknown":false,"disksUnknown":false,"osUnknown":false}`)
	res = run(t, f, setup{}, "status", "--fail-on-items")
	if res.code != 0 || res.stdout != "Nothing needs you.\n" {
		t.Errorf("nothing = %d %q", res.code, res.stdout)
	}
}
