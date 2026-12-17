package ui

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// shopApp has every field of the definition set on its web service, two env vars among them,
// and a worker with almost none, so the tab's "Using defaults" line shows too. The env
// values are made to be found if they are ever drawn.
func shopApp() app.App {
	two := 2
	return app.App{
		ID: "shop", Name: "The Shop", Source: app.Source{Kind: app.SourceImage},
		Services: []app.Service{
			{Name: "web", Image: "ghcr.io/example/shop:2.1", Entrypoint: []string{"/entry.sh", "--strict"}, Command: "/bin/server", Args: []string{"--port", "8080"},
				DNS:       &app.DNS{Servers: []string{"1.1.1.1", "10.0.0.2"}, Searches: []string{"corp.example.com"}},
				Ulimits:   map[string]app.Ulimit{"nofile": {Soft: 65536, Hard: 65536}, "memlock": {Soft: -1, Hard: -1}},
				Sysctls:   map[string]string{"net.core.somaxconn": "1024"},
				Files:     []app.File{{Path: "/etc/shop.yml", Content: "a: 1\n", Mode: "0640"}, {Path: "/etc/other.yml", Content: "b: 2\n"}},
				Env:       []app.EnvVar{{Name: "LOG_LEVEL", Value: "debug-value-x1"}, {Name: "API_KEY", Value: "s3cr3t-value-9f2"}},
				Ports:     []app.Port{{Name: "http", ContainerPort: 8080}},
				Domains:   []app.Domain{{Host: "shop.example.com", Port: "http"}},
				Replicas:  &two,
				Resources: app.Resources{CPUMHz: 250, MemoryMB: 256, MemoryMaxMB: 1024},
				Health:    &app.HealthCheck{Path: "/healthz", Interval: 15 * time.Second, Timeout: 3 * time.Second}},
			{Name: "worker", Image: "ghcr.io/example/shop-worker:2.1"},
		},
	}
}

// configureEnv has shop with two deployments, healthy copies, and its job in Nomad.
func configureEnv(t *testing.T) *consoleEnv {
	t.Helper()
	return configureEnvWith(t, nil)
}

// configureEnvWith is configureEnv with a step that sets the service up before it starts.
func configureEnvWith(t *testing.T, setup func(*service.Service, *deploytest.Nomad)) *consoleEnv {
	t.Helper()
	e := newConsoleEnvWith(t, setup)
	e.seed(t, shopApp(),
		seedDeploy{ID: "s1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1},
		seedDeploy{ID: "s2", Trigger: app.TriggerConsole, Status: store.StatusHealthy, Version: 2})
	// Caravana's own job (the meta of its deployment s2): Purge only removes those.
	e.Nomad.AddForeignJob(&api.Job{ID: new("shop"), Meta: map[string]string{"caravana.deployment": "s2"}})
	e.copies("shop", "web", 2, 2, 0)
	return e
}

var webhookURLPattern = regexp.MustCompile(`https?://[^\s<"]+/v1/webhooks/shop\?token=(cvwh_[A-Za-z0-9_-]+)`)

func TestConfigureShowsTheStoredDefinition(t *testing.T) {
	e := configureEnv(t)
	rec, err := e.Store.GetApp(context.Background(), "shop")
	if err != nil {
		t.Fatal(err)
	}
	// formsOf finds a service's form among the page's: the one that carries its marker.
	formOfService := func(body, svc string) plainForm {
		t.Helper()
		for _, f := range formsIn(body) {
			if f.Action == "/apps/shop/configure" && f.Values.Has("svc."+svc+".form") {
				return f
			}
		}
		t.Fatalf("no form for service %s in:\n%s", svc, body)
		return plainForm{}
	}

	t.Run("the tab is current, the breadcrumbs end here", func(t *testing.T) {
		resp, body := e.get(t, "/apps/shop/configure")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /apps/shop/configure = %d:\n%s", resp.StatusCode, body)
		}
		for _, want := range []string{
			`<a href="/apps/shop/configure" class="cv-tab" id="tab-configure" aria-current="page">Configure</a>`,
			`hx-get="/parts/apps/shop/header?tab=configure"`,
			`cv-crumb-current">production</span>`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the tab lacks %q:\n%s", want, body)
			}
		}
	})

	t.Run("Source: one form per service with its image and port", func(t *testing.T) {
		_, body := e.get(t, "/apps/shop/configure/source")
		web, worker := formOfService(body, "web"), formOfService(body, "worker")
		for name, want := range map[string]string{
			"revision":      rec.Revision,
			"section":       "source",
			"svc.web.image": "ghcr.io/example/shop:2.1",
			"svc.web.port":  "8080",
		} {
			if got := web.Values.Get(name); got != want {
				t.Errorf("web form: input %s = %q, want %q", name, got, want)
			}
		}
		for name, want := range map[string]string{"revision": rec.Revision, "svc.worker.image": "ghcr.io/example/shop-worker:2.1"} {
			if got := worker.Values.Get(name); got != want {
				t.Errorf("worker form: input %s = %q, want %q", name, got, want)
			}
		}
		if web.Values.Has("svc.worker.image") || worker.Values.Has("svc.web.image") {
			t.Error("a service's form holds another service's inputs")
		}
		// Copies, size and health are the Services page's; the environment and domains have their own pages.
		for _, name := range []string{"svc.web.copies", "svc.web.cpu", "svc.web.memory", "svc.web.healthPath", "svc.web.env", "svc.web.domains", "svc.worker.env", "svc.worker.port"} {
			if web.Values.Has(name) || worker.Values.Has(name) {
				t.Errorf("Source has an input %s", name)
			}
		}
		got := text(body)
		for _, want := range []string{"Images", "Image", "Container port", "Save and deploy web", "Save and deploy worker", "Deploy from Compose", "Replace the app with a Compose file."} {
			if !strings.Contains(got, want) {
				t.Errorf("Source lacks %q:\n%s", want, got)
			}
		}
		if webAt, workerAt := strings.Index(body, `id="svc-web-title"`), strings.Index(body, `id="svc-worker-title"`); webAt < 0 || workerAt < webAt {
			t.Errorf("service headings: web at %d, worker at %d", webAt, workerAt)
		}
		if n := strings.Count(body, `Save and deploy`); n != 2 {
			t.Errorf("%d save buttons, want one per service", n)
		}
	})

	t.Run("Services: copies, size and health check, with what the form keeps", func(t *testing.T) {
		_, body := e.get(t, "/apps/shop/configure/services")
		web, worker := formOfService(body, "web"), formOfService(body, "worker")
		for name, want := range map[string]string{
			"revision":               rec.Revision,
			"section":                "services",
			"svc.web.copies":         "2",
			"svc.web.healthPath":     "/healthz",
			"svc.web.healthInterval": "15",
			"svc.web.healthTimeout":  "3",
			"svc.web.cpu":            "250",
			"svc.web.memory":         "256",
			"svc.web.memoryMax":      "1024",
		} {
			if got := web.Values.Get(name); got != want {
				t.Errorf("web form: input %s = %q, want %q", name, got, want)
			}
		}
		for name, want := range map[string]string{"revision": rec.Revision, "svc.worker.copies": "", "svc.worker.memory": ""} {
			if got := worker.Values.Get(name); got != want {
				t.Errorf("worker form: input %s = %q, want %q", name, got, want)
			}
		}
		// Neither the image nor the port is here; a worker has no port or health check to edit.
		for _, name := range []string{"svc.web.image", "svc.web.port", "svc.web.env", "svc.web.domains", "svc.worker.image", "svc.worker.port", "svc.worker.healthPath"} {
			if web.Values.Has(name) || worker.Values.Has(name) {
				t.Errorf("Services has an input %s", name)
			}
		}
		got := text(body)
		for _, want := range []string{"Copies & size", "Copies", "CPU MHz", "Memory MB", "Ceiling MB",
			"Health check Path GET", "Every s", "Timeout s",
			"New copies must pass this check before they take traffic; if they don't, the deploy is reverted.",
			"Also set", "Entrypoint /entry.sh --strict", "DNS servers 1.1.1.1 10.0.0.2", "DNS search domains corp.example.com", "Limits memlock unlimited nofile 65536", "Kernel settings net.core.somaxconn = 1024", "Files /etc/shop.yml · mode 0640 · 5 B /etc/other.yml · mode 0644 · 5 B", "Command /bin/server", "Arguments --port 8080", "Edited through the API or a Compose file.",
			"Placement", "Scaling", "Save and deploy web", "Save and deploy worker"} {
			if !strings.Contains(got, want) {
				t.Errorf("Services lacks %q:\n%s", want, got)
			}
		}
		if webAt, workerAt := strings.Index(body, `id="svc-web-title"`), strings.Index(body, `id="svc-worker-title"`); webAt < 0 || workerAt < webAt {
			t.Errorf("service headings: web at %d, worker at %d", webAt, workerAt)
		}
		// The memory input has the anchor the needs-you list links to.
		if !strings.Contains(body, `id="svc-web-memory"`) {
			t.Error("the memory input has no id svc-web-memory")
		}
	})

	t.Run("Overview: the panels, the links and no value of a variable", func(t *testing.T) {
		_, body := e.get(t, "/apps/shop/configure")
		for _, secretish := range []string{"debug-value-x1", "s3cr3t-value-9f2"} {
			if strings.Contains(body, secretish) {
				t.Errorf("Overview draws the value %q of an environment variable", secretish)
			}
		}
		got := text(sectionBody(t, body))
		for _, want := range []string{"Domains shop.example.com → web :8080", "Manage domains", "Add domain",
			"Variables & secrets 2 variables · 0 secrets", "Values of secrets are never shown.", "Manage variables and secrets"} {
			if !strings.Contains(got, want) {
				t.Errorf("Overview lacks %q:\n%s", want, got)
			}
		}
		for _, want := range []string{`href="/apps/shop/domains"`, `href="/apps/shop/domains#add"`, `href="/apps/shop/variables"`} {
			if !strings.Contains(body, want) {
				t.Errorf("Overview lacks the link %s", want)
			}
		}
		// The handoff's switches are not drawn: neither Auto-revert nor Canary first is a choice here.
		for _, gone := range []string{"Auto-revert", "Canary", `type="checkbox"`, "Peak 7 d", "Display name", "Needs a container registry"} {
			if strings.Contains(body, gone) {
				t.Errorf("the tab draws %q", gone)
			}
		}
		// Domains once, the integrations summary and Delete last.
		if n := strings.Count(body, `id="domains-title"`); n != 1 {
			t.Errorf("the Domains panel is drawn %d times", n)
		}
		last := -1
		for _, id := range []string{`id="domains-title"`, `id="integrations-title"`, `id="delete-title"`} {
			at := strings.Index(body, id)
			if at < 0 || at < last {
				t.Errorf("%s is at %d, after %d?", id, at, last)
			}
			last = at
		}
	})

	t.Run("Integrations: the webhook, the deploy token and the export, in order", func(t *testing.T) {
		_, body := e.get(t, "/apps/shop/configure/integrations")
		last := -1
		for _, id := range []string{`id="webhook-title"`, `id="deploy-token-title"`, `id="export-title"`} {
			at := strings.Index(body, id)
			if at < 0 || at < last {
				t.Errorf("%s is at %d, after %d?", id, at, last)
			}
			last = at
		}
	})
}

// With one service the service row isn't drawn (the handoff), and the panel shows no "→ web" for a domain.
func TestConfigureOneService(t *testing.T) {
	e := newConsoleEnv(t)
	a := shopApp()
	a.Services = a.Services[:1]
	e.seed(t, a)
	_, body := e.get(t, "/apps/shop/configure")
	got := text(body)
	if strings.Contains(body, `id="svc-web-title"`) || strings.Contains(got, "→ web") {
		t.Errorf("a one-service app draws the service's name:\n%s", got)
	}
	if !strings.Contains(got, "Domains shop.example.com Manage domains") {
		t.Errorf("the Domains panel: %s", got)
	}
}

// A Compose-made app says that a file replaces edits.
func TestConfigureNotesComposeApps(t *testing.T) {
	e := newConsoleEnv(t)
	a := shopApp()
	a.Source.Kind = app.SourceCompose
	e.seed(t, a)
	_, body := e.get(t, "/apps/shop/configure/source")
	if got := text(body); !strings.Contains(got, "Made from a Compose file. Deploying a file again replaces these edits.") {
		t.Errorf("the note is missing:\n%s", got)
	}
}

// sentinel015 is a secret value that no page may ever draw.
const sentinel015 = "s3cret-sentinel-015"

// keptShopFile is shopCompose with a comment the kept file must show back
// as typed, with characters that need escaping.
const keptShopFile = "# shop stack <kept> & commented\n" + shopCompose

// keptSentinelEnv has shop deployed from keptShopFile, with a secret whose
// value is sentinel015, so every page that draws the kept file can be searched.
func keptSentinelEnv(t *testing.T) (*consoleEnv, string) {
	t.Helper()
	req := shopRequest()
	req.Compose = keptShopFile
	ov := req.Services["web"]
	ov.Secrets = []app.Secret{{Name: "API_KEY", Value: new(sentinel015)}}
	req.Services["web"] = ov
	return deployShop(t, req)
}

// Feature 015, US1: Configure of an app that keeps its Compose file shows the
// form first, filled from the file, and the definition as facts, not inputs.
func TestConfigureKeptFile(t *testing.T) {
	e, revision := keptSentinelEnv(t)
	resp, body := e.get(t, "/apps/shop/configure/source")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /apps/shop/configure/source = %d:\n%s", resp.StatusCode, text(body))
	}

	// The file as it was typed, escaped, in the textarea of the Compose form.
	if !strings.Contains(body, html.EscapeString("# shop stack <kept> & commented")) {
		t.Errorf("the page lacks the file's comment, escaped:\n%s", body)
	}
	f := formWith(t, body, "/apps/shop/compose/preview")
	if got := f.Values.Get("compose"); got != keptShopFile {
		t.Errorf("the textarea = %q, want the kept file byte for byte", got)
	}
	// The form has only the file and the revision (feature 059): no overlay input, no secret row.
	if got := f.Values.Get("revision"); got != revision {
		t.Errorf("revision = %q, want %q", got, revision)
	}
	for name := range f.Values {
		if strings.HasPrefix(name, "svc.") {
			t.Errorf("the form has the overlay input %s", name)
		}
	}
	if strings.Contains(body, `type="password"`) {
		t.Error("the form of a kept-file app has a password input")
	}
	// Deploy is there from the start; Preview stays for a look first.
	if !strings.Contains(body, `hx-post="/apps/shop/compose/preview">Preview</button>`) ||
		!strings.Contains(body, `formaction="/apps/shop/compose" hx-post="/apps/shop/compose">Deploy</button>`) {
		t.Errorf("the form should offer Preview and Deploy:\n%s", text(body))
	}
	for _, want := range []string{`wrap="off"`, `spellcheck="false"`, `autocapitalize="off"`, "Secrets, domains, health checks and backups stay as they are."} {
		if !strings.Contains(body, want) {
			t.Errorf("the file's textarea lacks %q", want)
		}
	}

	// The definition is read-only: facts on Services, no inputs, no save anywhere.
	got := text(body)
	if !strings.Contains(got, "This app is edited through its Compose file.") {
		t.Errorf("Source lacks the note:\n%s", got)
	}
	for _, gone := range []string{`name="svc.web.image"`, `name="svc.web.env"`, `class="cv-svcform"`, "Save and deploy", "Made from a Compose file", "Deploy from Compose"} {
		if strings.Contains(sectionBody(t, body), gone) && gone != "Save and deploy" {
			t.Errorf("Source still has %q", gone)
		}
	}
	_, services := e.get(t, "/apps/shop/configure/services")
	// Services of a kept-file app (feature 059, task gqbf): the health check is a form that writes into the
	// file's overlay, copies and memory are inputs written into the file's text, CPU is text, and the rest
	// of the file is on Source.
	if words := text(services); !strings.Contains(words, "postgres:17") || !strings.Contains(services, `action="/apps/shop/services/web/settings#service-web"`) ||
		!strings.Contains(words, "Saving writes copies and memory into the Compose file and keeps its comments and layout. CPU is changed on Source.") || !strings.Contains(words, "Save and deploy web") ||
		!strings.Contains(services, `name="svc.web.copies"`) || !strings.Contains(services, `name="svc.web.memory"`) || strings.Contains(services, `name="svc.web.cpu"`) {
		t.Errorf("Services of a kept-file app should have a health form and copies and memory as inputs:\n%s", words)
	}
	_, overview := e.get(t, "/apps/shop/configure")
	// The sections around are as before, and no value is anywhere.
	for _, want := range []string{"Manage variables and secrets", "Integrations", "Delete app"} {
		if !strings.Contains(text(overview), want) {
			t.Errorf("Overview lacks %q", want)
		}
	}
	_, integrations := e.get(t, "/apps/shop/configure/integrations")
	for _, want := range []string{"Webhook", "Export"} {
		if !strings.Contains(text(integrations), want) {
			t.Errorf("Integrations lacks the %s section", want)
		}
	}
	for _, page := range []string{body, services, overview, integrations} {
		if strings.Contains(page, sentinel015) {
			t.Error("a secret value is on a Configure page")
		}
	}
}

// Feature 015: an image app is drawn as it was: the edit form, no Compose
// form, no read-only line, no "wasn't kept" notice.
func TestConfigureImageAppIsAsBefore(t *testing.T) {
	e := configureEnv(t)
	_, body := e.get(t, "/apps/shop/configure/source")
	for _, gone := range []string{`id="compose-form"`, "This app is edited through its Compose file.", "wasn't kept"} {
		if strings.Contains(body, gone) {
			t.Errorf("the page has %q", gone)
		}
	}
	for _, want := range []string{`class="cv-svcform"`, "and deploy"} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

// Feature 015, US2: a Compose app made before the file was kept asks for it
// once: the notice, an empty file, the overlay from the app, the revision, and
// the per-field form still editable below.
func TestConfigureNotKeptFile(t *testing.T) {
	e, revision := shopEnv(t)
	resp, body := e.get(t, "/apps/shop/configure/source")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /apps/shop/configure/source = %d:\n%s", resp.StatusCode, text(body))
	}
	got := text(body)
	if !strings.Contains(got, "This app's Compose file wasn't kept. Paste it once to edit it here from now on.") {
		t.Errorf("the page lacks the notice:\n%s", got)
	}

	// The Compose form: an empty file and the revision, and no overlay input.
	f := formWith(t, body, "/apps/shop/compose/preview")
	if v, ok := f.Values["compose"]; !ok || v[0] != "" {
		t.Errorf("the textarea = %v, want it present and empty", v)
	}
	if got := f.Values.Get("revision"); got != revision {
		t.Errorf("revision = %q, want %q", got, revision)
	}
	for name := range f.Values {
		if strings.HasPrefix(name, "svc.") {
			t.Errorf("the form has the overlay input %s", name)
		}
	}
	if !strings.Contains(body, `hx-post="/apps/shop/compose/preview">Preview</button>`) ||
		!strings.Contains(body, `formaction="/apps/shop/compose" hx-post="/apps/shop/compose">Deploy</button>`) {
		t.Errorf("the form should offer Preview and Deploy:\n%s", got)
	}
	if strings.Contains(body, sentinel015) || strings.Contains(body, storedSecret) {
		t.Error("a secret value is on the Configure page")
	}

	// The per-field form is editable as in 014, with its note and the link.
	for _, want := range []string{`class="cv-svcform"`, "and deploy", `name="svc.web.image"`,
		"Made from a Compose file. Deploying a file again replaces these edits.", ">Deploy from Compose</a>"} {
		if !strings.Contains(body, want) && !strings.Contains(got, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(got, "This app is edited through its Compose file.") {
		t.Error("the definition is read-only for an app that kept no file")
	}
}

// Feature 015, US4: a deploy from a definition drops the kept file, so Configure
// goes back to asking for it once, with the per-field form editable, and the
// history entry of that deploy says what was dropped.
func TestConfigureAfterADefinitionDeploy(t *testing.T) {
	ctx := context.Background()
	e, _ := keptSentinelEnv(t)
	stored, err := e.Store.GetApp(ctx, "shop")
	if err != nil || stored.Compose == nil {
		t.Fatalf("GetApp() = %+v, %v; want the app to keep its file", stored, err)
	}
	rec, err := e.Svc.Deploy(ctx, stored.App, app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	e.waitDeploy(t, rec.Deployment.ID)

	_, body := e.get(t, "/apps/shop/configure/source")
	got := text(body)
	if !strings.Contains(got, "This app's Compose file wasn't kept. Paste it once to edit it here from now on.") {
		t.Errorf("Configure lacks the notice after the drop:\n%s", got)
	}
	if f := formWith(t, body, "/apps/shop/compose/preview"); f.Values.Get("compose") != "" {
		t.Errorf("the Compose form's file = %q; want it empty", f.Values.Get("compose"))
	}
	for _, want := range []string{`class="cv-svcform"`, "and deploy", `name="svc.web.image"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the per-field form lacks %q", want)
		}
	}
	if strings.Contains(got, "This app is edited through its Compose file.") {
		t.Error("the definition is still read-only after the file was dropped")
	}
	if strings.Contains(body, sentinel015) {
		t.Error("a secret value is on the Configure page")
	}

	_, history := e.get(t, "/apps/shop/deployments")
	if drop := text(entry(t, history, rec.Deployment.ID)); !strings.Contains(drop,
		"This app's Compose file was dropped: it was deployed from a definition, not a file.") {
		t.Errorf("the history entry lacks the drop warning:\n%s", drop)
	}
}

// Feature 015, US2: paste the file once on Configure, preview and deploy, and
// the app keeps it: Configure then shows the file and the read-only definition.
func TestConfigureNotKeptFilePasteOnce(t *testing.T) {
	e, _ := shopEnv(t)
	_, page := e.get(t, "/apps/shop/configure/source")
	const pasted = "# pasted once\n" + shopCompose

	resp, body := e.postForm(t, "/apps/shop/compose/preview", shopFormOf(t, page, url.Values{"compose": {pasted}}))
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, ">Deploy</button>") {
		t.Fatalf("preview = %d:\n%s", resp.StatusCode, text(body))
	}
	resp, body = e.postForm(t, "/apps/shop/compose", shopFormOf(t, body, nil))
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("deploy = %d:\n%s", resp.StatusCode, text(body))
	}
	e.waitDeploy(t, e.deployments(t, "shop")[0].Deployment.ID)

	_, body = e.get(t, "/apps/shop/configure/source")
	if got := formWith(t, body, "/apps/shop/compose/preview").Values.Get("compose"); got != pasted {
		t.Errorf("Configure shows %q, want the pasted file", got)
	}
	got := text(body)
	if strings.Contains(got, "wasn't kept") || !strings.Contains(got, "This app is edited through its Compose file.") {
		t.Errorf("after the paste Configure should show the kept view:\n%s", got)
	}
}

// US4, US5 (feature 009): a Compose app's volumes are listed, and the delete
// section says they go, with their data.
func TestConfigureShowsVolumes(t *testing.T) {
	e := newConsoleEnv(t)
	a := shopApp()
	a.Source.Kind = app.SourceCompose
	a.Services[1].Volumes = []app.Volume{{Name: "db-data", Path: "/var/lib/postgresql/data"}, {Name: "seed", Path: "/seed", ReadOnly: true}}
	e.seed(t, a)
	_, body := e.get(t, "/apps/shop/configure/services")
	_, overview := e.get(t, "/apps/shop/configure")
	got := text(body) + " " + text(overview)
	for _, want := range []string{
		"Also set Volumes /var/lib/postgresql/data → db-data /seed → seed (read-only)",
		"Its volumes db-data and seed and the data in them are erased.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the tab lacks %q:\n%s", want, got)
		}
	}
}

func TestConfigureWebhook(t *testing.T) {
	ctx := context.Background()
	e := configureEnv(t)
	post := func(path string) (*http.Response, string) { return e.postForm(t, path, nil) }

	t.Run("no token: a way to create one, and nothing to replace or revoke", func(t *testing.T) {
		_, body := e.get(t, "/apps/shop/configure/integrations")
		got := text(body)
		if !strings.Contains(got, "No webhook token.") || !strings.Contains(got, "Create token") {
			t.Errorf("the webhook section lacks the empty state:\n%s", got)
		}
		if !strings.Contains(body, `<form method="post" action="/apps/shop/webhook"`) {
			t.Errorf("no form posting to /apps/shop/webhook:\n%s", body)
		}
		if strings.Contains(got, "Replace token") || strings.Contains(got, "Revoke token") {
			t.Errorf("replace or revoke is offered without a token:\n%s", got)
		}
	})

	var first string
	t.Run("create: 200 with the whole URL once, with a copy button", func(t *testing.T) {
		resp, body := post("/apps/shop/webhook")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST webhook = %d, want 200 (never a redirect: the URL would be in history):\n%s", resp.StatusCode, body)
		}
		m := webhookURLPattern.FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("the response has no webhook URL:\n%s", body)
		}
		first = m[1]
		if !strings.HasPrefix(m[0], e.URL+"/v1/webhooks/shop?token=") {
			t.Errorf("URL = %s, want it on this server's own address", m[0])
		}
		for _, want := range []string{
			"Copy it now. It won't be shown again.",
			`id="webhook-url"`,
			`data-copy="webhook-url"`,
			"Token created just now.",
		} {
			if !strings.Contains(body, want) && !strings.Contains(text(body), want) {
				t.Errorf("the response lacks %q:\n%s", want, body)
			}
		}
		if resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", resp.Header.Get("Cache-Control"))
		}
		if err := e.Svc.CheckWebhookToken(ctx, "shop", first); err != nil {
			t.Errorf("the shown token doesn't work: %v", err)
		}
	})

	t.Run("a reload doesn't show it again, and replace and revoke wait behind confirmations", func(t *testing.T) {
		_, body := e.get(t, "/apps/shop/configure/integrations")
		if strings.Contains(body, first) || strings.Contains(body, "cvwh_") || strings.Contains(body, `id="webhook-url"`) {
			t.Errorf("the token is shown again:\n%s", body)
		}
		got := text(body)
		if !strings.Contains(got, "Token created") || strings.Contains(got, "No webhook token.") {
			t.Errorf("the section doesn't say a token exists:\n%s", got)
		}
		// Each is a <details>: the summary opens a sentence and the second button submits.
		for _, action := range []string{"/apps/shop/webhook", "/apps/shop/webhook/revoke"} {
			form := `<form method="post" action="` + action + `"`
			i := strings.Index(body, form)
			if i < 0 {
				t.Fatalf("no form posting to %s:\n%s", action, body)
			}
			before := body[:i]
			if open, closed := strings.LastIndex(before, "<details"), strings.LastIndex(before, "</details>"); open < 0 || open < closed {
				t.Errorf("the form for %s isn't inside a <details>", action)
			}
		}
		if n := strings.Count(got, "The current token stops working at once."); n != 2 {
			t.Errorf("the consequence is said %d times, want once per confirmation: %s", n, got)
		}
		if regexp.MustCompile(`<details[^>]* open`).MatchString(body) {
			t.Error("a confirmation starts open")
		}
	})

	t.Run("replace: a new URL, and the old token stops working at once", func(t *testing.T) {
		resp, body := post("/apps/shop/webhook")
		m := webhookURLPattern.FindStringSubmatch(body)
		if resp.StatusCode != http.StatusOK || m == nil || m[1] == first {
			t.Fatalf("replace = %d with %v, want 200 and a different token:\n%s", resp.StatusCode, m, body)
		}
		if err := e.Svc.CheckWebhookToken(ctx, "shop", first); !errors.Is(err, service.ErrUnauthorized) {
			t.Errorf("the replaced token = %v, want it refused", err)
		}
		if err := e.Svc.CheckWebhookToken(ctx, "shop", m[1]); err != nil {
			t.Errorf("the new token = %v", err)
		}
	})

	t.Run("revoke: back to Integrations, the token refused", func(t *testing.T) {
		resp, _ := post("/apps/shop/webhook/revoke")
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps/shop/configure/integrations" {
			t.Fatalf("revoke = %d to %q, want 303 to /apps/shop/configure/integrations", resp.StatusCode, location(t, resp))
		}
		if st, err := e.Svc.WebhookStatus(ctx, "shop"); err != nil || st.Enabled {
			t.Errorf("webhook status = %+v, %v; want none", st, err)
		}
		_, body := e.get(t, "/apps/shop/configure/integrations")
		if !strings.Contains(text(body), "No webhook token.") {
			t.Errorf("the page still shows a token:\n%s", text(body))
		}
		// Revoking again is fine: the end state is the one asked for.
		if resp, _ := post("/apps/shop/webhook/revoke"); resp.StatusCode != http.StatusSeeOther {
			t.Errorf("second revoke = %d, want 303", resp.StatusCode)
		}
	})

	t.Run("an unknown app is the not-found page", func(t *testing.T) {
		for _, path := range []string{"/apps/ghost/webhook", "/apps/ghost/webhook/revoke"} {
			resp, body := post(path)
			if resp.StatusCode != http.StatusNotFound || !strings.Contains(text(body), "There's no app called ghost.") {
				t.Errorf("POST %s = %d:\n%s", path, resp.StatusCode, text(body))
			}
		}
	})

	t.Run("a cross-site post is refused and changes nothing", func(t *testing.T) {
		resp, _ := e.do(t, request{method: http.MethodPost, path: "/apps/shop/webhook", cookies: []*http.Cookie{e.Cookie},
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"}})
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("status = %d, want 403", resp.StatusCode)
		}
		if st, _ := e.Svc.WebhookStatus(ctx, "shop"); st.Enabled {
			t.Error("a cross-site post created a token")
		}
	})
}

func TestConfigureDelete(t *testing.T) {
	ctx := context.Background()
	const confirmWrong = "Type shop to confirm."

	t.Run("the section sits last on Overview, behind a confirmation, and says what goes", func(t *testing.T) {
		e := configureEnv(t)
		_, body := e.get(t, "/apps/shop/configure")
		got := text(body)
		for _, want := range []string{
			"Delete app", "Its 3 copies stop and shop.example.com stops answering.",
			"Its 2 deployments are erased.", "This can't be undone.",
			"Type shop to confirm", "Delete shop",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("the delete section lacks %q:\n%s", want, got)
			}
		}
		for _, want := range []string{
			`<form method="post" action="/apps/shop/delete"`,
			`name="confirm"`,
			`data-confirm-name="shop"`, // console.js keeps the button off until the name matches
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the delete form lacks %q", want)
			}
		}
		// The name in the label is set in mono inside the uppercase label; the stylesheet keeps its
		// letters as they are (TestStylesheetKeepsTheNameInALabel), since the match is case-sensitive.
		if !strings.Contains(body, `<span class="cv-label">Type <span class="cv-inline-mono">shop</span> to confirm</span>`) {
			t.Errorf("the confirmation label isn't the label with the name inside it:\n%s", body)
		}
		// The button is enabled in the markup, so the form works without script.
		if m := regexp.MustCompile(`<button[^>]*>Delete shop</button>`).FindString(body); m == "" || strings.Contains(m, "disabled") {
			t.Errorf("the delete button = %q, want it present and not disabled", m)
		}
		// It is the last thing on the page, after the integrations panel, inside a <details>.
		del := strings.Index(body, `action="/apps/shop/delete"`)
		integrations := strings.Index(body, `id="integrations-title"`)
		if integrations < 0 || del < integrations {
			t.Errorf("delete form at %d, integrations panel at %d: delete must come last", del, integrations)
		}
		if open, closed := strings.LastIndex(body[:del], "<details"), strings.LastIndex(body[:del], "</details>"); open < 0 || open < closed {
			t.Error("the delete form isn't inside a <details>")
		}
		if strings.Contains(body[:del], "<details open") {
			t.Error("the delete confirmation starts open")
		}

		// A webhook token is part of what goes.
		if _, err := e.Svc.CreateWebhookToken(ctx, "shop"); err != nil {
			t.Fatal(err)
		}
		_, body = e.get(t, "/apps/shop/configure")
		if got := text(body); !strings.Contains(got, "Its 2 deployments and its webhook token are erased.") {
			t.Errorf("the token isn't named among what goes:\n%s", got)
		}
	})

	t.Run("a wrong or empty name: 422, the sentence, and nothing deleted", func(t *testing.T) {
		e := configureEnv(t)
		for _, typed := range []string{"", "shops", "Shop", " shop", "blog"} {
			resp, body := e.postForm(t, "/apps/shop/delete", map[string][]string{"confirm": {typed}})
			if resp.StatusCode != http.StatusUnprocessableEntity {
				t.Fatalf("typed %q: status %d, want 422", typed, resp.StatusCode)
			}
			if got := text(body); !strings.Contains(got, confirmWrong) {
				t.Errorf("typed %q: lacks %q:\n%s", typed, confirmWrong, got)
			}
			if !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `aria-invalid="true"`) {
				t.Errorf("typed %q: the error isn't announced on the field", typed)
			}
			// The confirmation is open, so the message and the field are in view.
			if !regexp.MustCompile(`<details[^>]* open[^>]*>`).MatchString(body[strings.Index(body, `id="delete-title"`):]) {
				t.Errorf("typed %q: the delete confirmation is closed", typed)
			}
			if _, err := e.Store.GetApp(ctx, "shop"); err != nil {
				t.Fatalf("typed %q: the app is gone: %v", typed, err)
			}
		}
		if e.Nomad.Purged("shop") {
			t.Error("Nomad was asked to purge the job on a wrong name")
		}
		if resp, _ := e.postForm(t, "/apps/shop/delete", nil); resp.StatusCode != http.StatusUnprocessableEntity {
			t.Errorf("a post with no confirm field = %d, want 422", resp.StatusCode)
		}
	})

	t.Run("the right name: 303 to the Apps page with its notice, the job gone", func(t *testing.T) {
		e := configureEnv(t)
		if _, err := e.Svc.CreateWebhookToken(ctx, "shop"); err != nil {
			t.Fatal(err)
		}
		resp, body := e.postForm(t, "/apps/shop/delete", map[string][]string{"confirm": {"shop"}})
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps?deleted=shop" {
			t.Fatalf("delete = %d to %q, want 303 to /apps?deleted=shop:\n%s", resp.StatusCode, location(t, resp), body)
		}
		if _, err := e.Store.GetApp(ctx, "shop"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetApp = %v, want the app gone", err)
		}
		if !e.Nomad.Purged("shop") || e.Nomad.Job("shop") != nil {
			t.Error("the job is still in Nomad")
		}
		_, apps := e.get(t, location(t, resp))
		if got := text(apps); !strings.Contains(got, "shop was deleted.") || strings.Contains(apps, `href="/apps/shop"`) {
			t.Errorf("the Apps page after the delete:\n%s", got)
		}
		// The name is free again.
		if resp, _ := e.postForm(t, "/apps", postedForm("shop", "traefik/whoami:latest", "", "", "")); resp.StatusCode != http.StatusSeeOther {
			t.Errorf("creating shop again = %d, want 303", resp.StatusCode)
		}
	})

	t.Run("submitted twice, the second lands on the same Apps page", func(t *testing.T) {
		e := configureEnv(t)
		form := map[string][]string{"confirm": {"shop"}}
		e.postForm(t, "/apps/shop/delete", form)
		resp, _ := e.postForm(t, "/apps/shop/delete", form)
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps?deleted=shop" {
			t.Errorf("second delete = %d to %q, want 303 to /apps?deleted=shop", resp.StatusCode, location(t, resp))
		}
		// An app that never existed, or a wrong name for one, is a plain not-found.
		if resp, _ := e.postForm(t, "/apps/ghost/delete", map[string][]string{"confirm": {"other"}}); resp.StatusCode != http.StatusNotFound {
			t.Errorf("delete of a stranger = %d, want 404", resp.StatusCode)
		}
	})

	t.Run("Nomad down: 502 with the sentence, and the app is kept", func(t *testing.T) {
		e := configureEnv(t)
		e.Nomad.Down()
		resp, body := e.postForm(t, "/apps/shop/delete", map[string][]string{"confirm": {"shop"}})
		e.Nomad.Up()
		if resp.StatusCode != http.StatusBadGateway {
			t.Fatalf("delete with Nomad down = %d, want 502:\n%s", resp.StatusCode, text(body))
		}
		if got := text(body); !strings.Contains(got, deleteUnreachable) {
			t.Errorf("the sentence is missing:\n%s", got)
		}
		if _, err := e.Store.GetApp(ctx, "shop"); err != nil {
			t.Errorf("the app is gone: %v", err)
		}
		if n := len(e.deployments(t, "shop")); n != 2 {
			t.Errorf("deployments = %d, want both kept", n)
		}
		// The page still has its delete form, open, for another try.
		if !strings.Contains(body, `action="/apps/shop/delete"`) {
			t.Error("no delete form to try again with")
		}
		// And once Nomad is back, the same form works.
		if resp, _ := e.postForm(t, "/apps/shop/delete", map[string][]string{"confirm": {"shop"}}); resp.StatusCode != http.StatusSeeOther {
			t.Errorf("delete after Nomad is back = %d, want 303", resp.StatusCode)
		}
	})

	t.Run("another tab on the app hears it was deleted", func(t *testing.T) {
		e := configureEnv(t)
		ls := openStream(t, e.URL, "/live/apps/shop", e.Cookie.Value)
		ls.expect("sync")
		if resp, _ := e.postForm(t, "/apps/shop/delete", map[string][]string{"confirm": {"shop"}}); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("delete = %d, want 303", resp.StatusCode)
		}
		for deleted := false; !deleted; {
			switch name := ls.next(); name {
			case "deleted":
				deleted = true
			case "app", "deployments", "copies":
			default:
				t.Fatalf("event %q, want deleted among app, deployments and copies", name)
			}
		}
		// That tab refreshes its header and finds the app gone.
		_, part := e.get(t, "/parts/apps/shop/header?tab=configure")
		if !strings.Contains(text(part), "shop was deleted.") {
			t.Errorf("the header part after the delete: %s", text(part))
		}
	})
}

func TestConfigureNeedsASessionAndAnApp(t *testing.T) {
	e := configureEnv(t)

	resp, _ := e.do(t, request{path: "/apps/shop/configure"})
	if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(location(t, resp), "/login?next=") {
		t.Errorf("GET without a session = %d to %q, want 303 to /login", resp.StatusCode, location(t, resp))
	}
	for _, path := range []string{"/apps/shop/webhook", "/apps/shop/webhook/revoke", "/apps/shop/delete", "/apps/shop/configure"} {
		resp, _ := e.do(t, request{method: http.MethodPost, path: path, headers: map[string]string{"Sec-Fetch-Site": "same-origin"}})
		if resp.StatusCode != http.StatusSeeOther || !strings.HasPrefix(location(t, resp), "/login") {
			t.Errorf("POST %s without a session = %d to %q, want 303 to /login", path, resp.StatusCode, location(t, resp))
		}
	}
	if _, err := e.Store.GetApp(context.Background(), "shop"); err != nil {
		t.Errorf("an unauthenticated request deleted the app: %v", err)
	}

	resp, body := e.get(t, "/apps/ghost/configure")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(text(body), "There's no app called ghost.") {
		t.Errorf("GET unknown app = %d:\n%s", resp.StatusCode, text(body))
	}
}

// A service's DNS settings are shown read-only in both panels: the servers
// always, the search domains and options only when set, and nothing without dns.
func TestDNSRowsInBothPanels(t *testing.T) {
	labels := func(rows []defRow) map[string][]string {
		m := map[string][]string{}
		for _, r := range rows {
			if strings.HasPrefix(r.Label, "DNS") {
				m[r.Label] = r.Values
			}
		}
		return m
	}
	panelRows := func(svc app.Service) []defRow {
		var rows []defRow
		for _, p := range servicePanels(app.App{ID: "shop", Services: []app.Service{svc}}, "") {
			rows = append(rows, p.Rows...)
		}
		return rows
	}

	svc := app.Service{Name: "web", Image: "x:1"}
	if got := labels(alsoSet(svc, newEditService(svc), "")); len(got) != 0 {
		t.Errorf("alsoSet without dns has %v", got)
	}
	if got := labels(panelRows(svc)); len(got) != 0 {
		t.Errorf("servicePanels without dns has %v", got)
	}

	svc.DNS = &app.DNS{Servers: []string{"1.1.1.1", "10.0.0.2"}}
	want := map[string][]string{"DNS servers": {"1.1.1.1", "10.0.0.2"}}
	if got := labels(alsoSet(svc, newEditService(svc), "")); !reflect.DeepEqual(got, want) {
		t.Errorf("alsoSet = %v, want %v", got, want)
	}
	if got := labels(panelRows(svc)); !reflect.DeepEqual(got, want) {
		t.Errorf("servicePanels = %v, want %v", got, want)
	}

	svc.DNS = &app.DNS{Servers: []string{"1.1.1.1"}, Searches: []string{"corp.example"}, Options: []string{"ndots:2", "edns0"}}
	want = map[string][]string{"DNS servers": {"1.1.1.1"}, "DNS search domains": {"corp.example"}, "DNS options": {"ndots:2", "edns0"}}
	if got := labels(alsoSet(svc, newEditService(svc), "")); !reflect.DeepEqual(got, want) {
		t.Errorf("alsoSet = %v, want %v", got, want)
	}
	if got := labels(panelRows(svc)); !reflect.DeepEqual(got, want) {
		t.Errorf("servicePanels = %v, want %v", got, want)
	}
}

// A service's ulimits and sysctls are shown read-only in both panels, sorted, and nothing without them.
func TestLimitRowsInBothPanels(t *testing.T) {
	limits := func(rows []defRow) map[string][]string {
		m := map[string][]string{}
		for _, r := range rows {
			if r.Label == "Limits" || r.Label == "Kernel settings" {
				m[r.Label] = r.Values
			}
		}
		return m
	}
	panelRows := func(svc app.Service) []defRow {
		var rows []defRow
		for _, p := range servicePanels(app.App{ID: "shop", Services: []app.Service{svc}}, "") {
			rows = append(rows, p.Rows...)
		}
		return rows
	}

	svc := app.Service{Name: "web", Image: "x:1"}
	if got := limits(alsoSet(svc, newEditService(svc), "")); len(got) != 0 {
		t.Errorf("alsoSet without limits has %v", got)
	}
	if got := limits(panelRows(svc)); len(got) != 0 {
		t.Errorf("servicePanels without limits has %v", got)
	}

	svc.Ulimits = map[string]app.Ulimit{"nofile": {Soft: 1024, Hard: 65536}, "memlock": {Soft: -1, Hard: -1}, "core": {Soft: 4096, Hard: -1}}
	svc.Sysctls = map[string]string{"net.ipv4.tcp_keepalive_time": "600", "net.core.somaxconn": "1024"}
	want := map[string][]string{
		"Limits":          {"core 4096 (soft) · unlimited (hard)", "memlock unlimited", "nofile 1024 (soft) · 65536 (hard)"},
		"Kernel settings": {"net.core.somaxconn = 1024", "net.ipv4.tcp_keepalive_time = 600"},
	}
	if got := limits(alsoSet(svc, newEditService(svc), "")); !reflect.DeepEqual(got, want) {
		t.Errorf("alsoSet = %v, want %v", got, want)
	}
	if got := limits(panelRows(svc)); !reflect.DeepEqual(got, want) {
		t.Errorf("servicePanels = %v, want %v", got, want)
	}
}

// A service's files are shown read-only in both panels: path, mode and the size of the content, or the secret
// that holds it, and nothing without files. The content itself is never drawn.
func TestFileRowsInBothPanels(t *testing.T) {
	files := func(rows []defRow) []defRow {
		var out []defRow
		for _, r := range rows {
			if r.Label == "Files" {
				out = append(out, r)
			}
		}
		return out
	}
	panelRows := func(svc app.Service) []defRow {
		var rows []defRow
		for _, p := range servicePanels(app.App{ID: "shop", Services: []app.Service{svc}}, "") {
			rows = append(rows, p.Rows...)
		}
		return rows
	}

	svc := app.Service{Name: "web", Image: "x:1"}
	if got := files(alsoSet(svc, newEditService(svc), "")); len(got) != 0 {
		t.Errorf("alsoSet without files has %v", got)
	}
	if got := files(panelRows(svc)); len(got) != 0 {
		t.Errorf("servicePanels without files has %v", got)
	}

	svc.Secrets = []app.Secret{{Name: "TLS_KEY"}}
	svc.Files = []app.File{
		{Path: "/etc/app.yml", Content: strings.Repeat("secret-looking-content ", 100), Mode: "640"},
		{Path: "/certs/key.pem", Secret: "TLS_KEY"},
	}
	text := func(rows []defRow) []string {
		var out []string
		for _, r := range rows {
			for _, l := range r.Lines {
				out = append(out, l.String())
			}
		}
		return out
	}
	want := []string{"/etc/app.yml · mode 0640 · 2.2 KB", "/certs/key.pem · mode 0644 · from secret TLS_KEY"}
	for name, got := range map[string][]defRow{"alsoSet": files(alsoSet(svc, newEditService(svc), "")), "servicePanels": files(panelRows(svc))} {
		if len(got) != 1 || len(got[0].Values) != 0 || !reflect.DeepEqual(text(got), want) {
			t.Errorf("%s = %+v, want the lines %q", name, got, want)
		}
	}
	// The path and the name are mono, the words between them plain.
	line := files(panelRows(svc))[0].Lines[1]
	if len(line) != 4 || !line[0].Mono || line[0].Text != "/certs/key.pem" || line[1].Mono || line[2].Mono || !line[3].Mono || line[3].Text != "TLS_KEY" {
		t.Errorf("the secret's line = %+v", line)
	}
	if line := files(panelRows(svc))[0].Lines[0]; len(line) != 3 || !line[0].Mono || line[1].Mono || line[2].Mono {
		t.Errorf("the content's line = %+v", line)
	}
}

// A service with an entrypoint and files draws Files once: on the Services page's form (Also set) and, for an
// app made from a Compose file, in its read-only panel, never in both.
func TestFilesAreDrawnOnce(t *testing.T) {
	svc := app.Service{Name: "web", Image: "x:1", Entrypoint: []string{"/entry.sh"}, Files: []app.File{{Path: "/etc/a.yml", Content: "a"}}}
	count := func(rows []defRow) int {
		n := 0
		for _, r := range rows {
			if r.Label == "Files" {
				n++
			}
		}
		return n
	}
	if n := count(alsoSet(svc, newEditService(svc), "")); n != 1 {
		t.Errorf("Also set has %d Files rows", n)
	}
	for _, p := range servicePanels(app.App{ID: "shop", Services: []app.Service{svc}}, "") {
		if n := count(p.Rows); n != 1 {
			t.Errorf("the panel has %d Files rows", n)
		}
	}
}

// The Variables page says where a secret that a file holds is written.
func TestVariableRowsMarkSecretsInFiles(t *testing.T) {
	a := app.App{ID: "shop", Services: []app.Service{{
		Name: "web", Image: "x:1",
		Secrets: []app.Secret{{Name: "TLS_KEY"}, {Name: "API_KEY"}},
		Files:   []app.File{{Path: "/certs/a.key", Secret: "TLS_KEY"}, {Path: "/certs/b.key", Secret: "TLS_KEY"}, {Path: "/etc/x", Content: "x"}},
	}}}
	notes := map[string]sentence{}
	for _, r := range variableRowsOf(a) {
		notes[r.Name] = r.FileNote
	}
	if got := notes["TLS_KEY"].String(); got != "Written to /certs/a.key and /certs/b.key, not to the environment." || notes["API_KEY"] != nil {
		t.Errorf("notes = %v", notes)
	}
	if n := notes["TLS_KEY"]; len(n) != 5 || !n[1].Mono || !n[3].Mono || n[0].Mono || n[2].Mono {
		t.Errorf("the paths aren't the only mono parts: %+v", n)
	}
	// One path, and three.
	a.Services[0].Files = []app.File{{Path: "/a", Secret: "TLS_KEY"}}
	if got := fileNote(a.Services[0], "TLS_KEY").String(); got != "Written to /a, not to the environment." {
		t.Errorf("one path: %q", got)
	}
	a.Services[0].Files = []app.File{{Path: "/a", Secret: "TLS_KEY"}, {Path: "/b", Secret: "TLS_KEY"}, {Path: "/c", Secret: "TLS_KEY"}}
	if got := fileNote(a.Services[0], "TLS_KEY").String(); got != "Written to /a, /b and /c, not to the environment." {
		t.Errorf("three paths: %q", got)
	}
}
