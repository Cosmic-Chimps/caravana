package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/hashicorp/nomad/api"
)

// The tests of keeping images current (feature 066): the check, the readers and the
// settings. The registry and Nomad are the fakes; the scanner is the real queue and
// runner with a player that says what each image holds.

const (
	updDigest2 = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	updDigest3 = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
	updDigest4 = "sha256:4444444444444444444444444444444444444444444444444444444444444444"

	updLive = "acme/web@" + scanWebDigest
	updNew  = "acme/web@" + updDigest2
)

// updateSetup installs the scanner and plays every scan with the text its image has
// (an image not in texts has no findings).
func updateSetup(t *testing.T, texts map[string]string) (*env, *scanPlayer, *scanLogBuffer) {
	t.Helper()
	e, logs := newScanEnv(t)
	var mu sync.Mutex
	player := playScans(t, e.nomad, func(p playedScan) scanPlay {
		if p.Source == "database" {
			return scanPlay{}
		}
		mu.Lock()
		defer mu.Unlock()
		if text, ok := texts[p.Image]; ok {
			return scanPlay{Text: text}
		}
		return scanPlay{Text: resultText()}
	})
	installScanner(t, e)
	return e, player, logs
}

func candidateOf(t *testing.T, e *env, appID, service string) (store.ImageCandidate, bool) {
	t.Helper()
	list, err := e.store.ListImageCandidates(context.Background(), appID)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Service == service {
			return c, true
		}
	}
	return store.ImageCandidate{}, false
}

func versionedApp(id, image string) app.App {
	a := webApp(id)
	a.Services[0].Image = image
	return a
}

func TestCheckFindsAMovedTagAndScansTheCandidate(t *testing.T) {
	e, player, _ := updateSetup(t, map[string]string{
		updLive: resultText(zlibLine, busyboxLine),
		updNew:  resultText(busyboxLine),
	})
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	waitRun(t, e, updLive, 1)

	// The tag moves to a new digest.
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatalf("CheckImageUpdates: %v", err)
	}
	c, ok := candidateOf(t, e, "web1", "web")
	if !ok || c.Kind != store.ImageKindTag || c.Image != updNew || c.Current != updLive || c.Ref != "acme/web:1" {
		t.Fatalf("candidate = %+v, %v; want a tag candidate of %s for %s", c, ok, updNew, updLive)
	}
	run := waitRun(t, e, updNew, 1)
	if run.Trigger != store.ScanTriggerCandidate || run.Status != store.ScanOK {
		t.Errorf("the candidate's scan = %+v, want trigger candidate, ok", run)
	}
	if len(player.PlayedOf(updNew)) != 1 {
		t.Errorf("candidate scanned %d times, want once", len(player.PlayedOf(updNew)))
	}

	view, err := e.svc.AppScan(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Services) != 1 || view.Services[0].Update == nil {
		t.Fatalf("AppScan = %+v; want one service with an update", view)
	}
	u := view.Services[0].Update
	if u.Scan != UpdateScanOK || !u.Verdict.Scanned || !u.Verdict.Better || u.Verdict.Fixes.Critical != 1 || u.Verdict.Remains.Total() != 0 || u.Failed {
		t.Errorf("Update = %+v; want scanned, better, fixing 1 critical", u)
	}
	if view.Services[0].Rebuild != "" || view.Settings.Auto != ImageAutoOff {
		t.Errorf("rebuild %q, settings %+v; want none, off", view.Services[0].Rebuild, view.Settings)
	}

	apps, _ := e.store.ListApps(ctx)
	better, err := e.svc.betterCandidates(ctx, apps)
	if err != nil || len(better) != 1 || better[updateKey{"web1", "web"}].Image != updNew {
		t.Errorf("betterCandidates = %+v, %v; want web1/web", better, err)
	}

	// A second check finds the same candidate: the scan is fresh, so no second scan.
	if err := e.svc.CheckImageUpdates(ctx, ""); err != nil {
		t.Fatalf("CheckImageUpdates(all): %v", err)
	}
	if n := len(player.PlayedOf(updNew)); n != 1 {
		t.Errorf("candidate scanned %d times after a second check, want 1", n)
	}
}

func TestCheckDropsACandidateWhenTheTagPointsBack(t *testing.T) {
	e, _, _ := updateSetup(t, nil)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := candidateOf(t, e, "web1", "web"); !ok {
		t.Fatal("no candidate after the tag moved")
	}
	e.registry.AddIndex("acme/web", "1", scanWebDigest) // the live digest again
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	if c, ok := candidateOf(t, e, "web1", "web"); ok {
		t.Errorf("candidate = %+v after the tag points at the live digest; want none", c)
	}
}

func TestCheckLooksForANewerVersionInTheChosenLine(t *testing.T) {
	e, _, _ := updateSetup(t, nil)
	ctx := context.Background()
	e.registry.AddIndex("acme/web", "1.2.3", scanWebDigest)
	e.registry.AddIndex("acme/web", "1.2.4", updDigest2)
	e.registry.AddIndex("acme/web", "1.3.0", updDigest3)
	e.registry.AddIndex("acme/web", "2.0.0", updDigest4)
	e.registry.AddTags("acme/web", "1.2.3", "1.2.4", "1.3.0", "2.0.0", "1.4.0-rc1", "latest")
	deployApp(t, e, versionedApp("ver", "acme/web:1.2.3"))

	// No versions chosen: the tag 1.2.3 didn't move, so there is nothing.
	if err := e.svc.CheckImageUpdates(ctx, "ver"); err != nil {
		t.Fatal(err)
	}
	if c, ok := candidateOf(t, e, "ver", "web"); ok {
		t.Fatalf("candidate = %+v without a versions setting; want none", c)
	}

	for _, tc := range []struct {
		line, ref, image string
	}{
		{"patch", "acme/web:1.2.4", "acme/web@" + updDigest2},
		{"minor", "acme/web:1.3.0", "acme/web@" + updDigest3},
	} {
		if _, err := e.svc.SetImageUpdateSettings(ctx, "ver", ImageUpdateSettings{Auto: ImageAutoPatch, Versions: map[string]string{"web": tc.line}}); err != nil {
			t.Fatalf("settings %s: %v", tc.line, err)
		}
		if err := e.svc.CheckImageUpdates(ctx, "ver"); err != nil {
			t.Fatal(err)
		}
		c, ok := candidateOf(t, e, "ver", "web")
		if !ok || c.Kind != tc.line || c.Ref != tc.ref || c.Image != tc.image {
			t.Errorf("line %s: candidate = %+v, %v; want %s → %s", tc.line, c, ok, tc.ref, tc.image)
		}
	}

	// Back to no versions: the row of a version candidate goes.
	if _, err := e.svc.SetImageUpdateSettings(ctx, "ver", ImageUpdateSettings{Auto: ImageAutoOff}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.CheckImageUpdates(ctx, "ver"); err != nil {
		t.Fatal(err)
	}
	if c, ok := candidateOf(t, e, "ver", "web"); ok {
		t.Errorf("candidate = %+v after versions were turned off; want none", c)
	}
}

func TestCheckLeavesOutWhatItCannotUpdate(t *testing.T) {
	ctx := context.Background()

	t.Run("a digest the owner pinned", func(t *testing.T) {
		e, _, _ := updateSetup(t, nil)
		e.registry.AddPinned("acme/web@" + scanWebDigest)
		deployApp(t, e, versionedApp("pinned", "acme/web@"+scanWebDigest))
		e.registry.AddIndex("acme/web", "latest", updDigest2)
		if err := e.svc.CheckImageUpdates(ctx, "pinned"); err != nil {
			t.Fatal(err)
		}
		if c, ok := candidateOf(t, e, "pinned", "web"); ok {
			t.Errorf("candidate = %+v for a digest-pinned image; want none", c)
		}
	})

	t.Run("an app CI deployed with an origin repository", func(t *testing.T) {
		e, _, _ := updateSetup(t, nil)
		octx := WithOrigin(ctx, app.Origin{Commit: "abcdef1", Repository: "Acme/Web"})
		rec, err := e.svc.Deploy(octx, webApp("ci"), app.TriggerManual)
		if err != nil {
			t.Fatal(err)
		}
		waitFinal(t, e.store, rec.Deployment.ID)
		e.registry.AddIndex("acme/web", "1", updDigest2)
		if err := e.svc.CheckImageUpdates(ctx, "ci"); err != nil {
			t.Fatal(err)
		}
		if c, ok := candidateOf(t, e, "ci", "web"); ok {
			t.Errorf("candidate = %+v for a CI-built app; want none", c)
		}
		view, err := e.svc.AppScan(ctx, "ci")
		if err != nil || len(view.Services) != 1 {
			t.Fatalf("AppScan = %+v, %v", view, err)
		}
		if s := view.Services[0]; s.Rebuild != RebuildCI || s.RebuildFrom != "Acme/Web" || s.Update != nil {
			t.Errorf("service = rebuild %q from %q, update %v; want ci, Acme/Web, none", s.Rebuild, s.RebuildFrom, s.Update)
		}
	})

	t.Run("an upstream image in an app CI deployed", func(t *testing.T) {
		// CI deployed the app from acme/shop; its acme/web isn't what CI built, so it gets candidates.
		e, _, _ := updateSetup(t, nil)
		octx := WithOrigin(ctx, app.Origin{Commit: "abcdef1", Repository: "acme/shop"})
		rec, err := e.svc.Deploy(octx, webApp("ciup"), app.TriggerManual)
		if err != nil {
			t.Fatal(err)
		}
		waitFinal(t, e.store, rec.Deployment.ID)
		e.registry.AddIndex("acme/web", "1", updDigest2)
		if err := e.svc.CheckImageUpdates(ctx, "ciup"); err != nil {
			t.Fatal(err)
		}
		if _, ok := candidateOf(t, e, "ciup", "web"); !ok {
			t.Error("no candidate for an upstream image of a CI-deployed app; want one")
		}
	})

	t.Run("a service built from Git", func(t *testing.T) {
		live := store.DeploymentRecord{}
		svc := app.Service{Name: "web", Image: "registry.example/acme/web", Build: &app.Build{Repository: "https://github.com/acme/web.git"}}
		kind, from, branch := rebuildOf(svc, live)
		if kind != RebuildGit || from != "https://github.com/acme/web.git" || branch != app.DefaultBuildBranch {
			t.Errorf("rebuildOf = %q, %q, %q; want git, the repository, the default branch", kind, from, branch)
		}
		e, _, _ := updateSetup(t, nil)
		if _, ok, err := e.svc.findCandidate(ctx, app.App{ID: "b"}, svc, live, store.ImageUpdateSettings{}); ok || err != nil {
			t.Errorf("findCandidate of a built service = %v, %v; want none, no error", ok, err)
		}
	})

	t.Run("Caravana's image under an owner's service is the owner's", func(t *testing.T) {
		// An image is Caravana's only where Caravana put it: a static site's service (065's review). An owner's app
		// on the same digest gets a newer image like any of the owner's.
		e, _, _ := updateSetup(t, nil)
		deployApp(t, e, webApp("own"))
		e.svc.ownImage = func(ref string) (nomadjob.OwnImage, bool) {
			return nomadjob.OwnImage{Role: nomadjob.OwnRoleStatic, Name: "Caddy for static sites"}, strings.HasPrefix(ref, "acme/web")
		}
		e.registry.AddIndex("acme/web", "1", updDigest2)
		if err := e.svc.CheckImageUpdates(ctx, "own"); err != nil {
			t.Fatal(err)
		}
		if _, ok := candidateOf(t, e, "own", "web"); !ok {
			t.Error("no candidate for an owner's service on Caravana's digest; want one, as for any owner image")
		}
	})

	t.Run("a stopped app, and a candidate it had", func(t *testing.T) {
		e, _, _ := updateSetup(t, nil)
		deployApp(t, e, webApp("stop"))
		e.registry.AddIndex("acme/web", "1", updDigest2)
		if err := e.svc.CheckImageUpdates(ctx, "stop"); err != nil {
			t.Fatal(err)
		}
		if _, ok := candidateOf(t, e, "stop", "web"); !ok {
			t.Fatal("no candidate before the stop")
		}
		if _, err := e.svc.StopApp(ctx, "stop", app.TriggerManual); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.CheckImageUpdates(ctx, "stop"); err != nil {
			t.Fatal(err)
		}
		if c, ok := candidateOf(t, e, "stop", "web"); ok {
			t.Errorf("candidate = %+v for a stopped app; want its row deleted", c)
		}
	})
}

func TestCheckLeavesTheRowWhenTheRegistryFails(t *testing.T) {
	e, _, logs := updateSetup(t, nil)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	before, ok := candidateOf(t, e, "web1", "web")
	if !ok {
		t.Fatal("no candidate")
	}
	e.registry.Fail("acme/web", "1", 500)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatalf("a registry error fails the service, not the check: %v", err)
	}
	after, ok := candidateOf(t, e, "web1", "web")
	if !ok || after != before {
		t.Errorf("candidate = %+v, %v after a registry error; want %+v untouched", after, ok, before)
	}
	log := logs.String()
	if !strings.Contains(log, "look for a newer image") || !strings.Contains(log, "app=web1") || !strings.Contains(log, "service=web") || !strings.Contains(log, "image=acme/web:1") {
		t.Errorf("the log names the app, service and image: %q", log)
	}
}

func TestCheckLeavesTheRowsWhileADeployIsInTheWay(t *testing.T) {
	e, _, _ := updateSetup(t, nil)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	// A newer deployment that isn't healthy: the live one is no longer the newest.
	live, err := e.store.LatestHealthyDeployment(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	e.nomad.Default(api.Deployment{Status: api.DeploymentStatusRunning}, api.Deployment{Status: api.DeploymentStatusFailed, StatusDescription: "Failed due to progress deadline"})
	broken := webApp("web1")
	broken.Services[0].Env = []app.EnvVar{{Name: "X", Value: "1"}}
	rec, err := e.svc.Deploy(ctx, broken, app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if rec = waitFinal(t, e.store, rec.Deployment.ID); rec.Status == store.StatusHealthy || rec.Deployment.ID == live.Deployment.ID {
		t.Fatalf("setup: the second deployment ended %s", rec.Status)
	}
	e.registry.AddIndex("acme/web", "1", scanWebDigest) // the tag points back: would delete the row
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := candidateOf(t, e, "web1", "web"); !ok {
		t.Error("the candidate was deleted while a newer deployment hadn't ended healthy; want its row left as it was")
	}
}

func TestCheckRefusesWithoutTheScannerAndRunsOneAtATime(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	if err := e.svc.CheckImageUpdates(ctx, ""); !errors.Is(err, ErrScannerNotInstalled) {
		t.Errorf("CheckImageUpdates without the scanner = %v, want ErrScannerNotInstalled", err)
	}
	if err := e.svc.CheckImageUpdates(ctx, "ghost"); !errors.Is(err, ErrScannerNotInstalled) {
		t.Errorf("for an app, without the scanner = %v, want ErrScannerNotInstalled", err)
	}

	playScans(t, e.nomad, everyScanOK(resultText()))
	installScanner(t, e)
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("CheckImageUpdates(ghost) = %v, want ErrNotFound", err)
	}
	e.svc.scan.updateCheck.Lock() // a check is going
	if err := e.svc.CheckImageUpdates(ctx, ""); err != nil {
		t.Errorf("a check while one runs = %v, want nil", err)
	}
	if _, ok := candidateOf(t, e, "web1", "web"); ok {
		t.Error("the second check did its own work while one was running")
	}
	e.svc.scan.updateCheck.Unlock()
	if err := e.svc.CheckImageUpdates(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if _, ok := candidateOf(t, e, "web1", "web"); !ok {
		t.Error("no candidate after the check ran")
	}
}

func TestDailyPassChecksForNewerImages(t *testing.T) {
	e, _, _ := updateSetup(t, nil)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.RunDailyScansForTests(ctx); err != nil {
		t.Fatal(err)
	}
	if c, ok := candidateOf(t, e, "web1", "web"); !ok || c.Image != updNew {
		t.Errorf("candidate after the daily pass = %+v, %v; want %s", c, ok, updNew)
	}
	// A registry that is down never fails the pass.
	e.registry.Fail("acme/web", "1", 500)
	if err := e.svc.RunDailyScansForTests(ctx); err != nil {
		t.Errorf("the daily pass with a failing registry = %v, want nil", err)
	}
}

func TestVerdictOnTheReader(t *testing.T) {
	ctx := context.Background()
	critical := matchLine("CVE-2026-9", "Critical", "not-fixed", "", "newlib", "1.0")

	for _, tc := range []struct {
		name       string
		candidate  string
		play       func(p playedScan) *scanPlay // overrides the candidate's scan when set
		scan       string
		scanned    bool
		better     bool
		wantReason bool
	}{
		{name: "better: it fixes and adds nothing", candidate: resultText(busyboxLine), scan: UpdateScanOK, scanned: true, better: true},
		{name: "not better: the fix isn't there", candidate: resultText(zlibLine), scan: UpdateScanOK, scanned: true},
		{name: "not better: it adds a critical", candidate: resultText(critical), scan: UpdateScanOK, scanned: true},
		{name: "not scanned: the candidate's scan failed", scan: UpdateScanFailed, wantReason: true,
			play: func(playedScan) *scanPlay { return &scanPlay{Exit: 1} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := newScanEnv(t)
			playScans(t, e.nomad, func(p playedScan) scanPlay {
				switch {
				case p.Source == "database":
					return scanPlay{}
				case p.Image == updNew && tc.play != nil:
					return *tc.play(p)
				case p.Image == updNew:
					return scanPlay{Text: tc.candidate}
				}
				return scanPlay{Text: resultText(zlibLine)}
			})
			installScanner(t, e)
			deployApp(t, e, webApp("web1"))
			waitRun(t, e, updLive, 1)
			e.registry.AddIndex("acme/web", "1", updDigest2)
			if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
				t.Fatal(err)
			}
			waitRun(t, e, updNew, 1)
			view, err := e.svc.AppScan(ctx, "web1")
			if err != nil || len(view.Services) != 1 || view.Services[0].Update == nil {
				t.Fatalf("AppScan = %+v, %v", view, err)
			}
			u := view.Services[0].Update
			if u.Scan != tc.scan || u.Verdict.Scanned != tc.scanned || u.Verdict.Better != tc.better || (u.Reason != "") != tc.wantReason {
				t.Errorf("Update = %+v; want scan %s, scanned %v, better %v, reason %v", u, tc.scan, tc.scanned, tc.better, tc.wantReason)
			}
			apps, _ := e.store.ListApps(ctx)
			if better, _ := e.svc.betterCandidates(ctx, apps); (len(better) == 1) != tc.better {
				t.Errorf("betterCandidates = %v, want better=%v", better, tc.better)
			}
			// Operator › Security's Newer image column: the apps a better image is offered to, never a candidate that isn't.
			sums, err := e.svc.ImageScans(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var newer []ScanUse
			for _, sum := range sums {
				newer = append(newer, sum.Newer...)
			}
			if (len(newer) == 1) != tc.better || len(newer) == 1 && (newer[0].App != "web1" || newer[0].Service != "web") {
				t.Errorf("ImageScans Newer = %+v, want one use of web1/web exactly when better (%v)", newer, tc.better)
			}
		})
	}
}

func TestAFailedImageIsKeptAndMarkedOnTheView(t *testing.T) {
	e, _, _ := updateSetup(t, map[string]string{updLive: resultText(zlibLine)})
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	waitRun(t, e, updNew, 1)
	if err := e.store.MarkImageCandidateFailed(ctx, "web1", "web", updNew, e.svc.clock.Now()); err != nil {
		t.Fatal(err)
	}
	view, _ := e.svc.AppScan(ctx, "web1")
	if u := view.Services[0].Update; u == nil || !u.Failed || u.FailedImage != updNew || u.FailedAt.IsZero() {
		t.Errorf("Update = %+v; want failed for %s", u, updNew)
	}
	// The tag moves again: the failure stands for the old image only.
	e.registry.AddIndex("acme/web", "1", updDigest3)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	view, _ = e.svc.AppScan(ctx, "web1")
	if u := view.Services[0].Update; u == nil || u.Failed || u.FailedImage != updNew || u.Image != "acme/web@"+updDigest3 {
		t.Errorf("Update = %+v; want the new image, not failed, the old failure remembered", u)
	}
}

func TestAStaleCandidateIsNotShown(t *testing.T) {
	e, _, _ := updateSetup(t, nil)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	if err := e.store.UpsertImageCandidate(ctx, store.ImageCandidate{AppID: "web1", Service: "web", Kind: store.ImageKindTag,
		Current: "acme/web@sha256:" + strings.Repeat("9", 64), Ref: "acme/web:1", Image: updNew}); err != nil {
		t.Fatal(err)
	}
	view, err := e.svc.AppScan(ctx, "web1")
	if err != nil || len(view.Services) != 1 || view.Services[0].Update != nil {
		t.Errorf("AppScan = %+v, %v; want no update for a candidate that replaces something else", view, err)
	}
	apps, _ := e.store.ListApps(ctx)
	if better, err := e.svc.betterCandidates(ctx, apps); err != nil || len(better) != 0 {
		t.Errorf("betterCandidates = %v, %v; want none", better, err)
	}
}

func TestImageUpdateSettings(t *testing.T) {
	e, _ := newScanEnv(t)
	ctx := context.Background()
	e.registry.AddIndex("acme/web", "1.2.3", scanWebDigest)
	e.registry.AddIndex("acme/web", "latest", scanWebDigest)
	e.registry.AddPinned("acme/web@" + scanWebDigest)
	deployApp(t, e, versionedApp("ver", "acme/web:1.2.3"))
	deployApp(t, e, versionedApp("float", "acme/web:latest"))
	deployApp(t, e, versionedApp("pin", "acme/web@"+scanWebDigest))

	got, err := e.svc.ImageUpdateSettings(ctx, "ver")
	if err != nil || got.Auto != ImageAutoOff || got.Hour != nil || len(got.Versions) != 0 {
		t.Errorf("defaults = %+v, %v; want off, any hour, no versions", got, err)
	}
	if _, err := e.svc.ImageUpdateSettings(ctx, "ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("settings of a missing app = %v, want ErrNotFound", err)
	}

	bad := func(name, appID string, in ImageUpdateSettings, field string) {
		t.Helper()
		_, err := e.svc.SetImageUpdateSettings(ctx, appID, in)
		var fe *app.FieldError
		if !errors.As(err, &fe) || fe.Field != field {
			t.Errorf("%s: error = %v, want a field error on %s", name, err, field)
		}
	}
	bad("auto", "ver", ImageUpdateSettings{Auto: "always"}, "auto")
	bad("empty auto", "ver", ImageUpdateSettings{}, "auto")
	bad("hour", "ver", ImageUpdateSettings{Auto: ImageAutoTag, Hour: new(24)}, "hour")
	bad("negative hour", "ver", ImageUpdateSettings{Auto: ImageAutoTag, Hour: new(-1)}, "hour")
	bad("unknown service", "ver", ImageUpdateSettings{Auto: ImageAutoTag, Versions: map[string]string{"db": "patch"}}, "versions.db")
	bad("kind", "ver", ImageUpdateSettings{Auto: ImageAutoTag, Versions: map[string]string{"web": "major"}}, "versions.web")
	bad("a floating tag has no version", "float", ImageUpdateSettings{Auto: ImageAutoTag, Versions: map[string]string{"web": "patch"}}, "versions.web")
	bad("a digest has no version", "pin", ImageUpdateSettings{Auto: ImageAutoTag, Versions: map[string]string{"web": "patch"}}, "versions.web")
	if _, err := e.svc.SetImageUpdateSettings(ctx, "ghost", ImageUpdateSettings{Auto: ImageAutoTag}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("settings of a missing app = %v, want ErrNotFound", err)
	}

	// A floating tag may still be updated when it moves.
	if _, err := e.svc.SetImageUpdateSettings(ctx, "float", ImageUpdateSettings{Auto: ImageAutoTag, Hour: new(3)}); err != nil {
		t.Errorf("auto tag on a floating tag: %v", err)
	}
	// auto patch with no versions is allowed.
	in := ImageUpdateSettings{Auto: ImageAutoPatch, Hour: new(4), Versions: map[string]string{"web": "minor"}}
	saved, err := e.svc.SetImageUpdateSettings(ctx, "ver", in)
	if err != nil {
		t.Fatalf("SetImageUpdateSettings: %v", err)
	}
	got, err = e.svc.ImageUpdateSettings(ctx, "ver")
	if err != nil || got.Auto != ImageAutoPatch || got.Hour == nil || *got.Hour != 4 || got.Versions["web"] != "minor" || saved.Auto != got.Auto {
		t.Errorf("read back %+v, %v; want %+v", got, err, in)
	}
	if _, err := e.svc.SetImageUpdateSettings(ctx, "ver", ImageUpdateSettings{Auto: ImageAutoPatch}); err != nil {
		t.Errorf("auto patch with no versions: %v", err)
	}
	// The settings are in the app's scan view.
	playScans(t, e.nomad, everyScanOK(resultText()))
	installScanner(t, e)
	view, err := e.svc.AppScan(ctx, "float")
	if err != nil || view.Settings.Auto != ImageAutoTag || view.Settings.Hour == nil || *view.Settings.Hour != 3 {
		t.Errorf("AppScan settings = %+v, %v", view.Settings, err)
	}
}

// RequestImageUpdateCheck answers once the request is accepted, refuses what CheckImageUpdates refuses
// before it returns, and the check it starts finds the same candidate in the background.
func TestRequestImageUpdateCheckRunsInTheBackground(t *testing.T) {
	e, _, _ := updateSetup(t, nil)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	e.registry.AddIndex("acme/web", "1", updDigest2)

	if err := e.svc.RequestImageUpdateCheck(ctx, "ghost"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an app that doesn't exist = %v, want store.ErrNotFound", err)
	}
	if err := e.svc.RequestImageUpdateCheck(ctx, "web1"); err != nil {
		t.Fatalf("RequestImageUpdateCheck: %v", err)
	}
	waitFor(t, "the background check to store the candidate", func() bool {
		c, ok := candidateOf(t, e, "web1", "web")
		return ok && c.Image == updNew
	})
}
