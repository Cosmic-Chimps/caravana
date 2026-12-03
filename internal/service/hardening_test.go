package service

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// capDrop is the cap_drop of the first task of an app's job in the fake Nomad.
func capDrop(e *env, jobID string) any {
	return e.nomad.Job(jobID).TaskGroups[0].Tasks[0].Config["cap_drop"]
}

func TestDeployRecordsHardening(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)

	t.Run("a new app is hardened", func(t *testing.T) {
		rec := deployHealthy(t, e, whoami())
		if !rec.Deployment.Hardened {
			t.Error("the first deployment of a new app isn't hardened")
		}
		if got := capDrop(e, "whoami"); !reflect.DeepEqual(got, []string{"all"}) && !reflect.DeepEqual(got, []any{"all"}) {
			t.Errorf("cap_drop = %#v, want [all]", got)
		}
	})

	t.Run("an app with hardening off deploys as Docker's defaults", func(t *testing.T) {
		if on, err := e.svc.SetHardening(ctx, "whoami", false); err != nil || on {
			t.Fatalf("SetHardening(off) = %v, %v", on, err)
		}
		e.nomad.SetStable("whoami", 0)
		rec, err := e.svc.Deploy(ctx, changedWhoami(), app.TriggerManual)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Deployment.Hardened {
			t.Error("a deployment of an app with hardening off is hardened")
		}
		if got := capDrop(e, "whoami"); got != nil {
			t.Errorf("cap_drop = %#v, want none", got)
		}
		waitFinal(t, e.store, rec.Deployment.ID)
	})
}

func TestSecurityWarnings(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	a := whoami()
	a.Services[0].Security = &app.Security{CapAdd: []string{"sys_chroot"}, NewPrivileges: true, ReadOnlyRoot: true}
	rec := deployHealthy(t, e, a)
	want := app.Warning{Field: "services[0].security",
		Message: `service "web" asks for more than the default: adds sys_chroot, allows new privileges`}
	if !hasWarning(rec.Warnings, want) {
		t.Errorf("warnings = %+v, want %+v", rec.Warnings, want)
	}

	// With hardening off the app already runs with Docker's defaults: nothing is asked for beyond them.
	if _, err := e.svc.SetHardening(ctx, "whoami", false); err != nil {
		t.Fatal(err)
	}
	e.nomad.SetStable("whoami", 0)
	again, err := e.svc.Deploy(ctx, a, app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range again.Warnings {
		if strings.Contains(w.Message, "asks for more than the default") {
			t.Errorf("an app with hardening off warned: %+v", w)
		}
	}

	if got := SecurityWarnings(whoami(), true); len(got) != 0 {
		t.Errorf("a service asking for nothing warned: %+v", got)
	}
}

func hasWarning(ws []app.Warning, want app.Warning) bool {
	for _, w := range ws {
		if w == want {
			return true
		}
	}
	return false
}

func TestSetHardening(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	deployHealthy(t, e, whoami())

	if on, err := e.svc.Hardening(ctx, "whoami"); err != nil || !on {
		t.Fatalf("Hardening = %v, %v; want on", on, err)
	}
	if _, err := e.svc.Hardening(ctx, "ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("Hardening(ghost) = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.SetHardening(ctx, "ghost", false); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("SetHardening(ghost) = %v, want ErrNotFound", err)
	}

	versions := e.nomad.Versions("whoami")
	before := mustApp(t, e, "whoami").Revision
	got := notedOne(t, e.store, func() {
		if on, err := e.svc.SetHardening(ctx, "whoami", false); err != nil || on {
			t.Fatalf("SetHardening(off) = %v, %v", on, err)
		}
	})
	wantEntry(t, got, audit.ActionUpdated, audit.KindApp, "whoami")
	if c := change(got.Changes, "hardening"); c == nil || c.From != "hardened" || c.To != "Docker's defaults" {
		t.Errorf("changes = %+v, want hardening from hardened to Docker's defaults", got.Changes)
	}
	if e.nomad.Versions("whoami") != versions {
		t.Error("turning hardening off deployed")
	}
	if after := mustApp(t, e, "whoami").Revision; after != before {
		t.Errorf("the app's revision moved: %s -> %s", before, after)
	}
	if on, _ := e.svc.Hardening(ctx, "whoami"); on {
		t.Error("Hardening is on after turning it off")
	}

	if got := noted(t, e.store, func() {
		if _, err := e.svc.SetHardening(ctx, "whoami", false); err != nil {
			t.Fatal(err)
		}
	}); len(got) != 0 {
		t.Errorf("setting what it already was left entries: %+v", got)
	}

	on := notedOne(t, e.store, func() {
		if _, err := e.svc.SetHardening(ctx, "whoami", true); err != nil {
			t.Fatal(err)
		}
	})
	if c := change(on.Changes, "hardening"); c == nil || c.From != "Docker's defaults" || c.To != "hardened" {
		t.Errorf("changes = %+v, want hardening from Docker's defaults to hardened", on.Changes)
	}
}

func mustApp(t *testing.T, e *env, id string) store.AppRecord {
	t.Helper()
	rec, err := e.store.GetApp(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestCopyAppTakesTheSourcesHardening(t *testing.T) {
	ctx := context.Background()

	t.Run("a hardened source makes a hardened copy", func(t *testing.T) {
		e := shopEnv(t)
		setDestination(t, e)
		deployHealthy(t, e, production())
		if _, _, err := e.svc.CopyApp(ctx, productionID, "staging"); err != nil {
			t.Fatal(err)
		}
		if on, err := e.store.AppHardened(ctx, stagingID); err != nil || !on {
			t.Errorf("copy hardened = %v, %v; want true", on, err)
		}
	})

	t.Run("a source with Docker's defaults makes a copy with them", func(t *testing.T) {
		e := shopEnv(t)
		setDestination(t, e)
		deployHealthy(t, e, production())
		if _, err := e.svc.SetHardening(ctx, productionID, false); err != nil {
			t.Fatal(err)
		}
		if _, _, err := e.svc.CopyApp(ctx, productionID, "staging"); err != nil {
			t.Fatal(err)
		}
		if on, err := e.store.AppHardened(ctx, stagingID); err != nil || on {
			t.Errorf("copy hardened = %v, %v; want false", on, err)
		}
		// Its owner turns it on when they choose; the source is untouched.
		if _, err := e.svc.SetHardening(ctx, stagingID, true); err != nil {
			t.Fatal(err)
		}
		if on, _ := e.store.AppHardened(ctx, productionID); on {
			t.Error("turning the copy on turned the source on")
		}
	})

	t.Run("an existing target keeps its own setting through a promotion", func(t *testing.T) {
		e := shopEnv(t)
		setDestination(t, e)
		deployHealthy(t, e, staging())
		cp, _, err := e.svc.CopyApp(ctx, stagingID, "production")
		if err != nil {
			t.Fatal(err)
		}
		a := cp.App
		a.Services[0].Secrets = []app.Secret{set("DB_URL", "prod-db")}
		a.Services[0].Domains = []app.Domain{{Host: "shop.example.com", Port: "http"}}
		deployHealthy(t, e, a)
		if _, err := e.svc.SetHardening(ctx, stagingID, false); err != nil {
			t.Fatal(err)
		}
		rec, err := e.svc.Promote(ctx, stagingID, "production", Condition{}, app.TriggerManual)
		if err != nil {
			t.Fatalf("Promote: %v", err)
		}
		waitFinal(t, e.store, rec.Deployment.ID)
		if on, _ := e.store.AppHardened(ctx, productionID); !on {
			t.Error("a promotion changed the target's setting")
		}
		if !rec.Deployment.Hardened {
			t.Error("the promoted deployment doesn't follow the target's setting")
		}
	})
}

func TestScheduleRunHasTheSecurityOfTheLiveDeployment(t *testing.T) {
	l := newSchedLab(t)
	sc := l.create("report", "0 3 * * *", "true")
	r := l.runNow(sc.ID)
	task := l.nomad.Job(job(r.ID)).TaskGroups[0].Tasks[0]
	if got := task.Config["cap_drop"]; got == nil {
		t.Errorf("a run of a hardened app has no cap_drop: %v", task.Config)
	}
}

// A promotion carries a service's security like the rest of its definition, and lists it as a change.
func TestPromotionCarriesSecurity(t *testing.T) {
	source, target := staging(), production()
	source.Services[0].Security = &app.Security{CapAdd: []string{"sys_chroot"}, PidsLimit: 200}
	got, changes, _, err := promoted(target, source)
	if err != nil {
		t.Fatal(err)
	}
	if sec := got.Services[0].Security; sec == nil || !slices.Equal(sec.CapAdd, []string{"sys_chroot"}) || sec.PidsLimit != 200 {
		t.Errorf("promoted security = %+v, want the source's", sec)
	}
	if !slices.Contains(changes[0].Changed, "security") {
		t.Errorf("changed = %v, want security listed", changes[0].Changed)
	}
	// A copy, not the source's own list.
	source.Services[0].Security.CapAdd[0] = "mknod"
	if got.Services[0].Security.CapAdd[0] != "sys_chroot" {
		t.Error("the promoted service shares the source's capability list")
	}

	// A source that asks for nothing takes the target's exceptions away.
	got, changes, _, err = promoted(got, staging())
	if err != nil {
		t.Fatal(err)
	}
	if got.Services[0].Security != nil || !slices.Contains(changes[0].Changed, "security") {
		t.Errorf("security = %+v, changed = %v; want none, and security listed", got.Services[0].Security, changes[0].Changed)
	}

	// The same security on both sides is no change; none and an empty one are the same.
	target = production()
	target.Services[0].Security = &app.Security{}
	if _, changes, _, _ = promoted(target, staging()); slices.Contains(changes[0].Changed, "security") {
		t.Errorf("changed = %v: none and an empty security are the same", changes[0].Changed)
	}
}
