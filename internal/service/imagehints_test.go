package service

import (
	"context"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// hintEnv deploys acme/web at tag and lists the tags a registry has for it.
func hintEnv(t *testing.T, appID, tag string, tags ...string) *env {
	t.Helper()
	e, _, _ := updateSetup(t, nil)
	e.registry.AddIndex("acme/web", tag, scanWebDigest)
	e.registry.AddTags("acme/web", tags...)
	deployApp(t, e, versionedApp(appID, "acme/web:"+tag))
	return e
}

func hintOf(t *testing.T, e *env, appID, service string) (store.ImageHint, bool) {
	t.Helper()
	list, err := e.store.ListImageHints(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range list {
		if h.Service == service {
			return h, true
		}
	}
	return store.ImageHint{}, false
}

func TestCheckRecordsAHintWhileTheVersionLineIsOff(t *testing.T) {
	ctx := context.Background()
	e := hintEnv(t, "hint", "2.5.12", "2.5.12", "2.5.13", "2.6.1", "3.0.0", "2.5.14-rc1", "latest")

	if err := e.svc.CheckImageUpdates(ctx, "hint"); err != nil {
		t.Fatal(err)
	}
	h, ok := hintOf(t, e, "hint", "web")
	if !ok || h.Ref != "acme/web:2.5.12" || h.Patch != "2.5.13" || h.Minor != "2.6.1" {
		t.Fatalf("hint = %+v, %v; want ref acme/web:2.5.12, patch 2.5.13, minor 2.6.1", h, ok)
	}
	if c, ok := candidateOf(t, e, "hint", "web"); ok {
		t.Errorf("candidate = %+v for a hint; want none", c)
	}
	runs, err := e.store.OpenScanRuns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.Trigger == store.ScanTriggerCandidate {
			t.Errorf("scan run %+v queued for a hint; a hint is never scanned", r)
		}
	}

	view, err := e.svc.AppScan(ctx, "hint")
	if err != nil || len(view.Services) != 1 {
		t.Fatalf("AppScan = %+v, %v", view, err)
	}
	if got := view.Services[0].Hint; got == nil || got.Patch != "2.5.13" || got.Minor != "2.6.1" {
		t.Errorf("AppScan hint = %+v; want patch 2.5.13, minor 2.6.1", got)
	}
	if view.Services[0].Update != nil {
		t.Errorf("AppScan update = %+v; a hint is no update", view.Services[0].Update)
	}

	// Turning the line on makes it a candidate; the hint goes, and the view has none.
	if _, err := e.svc.SetImageUpdateSettings(ctx, "hint", ImageUpdateSettings{Auto: ImageAutoOff, Versions: map[string]string{"web": "patch"}}); err != nil {
		t.Fatal(err)
	}
	if view, err = e.svc.AppScan(ctx, "hint"); err != nil || view.Services[0].Hint != nil {
		t.Errorf("hint with the line on (before any check) = %+v, %v; want none", view.Services[0].Hint, err)
	}
	e.registry.AddIndex("acme/web", "2.5.13", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "hint"); err != nil {
		t.Fatal(err)
	}
	if c, ok := candidateOf(t, e, "hint", "web"); !ok || c.Kind != "patch" || c.Ref != "acme/web:2.5.13" {
		t.Errorf("candidate = %+v, %v with the line on; want patch 2.5.13", c, ok)
	}
	if h, ok := hintOf(t, e, "hint", "web"); ok {
		t.Errorf("hint = %+v with the line on; want none", h)
	}
}

func TestCheckRecordsNoHintForWhatHasNoVersion(t *testing.T) {
	ctx := context.Background()

	t.Run("a tag that is not a version", func(t *testing.T) {
		e := hintEnv(t, "latest", "latest", "latest", "1.0.0", "2.0.0")
		if err := e.svc.CheckImageUpdates(ctx, "latest"); err != nil {
			t.Fatal(err)
		}
		if h, ok := hintOf(t, e, "latest", "web"); ok {
			t.Errorf("hint = %+v for the tag latest; want none", h)
		}
	})

	t.Run("a pre-release tag", func(t *testing.T) {
		e := hintEnv(t, "pre", "2.5.0-rc1", "2.5.0-rc1", "2.5.0-rc2", "2.5.1")
		if err := e.svc.CheckImageUpdates(ctx, "pre"); err != nil {
			t.Fatal(err)
		}
		if h, ok := hintOf(t, e, "pre", "web"); ok {
			t.Errorf("hint = %+v for a pre-release; want none", h)
		}
	})

	t.Run("a digest the owner pinned", func(t *testing.T) {
		e, _, _ := updateSetup(t, nil)
		e.registry.AddPinned("acme/web@" + scanWebDigest)
		e.registry.AddTags("acme/web", "1.2.3", "1.2.4")
		deployApp(t, e, versionedApp("pinned", "acme/web@"+scanWebDigest))
		if err := e.svc.CheckImageUpdates(ctx, "pinned"); err != nil {
			t.Fatal(err)
		}
		if h, ok := hintOf(t, e, "pinned", "web"); ok {
			t.Errorf("hint = %+v for a digest-pinned image; want none", h)
		}
		if n := e.registry.TagsRequests(); n != 0 {
			t.Errorf("tag lists read = %d for a digest-pinned image; want none", n)
		}
	})

	t.Run("a tag with one number: no tags are read", func(t *testing.T) {
		e := hintEnv(t, "one", "17", "17", "18")
		if err := e.svc.CheckImageUpdates(ctx, "one"); err != nil {
			t.Fatal(err)
		}
		if h, ok := hintOf(t, e, "one", "web"); ok {
			t.Errorf("hint = %+v for a one-number tag; want none", h)
		}
		if n := e.registry.TagsRequests(); n != 0 {
			t.Errorf("tag lists read = %d for a one-number tag; want none", n)
		}
	})

	// What has no newer image to look for has no hint either: the owner's builds (git, CI) and Caravana's own image.
	live := func(origin *app.Origin) store.DeploymentRecord {
		return store.DeploymentRecord{Deployment: app.Deployment{Digests: map[string]string{"web": "acme/web@" + scanWebDigest}, Origin: origin}}
	}
	for _, tc := range []struct {
		name string
		svc  app.Service
		live store.DeploymentRecord
		own  bool
	}{
		{"a service built from Git", app.Service{Name: "web", Image: "acme/web:2.5.12", Build: &app.Build{Repository: "https://github.com/acme/web.git"}}, live(nil), false},
		{"a service CI built", app.Service{Name: "web", Image: "acme/web:2.5.12"}, live(&app.Origin{Commit: "abcdef1", Repository: "Acme/Web"}), false},
		{"Caravana's own image of a static site", app.Service{Name: "web", Image: "acme/web:2.5.12", Site: &app.Site{Archive: "a"}}, live(nil), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, _ := updateSetup(t, nil)
			e.registry.AddTags("acme/web", "2.5.12", "2.5.13")
			if tc.own {
				e.svc.ownImage = func(string) (nomadjob.OwnImage, bool) {
					return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, true
				}
			}
			if h, ok, err := e.svc.findHint(ctx, tc.svc, tc.live, store.ImageUpdateSettings{}); ok || err != nil {
				t.Errorf("findHint = %+v, %v, %v; want none, no error", h, ok, err)
			}
			if n := e.registry.TagsRequests(); n != 0 {
				t.Errorf("tag lists read = %d; want none", n)
			}
		})
	}

	t.Run("already on the newest, and the hint it had", func(t *testing.T) {
		e := hintEnv(t, "newest", "2.5.12", "2.5.12", "2.5.11", "1.9.0")
		if err := e.store.UpsertImageHint(ctx, store.ImageHint{AppID: "newest", Service: "web", Ref: "acme/web:2.5.12", Patch: "2.5.13"}); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.CheckImageUpdates(ctx, "newest"); err != nil {
			t.Fatal(err)
		}
		if h, ok := hintOf(t, e, "newest", "web"); ok {
			t.Errorf("hint = %+v with no newer version; want its row deleted", h)
		}
	})
}

func TestCheckKeepsTheHintWhenTheRegistryFails(t *testing.T) {
	ctx := context.Background()
	e, _, logs := updateSetup(t, nil)
	e.registry.AddIndex("acme/web", "2.5.12", scanWebDigest)
	e.registry.AddTags("acme/web", "2.5.12", "2.5.13")
	deployApp(t, e, versionedApp("keep", "acme/web:2.5.12"))
	if err := e.svc.CheckImageUpdates(ctx, "keep"); err != nil {
		t.Fatal(err)
	}
	before, ok := hintOf(t, e, "keep", "web")
	if !ok {
		t.Fatal("no hint")
	}
	e.registry.Fail("acme/web", "tags/list", 500)
	if err := e.svc.CheckImageUpdates(ctx, "keep"); err != nil {
		t.Fatalf("a registry error fails the service, not the check: %v", err)
	}
	after, ok := hintOf(t, e, "keep", "web")
	if !ok || after.Ref != before.Ref || after.Patch != before.Patch || after.Minor != before.Minor {
		t.Errorf("hint = %+v, %v after a registry error; want %+v untouched", after, ok, before)
	}
	if log := logs.String(); !strings.Contains(log, "look for a newer version") || !strings.Contains(log, "image=acme/web:2.5.12") {
		t.Errorf("the log names the image: %q", log)
	}
}

func TestCheckPublishesAChangedHintAndDropsItWithTheApp(t *testing.T) {
	ctx := context.Background()
	e := hintEnv(t, "pub", "2.5.12", "2.5.12", "2.5.13")
	changes, cancel := e.svc.Subscribe("pub")
	defer cancel()
	if err := e.svc.CheckImageUpdates(ctx, "pub"); err != nil {
		t.Fatal(err)
	}
	saw := false
	for drained := false; !drained; {
		select {
		case c := <-changes:
			saw = saw || (c.AppID == "pub" && c.What == ChangeScans)
		default:
			drained = true
		}
	}
	if !saw {
		t.Error("a new hint published no scans change")
	}

	if _, err := e.svc.StopApp(ctx, "pub", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CheckImageUpdates(ctx, "pub"); err != nil {
		t.Fatal(err)
	}
	if h, ok := hintOf(t, e, "pub", "web"); ok {
		t.Errorf("hint = %+v for a stopped app; want its row deleted", h)
	}
}

func TestAppScanLeavesOutAStaleHint(t *testing.T) {
	ctx := context.Background()
	e := hintEnv(t, "stale", "2.5.12", "2.5.12")
	// A hint found when the service named another tag (a deploy changed it since).
	if err := e.store.UpsertImageHint(ctx, store.ImageHint{AppID: "stale", Service: "web", Ref: "acme/web:2.5.11", Patch: "2.5.12"}); err != nil {
		t.Fatal(err)
	}
	view, err := e.svc.AppScan(ctx, "stale")
	if err != nil || len(view.Services) != 1 {
		t.Fatalf("AppScan = %+v, %v", view, err)
	}
	if got := view.Services[0].Hint; got != nil {
		t.Errorf("hint = %+v for another tag than the service's; want none", got)
	}
}
