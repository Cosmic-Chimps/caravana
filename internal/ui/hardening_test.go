package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/compose"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Feature 067, Configure: the app's hardening state and its switch, and each service's security rows.

func TestConfigureShowsHardening(t *testing.T) {
	e := newConsoleEnv(t)
	e.deploy(t, duoApp())

	t.Run("a hardened app says so and offers to turn it off", func(t *testing.T) {
		_, body := e.get(t, "/apps/duo/configure/services")
		words := text(body)
		for _, want := range []string{
			"Hardened: services run with the documented minimum (8 capabilities, no new privileges, a process limit).",
			"Turn off hardening",
		} {
			if !strings.Contains(words, want) {
				t.Errorf("the page lacks %q:\n%s", want, words)
			}
		}
		if strings.Contains(words, "Docker's defaults: this app was created before hardening") {
			t.Error("a hardened app says it runs with Docker's defaults")
		}
		// The panel comes after the service panels.
		if h, svc := strings.Index(body, `id="hardening"`), strings.Index(body, `id="service-web"`); h < 0 || svc < 0 || h < svc {
			t.Errorf("the Container security panel is at %d, the first service panel at %d: want it below the services", h, svc)
		}
		f := formWith(t, body, "/apps/duo/hardening")
		if f.Values.Get("hardened") != "off" {
			t.Errorf("the form asks for %q, want off", f.Values.Get("hardened"))
		}
		if !strings.Contains(words, "the next deploy, which replaces every service") {
			t.Errorf("the confirmation doesn't say the next deploy replaces every service:\n%s", words)
		}
		// Both services run the default.
		if n := strings.Count(words, "The default: 8 capabilities, no new privileges, at most 4096 processes."); n != 2 {
			t.Errorf("%d services say they run the default, want 2:\n%s", n, words)
		}
	})

	t.Run("turning it off, and on again, deploys nothing", func(t *testing.T) {
		before := len(e.deployments(t, "duo"))
		_, page := e.get(t, "/apps/duo/configure/services")
		resp, body := e.submit(t, formWith(t, page, "/apps/duo/hardening"), nil)
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps/duo/configure/services?hardening=off#hardening" {
			t.Fatalf("POST = %d to %q:\n%s", resp.StatusCode, location(t, resp), text(body))
		}
		if on, _ := e.Store.AppHardened(context.Background(), "duo"); on {
			t.Error("the app is still hardened")
		}
		_, page = e.get(t, "/apps/duo/configure/services?hardening=off")
		words := text(page)
		for _, want := range []string{
			"Saved. Nothing changes until the next deploy, which replaces every service.",
			// The copies still run hardened until the next deploy, and the state says so.
			"Hardening is off from the next deploy: the services still run with the documented minimum.",
			"Turn on hardening",
			"Services will run with 8 capabilities, no new privileges and a process limit of 4096.",
		} {
			if !strings.Contains(words, want) {
				t.Errorf("the page lacks %q:\n%s", want, words)
			}
		}
		// The copies still run hardened, and each service says so until the next deploy.
		if n := strings.Count(words, "The default: 8 capabilities, no new privileges, at most 4096 processes."); n != 2 || strings.Contains(words, "Docker's defaults.") {
			t.Errorf("%d services say they run the default, want 2, and none Docker's defaults:\n%s", n, words)
		}
		if f := formWith(t, page, "/apps/duo/hardening"); f.Values.Get("hardened") != "on" {
			t.Errorf("the form asks for %q, want on", f.Values.Get("hardened"))
		}

		resp, _ = e.submit(t, formWith(t, page, "/apps/duo/hardening"), nil)
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps/duo/configure/services?hardening=on#hardening" {
			t.Errorf("POST on = %d to %q", resp.StatusCode, location(t, resp))
		}
		// The same again changes nothing and says so.
		resp, _ = e.submit(t, formWith(t, page, "/apps/duo/hardening"), nil)
		if location(t, resp) != "/apps/duo/configure/services?hardening=same#hardening" {
			t.Errorf("POST again went to %q", location(t, resp))
		}
		if got := len(e.deployments(t, "duo")); got != before {
			t.Errorf("%d deployments after the switch, want %d: it deploys nothing", got, before)
		}
	})

	t.Run("the state follows what runs until the next deploy", func(t *testing.T) {
		ctx := context.Background()
		state := func() string {
			t.Helper()
			_, body := e.get(t, "/apps/duo/configure/services")
			return text(body)
		}
		if _, err := e.Svc.SetHardening(ctx, "duo", false); err != nil {
			t.Fatal(err)
		}
		// No query: no Saved line, and still the pending state.
		words := state()
		if !strings.Contains(words, "Hardening is off from the next deploy") || strings.Contains(words, "Saved.") {
			t.Errorf("before the deploy:\n%s", words)
		}
		e.deploy(t, duoApp())
		if words = state(); !strings.Contains(words, "Docker's defaults: hardening is off for this app.") || strings.Count(words, "Docker's defaults.") != 2 {
			t.Errorf("after the deploy, the state and both services aren't Docker's defaults:\n%s", words)
		}
		if _, err := e.Svc.SetHardening(ctx, "duo", true); err != nil {
			t.Fatal(err)
		}
		if words = state(); !strings.Contains(words, "Hardening is on from the next deploy: the services still run with Docker's defaults.") ||
			strings.Contains(words, "Hardened: services run") || strings.Contains(words, "The default: 8 capabilities") {
			t.Errorf("turned on, not deployed: the page must not call the app or a service hardened:\n%s", words)
		}
		// A hardened deploy that fails (Nomad reverts it) leaves the copies as they were.
		failed, err := e.Store.CreateDeployment(ctx, "duo", app.Deployment{ID: "d-failed-hardened", Trigger: app.TriggerManual, Hardened: true,
			Digests: map[string]string{"web": "traefik/whoami@" + sampleDigest, "worker": "traefik/whoami@" + sampleDigest}}, nil, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.Store.UpdateDeployment(ctx, failed.Deployment.ID, store.DeploymentUpdate{Status: store.StatusFailed, Error: "unhealthy"}); err != nil {
			t.Fatal(err)
		}
		if words = state(); !strings.Contains(words, "Hardening is on from the next deploy: the services still run with Docker's defaults.") ||
			strings.Contains(words, "Hardened: services run") {
			t.Errorf("after a failed hardened deploy, the panel calls the app hardened:\n%s", words)
		}
		e.deploy(t, duoApp())
		if words = state(); !strings.Contains(words, "Hardened: services run with the documented minimum") {
			t.Errorf("after the deploy, the state isn't hardened:\n%s", words)
		}
	})

	t.Run("a bad post and an unknown app", func(t *testing.T) {
		resp, body := e.postForm(t, "/apps/duo/hardening", url.Values{"hardened": {"maybe"}})
		if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text(body), "Say whether hardening is on or off.") {
			t.Errorf("a bad value = %d:\n%s", resp.StatusCode, text(body))
		}
		if resp, _ := e.postForm(t, "/apps/ghost/hardening", url.Values{"hardened": {"on"}}); resp.StatusCode != http.StatusNotFound {
			t.Errorf("an unknown app = %d, want 404", resp.StatusCode)
		}
	})
}

// Turning hardening off is never shown with the healthy mark: only turning it on is.
func TestHardeningSavedMark(t *testing.T) {
	for _, c := range []struct {
		on    bool
		saved string
		want  string
	}{
		{true, "on", "healthy"},
		{false, "off", "idle"},
		{true, "same", "idle"},
		{false, "same", "idle"},
		{false, "on", ""}, // a stale address says nothing
		{true, "", ""},
	} {
		if got := hardeningOf("duo", c.on, nil, true, c.saved).SavedMark; got != c.want {
			t.Errorf("hardeningOf(on=%v, saved=%q).SavedMark = %q, want %q", c.on, c.saved, got, c.want)
		}
	}
}

func TestConfigureShowsWhatAServiceAsksFor(t *testing.T) {
	e := newConsoleEnv(t)
	a := duoApp()
	a.Services[0].Security = &app.Security{CapAdd: []string{"sys_chroot"}, NewPrivileges: true, PidsLimit: 8192}
	a.Services[1].Security = &app.Security{CapDrop: []string{"kill", "setuid"}, ReadOnlyRoot: true}
	rec := e.deploy(t, a)
	if !strings.Contains(rec.Warnings[0].Message, `service "web" asks for more than the default: adds sys_chroot, allows new privileges, process limit 8192`) {
		t.Fatalf("warnings = %+v", rec.Warnings)
	}

	_, body := e.get(t, "/apps/duo/configure/services")
	words := text(body)
	for _, want := range []string{
		"the default + sys_chroot",
		"allowed",
		"8192",
		"Asks for more than the default: adds sys_chroot, allows new privileges, process limit 8192.",
		// The worker drops two, so its whole list is shown, and its root is read-only.
		"chown, dac_override, fowner, fsetid, net_bind_service and setgid",
		"read-only",
		"Set through the Compose file, the overlay or the API.",
	} {
		if !strings.Contains(words, want) {
			t.Errorf("the page lacks %q:\n%s", want, words)
		}
	}
	// The same words as the deploy's warning for the same exceptions; the worker asks for nothing more.
	if strings.Count(words, "Asks for more than the default") != 1 {
		t.Errorf("the worker asks for no more than the default, but the page says it does:\n%s", words)
	}
}

func TestConfigureKeptFileShowsSecurityReadOnly(t *testing.T) {
	e := newConsoleEnv(t)
	file := "services:\n  web:\n    image: traefik/whoami:latest\n    cap_add: [SYS_CHROOT]\n"
	req := compose.Request{Compose: file}
	rec, err := e.Svc.DeployCompose(context.Background(), "kept", req, app.TriggerManual)
	if err != nil {
		t.Fatalf("DeployCompose: %v", err)
	}
	e.waitDeploy(t, rec.Deployment.ID)
	_, body := e.get(t, "/apps/kept/configure/services")
	words := text(body)
	if !strings.Contains(words, "the default + sys_chroot") || !strings.Contains(words, "Hardened: services run with") {
		t.Errorf("a kept file's service doesn't show its security:\n%s", words)
	}
}

// The Compose form posts the overlay's security back, as it does the placement.
func TestComposeDraftKeepsSecurity(t *testing.T) {
	d, ok := parseComposeDraft(url.Values{"compose": {shopCompose}, "svc.worker.overlay": {"1"}})
	if !ok {
		t.Fatal("the draft was refused")
	}
	if _, has := d.request().Services["worker"]; has {
		t.Error("a new app's draft sends an overlay for a service with nothing set")
	}
	sec := &app.Security{CapAdd: []string{"sys_chroot"}, ReadOnlyRoot: true}
	d.keepSecurity(store.AppRecord{App: app.App{Services: []app.Service{{Name: "worker", Security: sec}}}})
	got := d.request().Services["worker"].Security
	if got == nil || got.CapAdd[0] != "sys_chroot" || !got.ReadOnlyRoot {
		t.Fatalf("an existing app's security = %+v, want the kept one", got)
	}
	got.CapAdd[0] = "changed"
	if sec.CapAdd[0] != "sys_chroot" {
		t.Error("the draft shares memory with the stored security")
	}
	// A kept file's overlay is what is kept, not the app's: the file's own keys stay in the file.
	d.keepSecurity(store.AppRecord{App: app.App{Services: []app.Service{{Name: "worker", Security: sec}}},
		Compose: &compose.Request{Services: map[string]compose.Overlay{"worker": {Security: &app.Security{PidsLimit: 100}}}}})
	if got := d.request().Services["worker"].Security; got == nil || got.PidsLimit != 100 || len(got.CapAdd) != 0 {
		t.Errorf("kept overlay security = %+v", got)
	}
	d.keepSecurity(store.AppRecord{App: app.App{Services: []app.Service{{Name: "worker"}}},
		Compose: &compose.Request{Compose: shopCompose}})
	if got := d.request().Services["worker"].Security; got != nil {
		t.Errorf("a file with no overlay security sends %+v", got)
	}
}

// A save of a service's own form keeps its security.
func TestApplyEditKeepsSecurity(t *testing.T) {
	stored := duoApp()
	stored.Services[0].Security = &app.Security{CapAdd: []string{"sys_chroot"}}
	post := postOf(formOf(stored, "r"))
	post.Set(inputName("web", "memory"), "512")
	form, ok := parseEditForm(post, stored)
	if !ok {
		t.Fatal("the form was refused")
	}
	edited := applyEdit(stored, form)
	if edited.Services[0].Security == nil || edited.Services[0].Security.CapAdd[0] != "sys_chroot" || edited.Services[0].Resources.MemoryMB != 512 {
		t.Errorf("edited = %+v", edited.Services[0])
	}
}
