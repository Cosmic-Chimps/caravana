package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/compose"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/hashicorp/nomad/api"
)

// The tests of updating images (feature 066, D8 and D10): the update the owner asks for and the
// pass that makes it by itself. The registry and Nomad are the fakes, and the scanner plays what
// each image holds (the live image has a fixable critical zlib finding, every newer one is clean).

const (
	updAPILive = "acme/api@" + updDigest4
	updAPINew  = "acme/api@" + updDigest3
)

// updateEnv is updateSetup with the live image of "web1" holding the zlib finding.
func updateEnv(t *testing.T) *env {
	t.Helper()
	e, _, _ := updateSetup(t, map[string]string{updLive: resultText(zlibLine, busyboxLine)})
	return e
}

// moveTag points acme/web:1 at the new digest, checks the app and waits for the candidate's scan.
func moveTag(t *testing.T, e *env, appID string, image string) {
	t.Helper()
	e.registry.AddIndex("acme/web", "1", strings.TrimPrefix(image, "acme/web@"))
	checkAndScan(t, e, appID, image)
}

func checkAndScan(t *testing.T, e *env, appID, candidate string) {
	t.Helper()
	if err := e.svc.CheckImageUpdates(context.Background(), appID); err != nil {
		t.Fatalf("CheckImageUpdates: %v", err)
	}
	waitRun(t, e, candidate, 1)
}

// deployments lists the app's deployments, newest first.
func deploymentsOf(t *testing.T, e *env, appID string) []store.DeploymentRecord {
	t.Helper()
	list, err := e.store.ListDeployments(context.Background(), appID, 20)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// runAuto drains a pass the scanner started by itself (the end of a candidate's scan kicks one) so
// the test's own call to the pass runs, then runs it.
func runAuto(t *testing.T, e *env) {
	t.Helper()
	for !e.svc.scan.autoRun.TryLock() {
		time.Sleep(time.Millisecond)
	}
	e.svc.scan.autoRun.Unlock()
	e.svc.runAutoUpdates(context.Background())
}

func deployerOf(project string, role Role) Principal {
	return Principal{PersonID: "dee", Email: "dee@example.com", OrgRole: OrgMember, Roles: []ProjectRole{{Project: project, Role: role}}}
}

func TestUpdateDeploysTheScannedDigestEvenAfterTheTagMovedAgain(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	moveTag(t, e, "web1", updNew)
	// The tag moves once more before the owner clicks: the update is the image that was scanned.
	e.registry.AddIndex("acme/web", "1", updDigest3)

	res, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatalf("UpdateImages: %v", err)
	}
	if res.ImageUpdate == nil || len(res.ImageUpdate.Services) != 1 {
		t.Fatalf("the answer's image update = %+v", res.ImageUpdate)
	}
	rec := waitFinal(t, e.store, res.Deployment.ID)
	if rec.Status != store.StatusHealthy || rec.Deployment.Digests["web"] != updNew {
		t.Fatalf("deployment = %s with %v (%s); want healthy on %s", rec.Status, rec.Deployment.Digests, rec.Error, updNew)
	}
	want := app.ImageUpdateService{Service: "web", From: updLive, To: updNew, Ref: "acme/web:1", Kind: ImageUpdateTag, FixesCritical: 1}
	if rec.ImageUpdate == nil || len(rec.ImageUpdate.Services) != 1 || rec.ImageUpdate.Services[0] != want {
		t.Errorf("recorded image update = %+v, want %+v", rec.ImageUpdate, want)
	}
	if rec.Deployment.Trigger != app.TriggerConsole {
		t.Errorf("trigger = %q, want console", rec.Deployment.Trigger)
	}
	stored, err := e.store.GetApp(ctx, "web1")
	if err != nil || stored.App.Services[0].Image != "acme/web:1" {
		t.Errorf("the stored image = %q, %v; a moved tag leaves it as it is", stored.App.Services[0].Image, err)
	}
	// The applied candidate's row is gone: the next check finds a newer one.
	waitFor(t, "the applied candidate to go", func() bool {
		_, ok := candidateOf(t, e, "web1", "web")
		return !ok
	})
}

func TestUpdateKeepsEveryOtherServiceOnItsDigest(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	e.registry.AddIndex("acme/api", "1", updDigest4)
	a := webApp("duo")
	a.Services = append(a.Services, app.Service{Name: "api", Image: "acme/api:1", Ports: []app.Port{{Name: "http", ContainerPort: 90}}, Health: &app.HealthCheck{Path: "/"}})
	deployApp(t, e, a)
	waitRun(t, e, updLive, 1)

	// Both tags move; only web's new image fixes anything.
	e.registry.AddIndex("acme/web", "1", updDigest2)
	e.registry.AddIndex("acme/api", "1", updDigest3)
	if err := e.svc.CheckImageUpdates(ctx, "duo"); err != nil {
		t.Fatal(err)
	}
	waitRun(t, e, updNew, 1)
	waitRun(t, e, updAPINew, 1)

	// Naming the service whose candidate fixes nothing is refused, naming the field.
	_, err := e.svc.UpdateImages(ctx, "duo", []string{"web", "api"}, Condition{}, app.TriggerConsole)
	var refusal *RefusalError
	if !errors.As(err, &refusal) || refusal.Field != "services[1]" || !errors.Is(err, ErrNoImageUpdate) {
		t.Fatalf("UpdateImages of a service with no better image = %v; want a RefusalError at services[1]", err)
	}

	res, err := e.svc.UpdateImages(ctx, "duo", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatalf("UpdateImages: %v", err)
	}
	rec := waitFinal(t, e.store, res.Deployment.ID)
	if rec.Status != store.StatusHealthy {
		t.Fatalf("deployment ended %s: %s", rec.Status, rec.Error)
	}
	if rec.Deployment.Digests["web"] != updNew || rec.Deployment.Digests["api"] != updAPILive {
		t.Errorf("digests = %v; want web on %s and api still on %s (its tag moved, it must not)", rec.Deployment.Digests, updNew, updAPILive)
	}
	if len(rec.ImageUpdate.Services) != 1 || rec.ImageUpdate.Services[0].Service != "web" {
		t.Errorf("image update = %+v, want web alone", rec.ImageUpdate)
	}
}

func TestUpdateToANewerVersionRewritesTheImageAndTheKeptComposeFile(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	e.registry.AddIndex("acme/web", "1.2.3", scanWebDigest)
	e.registry.AddIndex("acme/web", "1.2.4", updDigest2)
	e.registry.AddTags("acme/web", "1.2.3", "1.2.4")
	file := "# the owner's file\nservices:\n  web:\n    image: acme/web:1.2.3 # pinned by hand\n    ports: [\"8080:80\"]\n"
	first, err := e.svc.DeployCompose(ctx, "kept", compose.Request{Compose: file}, app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if rec := waitFinal(t, e.store, first.Deployment.ID); rec.Status != store.StatusHealthy {
		t.Fatalf("first deploy ended %s: %s", rec.Status, rec.Error)
	}
	// Auto stays off: the end of the candidate's scan starts the automatic pass, which would make the update
	// before the owner's.
	if _, err := e.svc.SetImageUpdateSettings(ctx, "kept", ImageUpdateSettings{Auto: ImageAutoOff, Versions: map[string]string{"web": ImageUpdatePatch}}); err != nil {
		t.Fatal(err)
	}
	checkAndScan(t, e, "kept", updNew)

	// A deploy-level person may do it: an update is an images-only change, even for a kept file.
	res, err := e.svc.UpdateImages(asPerson(deployerOf("default", RoleDeploy)), "kept", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatalf("UpdateImages: %v", err)
	}
	rec := waitFinal(t, e.store, res.Deployment.ID)
	if rec.Status != store.StatusHealthy || rec.Deployment.Digests["web"] != updNew {
		t.Fatalf("deployment = %s with %v (%s)", rec.Status, rec.Deployment.Digests, rec.Error)
	}
	stored, err := e.store.GetApp(ctx, "kept")
	if err != nil {
		t.Fatal(err)
	}
	if stored.App.Services[0].Image != "acme/web:1.2.4" {
		t.Errorf("stored image = %q, want acme/web:1.2.4", stored.App.Services[0].Image)
	}
	if stored.Compose == nil || !strings.Contains(stored.Compose.Compose, "image: acme/web:1.2.4 # pinned by hand") || !strings.Contains(stored.Compose.Compose, "# the owner's file") {
		t.Errorf("kept file = %+v; want the image rewritten with the owner's comments kept", stored.Compose)
	}
	for _, w := range rec.Warnings {
		if strings.Contains(w.Message, "dropped") {
			t.Errorf("warning %q: the file must be kept", w.Message)
		}
	}
	if rec.Compose == nil || !strings.Contains(rec.Compose.Compose, "acme/web:1.2.4") {
		t.Errorf("the deployment's file = %+v, want the new image", rec.Compose)
	}
	if want := (app.ImageUpdateService{Service: "web", From: updLive, To: updNew, Ref: "acme/web:1.2.4", Kind: ImageUpdatePatch, FixesCritical: 1}); rec.ImageUpdate == nil || rec.ImageUpdate.Services[0] != want {
		t.Errorf("recorded image update = %+v, want %+v", rec.ImageUpdate, want)
	}
}

func TestUpdateOfAMovedTagKeepsTheComposeFile(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	file := "services:\n  web:\n    image: acme/web:1\n    ports: [\"8080:80\"]\n"
	first, err := e.svc.DeployCompose(ctx, "kept", compose.Request{Compose: file}, app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	waitFinal(t, e.store, first.Deployment.ID)
	moveTag(t, e, "kept", updNew)

	res, err := e.svc.UpdateImages(asPerson(deployerOf("default", RoleDeploy)), "kept", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatalf("UpdateImages: %v", err)
	}
	rec := waitFinal(t, e.store, res.Deployment.ID)
	if rec.Status != store.StatusHealthy || rec.Deployment.Digests["web"] != updNew {
		t.Fatalf("deployment = %s with %v (%s)", rec.Status, rec.Deployment.Digests, rec.Error)
	}
	stored, _ := e.store.GetApp(ctx, "kept")
	if stored.Compose == nil || stored.Compose.Compose != file || rec.Compose == nil {
		t.Errorf("kept file = %+v, deployment's %+v; want the file untouched and kept", stored.Compose, rec.Compose)
	}
	for _, w := range rec.Warnings {
		if strings.Contains(w.Message, "dropped") {
			t.Errorf("warning %q: the file must be kept", w.Message)
		}
	}
}

func TestUpdateRefusals(t *testing.T) {
	ctx := context.Background()

	t.Run("an app with no candidate", func(t *testing.T) {
		e := updateEnv(t)
		deployApp(t, e, webApp("web1"))
		if _, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole); !errors.Is(err, ErrNoImageUpdate) {
			t.Errorf("UpdateImages = %v, want ErrNoImageUpdate", err)
		}
		if _, err := e.svc.UpdateImages(ctx, "nope", nil, Condition{}, app.TriggerConsole); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("UpdateImages of an unknown app = %v, want store.ErrNotFound", err)
		}
	})

	t.Run("a candidate that fixes nothing is not better", func(t *testing.T) {
		e, _, _ := updateSetup(t, map[string]string{updLive: resultText(zlibLine), updNew: resultText(zlibLine)})
		deployApp(t, e, webApp("web1"))
		moveTag(t, e, "web1", updNew)
		if _, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole); !errors.Is(err, ErrNoImageUpdate) {
			t.Errorf("UpdateImages = %v, want ErrNoImageUpdate", err)
		}
		var refusal *RefusalError
		if _, err := e.svc.UpdateImages(ctx, "web1", []string{"web"}, Condition{}, app.TriggerConsole); !errors.As(err, &refusal) || refusal.Field != "services[0]" {
			t.Errorf("UpdateImages naming web = %v, want a refusal at services[0]", err)
		}
		if _, err := e.svc.UpdateImages(ctx, "web1", []string{"ghost"}, Condition{}, app.TriggerConsole); !errors.As(err, &refusal) || refusal.Field != "services[0]" {
			t.Errorf("UpdateImages naming a service that isn't there = %v, want a refusal at services[0]", err)
		}
		if n := len(deploymentsOf(t, e, "web1")); n != 1 {
			t.Errorf("%d deployments, want the first alone", n)
		}
	})

	t.Run("the newest deployment isn't the one running", func(t *testing.T) {
		e := updateEnv(t)
		deployApp(t, e, webApp("web1"))
		moveTag(t, e, "web1", updNew)
		e.nomad.Default(api.Deployment{Status: api.DeploymentStatusRunning}, api.Deployment{Status: api.DeploymentStatusFailed, StatusDescription: "Failed due to progress deadline"})
		bad := webApp("web1")
		bad.Services[0].Env = []app.EnvVar{{Name: "X", Value: "1"}}
		// The tag pointed at the new digest, which is what this deploy would run: pin it back first.
		e.registry.AddIndex("acme/web", "1", scanWebDigest)
		rec, err := e.svc.Deploy(ctx, bad, app.TriggerManual)
		if err != nil {
			t.Fatal(err)
		}
		if rec = waitFinal(t, e.store, rec.Deployment.ID); rec.Status == store.StatusHealthy {
			t.Fatalf("setup: the second deployment ended %s", rec.Status)
		}
		if _, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole); !errors.Is(err, ErrNoImageUpdate) {
			t.Errorf("UpdateImages = %v, want ErrNoImageUpdate while a failed deployment is the newest", err)
		}
	})

	t.Run("a stopped app", func(t *testing.T) {
		e := updateEnv(t)
		deployApp(t, e, webApp("web1"))
		moveTag(t, e, "web1", updNew)
		if _, err := e.svc.StopApp(ctx, "web1", app.TriggerManual); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole); !errors.Is(err, ErrAppStopped) {
			t.Errorf("UpdateImages = %v, want ErrAppStopped", err)
		}
	})

	t.Run("a viewer", func(t *testing.T) {
		e := updateEnv(t)
		deployApp(t, e, webApp("web1"))
		moveTag(t, e, "web1", updNew)
		if _, err := e.svc.UpdateImages(asPerson(deployerOf("default", RoleView)), "web1", nil, Condition{}, app.TriggerConsole); !errors.Is(err, ErrNotAllowed) {
			t.Errorf("UpdateImages as a viewer = %v, want ErrNotAllowed", err)
		}
		if n := len(deploymentsOf(t, e, "web1")); n != 1 {
			t.Errorf("%d deployments, want the first alone", n)
		}
	})

	t.Run("an app that changed since the revision the caller read", func(t *testing.T) {
		e := updateEnv(t)
		deployApp(t, e, webApp("web1"))
		moveTag(t, e, "web1", updNew)
		if _, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{IfRevision: "0000000000000000"}, app.TriggerConsole); !errors.Is(err, ErrAppChanged) {
			t.Errorf("UpdateImages = %v, want ErrAppChanged", err)
		}
	})
}

func TestAFailedUpdateMarksItsImageAndTheAutoPassSkipsItUntilTheImageChanges(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	moveTag(t, e, "web1", updNew)

	// The update's rollout fails and reverts.
	e.nomad.Default(api.Deployment{Status: api.DeploymentStatusRunning}, api.Deployment{Status: api.DeploymentStatusFailed, StatusDescription: "Failed due to progress deadline"})
	res, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatal(err)
	}
	if rec := waitFinal(t, e.store, res.Deployment.ID); rec.Status == store.StatusHealthy {
		t.Fatalf("setup: the update ended %s", rec.Status)
	}
	var c store.ImageCandidate
	waitFor(t, "the failed image to be marked", func() bool {
		var ok bool
		c, ok = candidateOf(t, e, "web1", "web")
		return ok && c.FailedImage == updNew
	})
	if c.FailedAt.IsZero() {
		t.Errorf("failed_at is empty")
	}

	// The live image is the newest again (a deploy of the same digest), and the owner turns auto on: the
	// failed image is not applied on its own.
	e.nomad.Succeed()
	e.registry.AddIndex("acme/web", "1", scanWebDigest)
	again := webApp("web1")
	again.Services[0].Env = []app.EnvVar{{Name: "X", Value: "1"}}
	rec, err := e.svc.Deploy(ctx, again, app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	if rec = waitFinal(t, e.store, rec.Deployment.ID); rec.Status != store.StatusHealthy || rec.Deployment.Digests["web"] != updLive {
		t.Fatalf("setup: deployment ended %s on %v", rec.Status, rec.Deployment.Digests)
	}
	if _, err := e.svc.SetImageUpdateSettings(ctx, "web1", ImageUpdateSettings{Auto: ImageAutoTag}); err != nil {
		t.Fatal(err)
	}
	before := len(deploymentsOf(t, e, "web1"))
	runAuto(t, e)
	time.Sleep(30 * time.Millisecond)
	if n := len(deploymentsOf(t, e, "web1")); n != before {
		t.Fatalf("%d deployments after the pass, want %d: the failed image must not be applied on its own", n, before)
	}

	// The tag points at another image: it is a new candidate, and the pass applies it.
	e.registry.AddIndex("acme/web", "1", updDigest3)
	checkAndScan(t, e, "web1", "acme/web@"+updDigest3)
	runAuto(t, e)
	waitFor(t, "the automatic update", func() bool { return len(deploymentsOf(t, e, "web1")) == before+1 })
	latest := deploymentsOf(t, e, "web1")[0]
	if latest.Deployment.Trigger != app.TriggerAutoUpdate || latest.ImageUpdate == nil || latest.ImageUpdate.Services[0].To != "acme/web@"+updDigest3 {
		t.Errorf("latest deployment = trigger %q, update %+v", latest.Deployment.Trigger, latest.ImageUpdate)
	}
	if rec := waitFinal(t, e.store, latest.Deployment.ID); rec.Status != store.StatusHealthy {
		t.Errorf("the automatic update ended %s: %s", rec.Status, rec.Error)
	}
}

func TestAutoUpdates(t *testing.T) {
	ctx := context.Background()

	// versioned sets up app "ver" on acme/web:1.2.3 with the candidate of the chosen line on offer and
	// the settings saved before the check, as the end of the candidate's scan starts the pass by itself:
	// a pass that starts then judges the same settings the test means. hour limits it to that UTC hour.
	versioned := func(t *testing.T, line string, auto string, hour *int) *env {
		t.Helper()
		e := updateEnv(t)
		e.registry.AddIndex("acme/web", "1.2.3", scanWebDigest)
		e.registry.AddIndex("acme/web", "1.2.4", updDigest2)
		e.registry.AddIndex("acme/web", "1.3.0", updDigest3)
		e.registry.AddTags("acme/web", "1.2.3", "1.2.4", "1.3.0")
		deployApp(t, e, versionedApp("ver", "acme/web:1.2.3"))
		if _, err := e.svc.SetImageUpdateSettings(ctx, "ver", ImageUpdateSettings{Auto: auto, Hour: hour, Versions: map[string]string{"web": line}}); err != nil {
			t.Fatal(err)
		}
		image := updNew
		if line == ImageUpdateMinor {
			image = "acme/web@" + updDigest3
		}
		checkAndScan(t, e, "ver", image)
		return e
	}
	noNewDeployment := func(t *testing.T, e *env, why string) {
		t.Helper()
		runAuto(t, e)
		time.Sleep(30 * time.Millisecond)
		if n := len(deploymentsOf(t, e, "ver")); n != 1 {
			t.Errorf("%d deployments (%s), want the first alone", n, why)
		}
	}

	t.Run("off does nothing", func(t *testing.T) {
		e := versioned(t, ImageUpdatePatch, ImageAutoOff, nil)
		noNewDeployment(t, e, "auto is off")
	})

	t.Run("tag does not apply a newer version", func(t *testing.T) {
		e := versioned(t, ImageUpdatePatch, ImageAutoTag, nil)
		noNewDeployment(t, e, "auto tag, and the candidate is a patch")
	})

	t.Run("patch applies a patch candidate", func(t *testing.T) {
		e := versioned(t, ImageUpdatePatch, ImageAutoPatch, nil)
		runAuto(t, e)
		waitFor(t, "the automatic update", func() bool { return len(deploymentsOf(t, e, "ver")) == 2 })
		rec := deploymentsOf(t, e, "ver")[0]
		if rec.Deployment.Trigger != app.TriggerAutoUpdate || rec.Deployment.Actor != "" {
			t.Errorf("trigger %q, actor %q; want autoupdate by Caravana itself", rec.Deployment.Trigger, rec.Deployment.Actor)
		}
		rec = waitFinal(t, e.store, rec.Deployment.ID)
		stored, _ := e.store.GetApp(ctx, "ver")
		if rec.Status != store.StatusHealthy || stored.App.Services[0].Image != "acme/web:1.2.4" {
			t.Errorf("deployment %s, image %q; want healthy on acme/web:1.2.4", rec.Status, stored.App.Services[0].Image)
		}
		// Once more: nothing is left to apply and the app was just tried.
		runAuto(t, e)
		time.Sleep(30 * time.Millisecond)
		if n := len(deploymentsOf(t, e, "ver")); n != 2 {
			t.Errorf("%d deployments after a second pass, want 2", n)
		}
	})

	t.Run("patch never applies a minor candidate", func(t *testing.T) {
		e := versioned(t, ImageUpdateMinor, ImageAutoPatch, nil)
		c, ok := candidateOf(t, e, "ver", "web")
		if !ok || c.Kind != store.ImageKindMinor {
			t.Fatalf("setup: candidate = %+v, %v; want a minor one", c, ok)
		}
		noNewDeployment(t, e, "a minor candidate is offered, never applied")
	})

	t.Run("outside the hour nothing, then the hour arrives", func(t *testing.T) {
		hour := 5
		e := versioned(t, ImageUpdatePatch, ImageAutoPatch, &hour)
		noNewDeployment(t, e, "it is 03:00 and the hour is 05")
		e.svc.clock.(*fakeClock).Advance(2 * time.Hour)
		runAuto(t, e)
		waitFor(t, "the update at its hour", func() bool { return len(deploymentsOf(t, e, "ver")) == 2 })
	})

	t.Run("an app that changed since the pass read it is skipped", func(t *testing.T) {
		hour := 5
		e := versioned(t, ImageUpdatePatch, ImageAutoPatch, &hour)
		rec, err := e.store.GetApp(ctx, "ver")
		if err != nil {
			t.Fatal(err)
		}
		better, err := e.svc.betterCandidates(ctx, []store.AppRecord{rec})
		if err != nil || len(better) != 1 {
			t.Fatalf("betterCandidates = %+v, %v", better, err)
		}
		// The end of the candidate's scan and the scanner's round start passes of their own. Lock waits for
		// one that runs, and while it is held a pass that starts later does nothing: none can run inside the
		// hour with the real revision, deploy and count the attempt.
		e.svc.scan.autoRun.Lock()
		defer e.svc.scan.autoRun.Unlock()
		e.svc.clock.(*fakeClock).Advance(2 * time.Hour) // inside the hour
		rec.Revision = "0000000000000000"               // what the pass read, before the owner saved
		e.svc.autoUpdateApp(ctx, rec, better, e.svc.clock.Now().UTC())
		if n := len(deploymentsOf(t, e, "ver")); n != 1 {
			t.Errorf("%d deployments, want none made on a stale revision", n)
		}
		// Not an attempt: the app may be tried again at once.
		if !e.svc.markAutoAttempt("ver", e.svc.clock.Now().UTC()) {
			t.Errorf("the stale revision counted as an attempt")
		}
	})

	t.Run("an app is tried at most once an hour", func(t *testing.T) {
		e := updateEnv(t)
		now := e.svc.clock.Now().UTC()
		if !e.svc.markAutoAttempt("a", now) || e.svc.markAutoAttempt("a", now.Add(59*time.Minute)) || !e.svc.markAutoAttempt("a", now.Add(61*time.Minute)) {
			t.Errorf("attempts at 0, 59 and 61 minutes should be allowed, refused, allowed")
		}
		if !e.svc.markAutoAttempt("b", now) {
			t.Errorf("another app has its own hour")
		}
	})

	t.Run("a stopped app is left alone", func(t *testing.T) {
		hour := 5
		e := versioned(t, ImageUpdatePatch, ImageAutoPatch, &hour)
		if _, err := e.svc.StopApp(ctx, "ver", app.TriggerManual); err != nil {
			t.Fatal(err)
		}
		e.svc.clock.(*fakeClock).Advance(2 * time.Hour)
		noNewDeployment(t, e, "the app is stopped")
	})
}

func TestAutoUpdateStartsAfterACandidateIsScanned(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	if _, err := e.svc.SetImageUpdateSettings(ctx, "web1", ImageUpdateSettings{Auto: ImageAutoTag}); err != nil {
		t.Fatal(err)
	}
	// No call to the pass: the end of the candidate's scan starts it.
	e.registry.AddIndex("acme/web", "1", updDigest2)
	if err := e.svc.CheckImageUpdates(ctx, "web1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the update the scan's end started", func() bool { return len(deploymentsOf(t, e, "web1")) == 2 })
	if rec := deploymentsOf(t, e, "web1")[0]; rec.Deployment.Trigger != app.TriggerAutoUpdate {
		t.Errorf("trigger = %q, want autoupdate", rec.Deployment.Trigger)
	}
}

func TestAnUpdatedDeploymentSaysSoInTheAuditAndTheNotification(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	moveTag(t, e, "web1", updNew)
	res, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerAutoUpdate)
	if err != nil {
		t.Fatal(err)
	}
	rec := waitFinal(t, e.store, res.Deployment.ID)
	if got := startedBy(rec.Deployment.Trigger); got != ", started by image updates" {
		t.Errorf("startedBy = %q", got)
	}
	if got := triggerLead(string(rec.Deployment.Trigger)); got != "by image updates" {
		t.Errorf("triggerLead = %q", got)
	}
	events, _, _ := e.store.ListAuditEvents(ctx, store.AuditFilter{Limit: 50})
	found := false
	for _, ev := range events {
		if ev.Record != nil && ev.Record.ID == rec.Deployment.ID {
			found = true
			var moved bool
			for _, c := range ev.Changes {
				moved = moved || strings.HasSuffix(c.Path, "web].image pinned") && c.To == updNew
			}
			if !moved {
				t.Errorf("audit changes = %+v, want the pinned image's change", ev.Changes)
			}
		}
	}
	if !found {
		t.Errorf("no audit entry names deployment %s", rec.Deployment.ID)
	}
}

func TestAnUpdateThatFailsBeforeNomadRanItMarksNothing(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	moveTag(t, e, "web1", updNew)

	// Nomad can't be reached: the deployment fails before the image ever ran, which says nothing about it.
	e.nomad.Down()
	res, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole)
	if err == nil {
		rec := waitFinal(t, e.store, res.Deployment.ID)
		if rec.Status == store.StatusHealthy {
			t.Fatalf("setup: the update ended healthy with Nomad down")
		}
	}
	e.nomad.Up()
	time.Sleep(30 * time.Millisecond)
	if c, ok := candidateOf(t, e, "web1", "web"); !ok || c.FailedImage != "" {
		t.Errorf("candidate = %+v, %v; want it kept and not marked failed", c, ok)
	}
}

func TestAfterAFailedUpdateTheCheckGoesOnAndTheOwnerMayRetry(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	moveTag(t, e, "web1", updNew)

	e.nomad.Default(api.Deployment{Status: api.DeploymentStatusRunning}, api.Deployment{Status: api.DeploymentStatusFailed, StatusDescription: "Failed due to progress deadline"})
	res, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatal(err)
	}
	if rec := waitFinal(t, e.store, res.Deployment.ID); rec.Status == store.StatusHealthy {
		t.Fatalf("setup: the update ended %s", rec.Status)
	}
	waitFor(t, "the failed image to be marked", func() bool {
		c, ok := candidateOf(t, e, "web1", "web")
		return ok && c.FailedImage == updNew
	})

	// The failed update isn't in the way: the tag moves again and the check finds the newer image.
	e.nomad.Succeed()
	e.registry.AddIndex("acme/web", "1", updDigest3)
	checkAndScan(t, e, "web1", "acme/web@"+updDigest3)
	c, ok := candidateOf(t, e, "web1", "web")
	if !ok || c.Image != "acme/web@"+updDigest3 {
		t.Fatalf("candidate after a failed update = %+v, %v; want the newer image", c, ok)
	}

	// And the owner may update by hand, with no other deploy in between.
	res, err = e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerConsole)
	if err != nil {
		t.Fatalf("UpdateImages after a failed update: %v", err)
	}
	if rec := waitFinal(t, e.store, res.Deployment.ID); rec.Status != store.StatusHealthy || rec.Deployment.Digests["web"] != "acme/web@"+updDigest3 {
		t.Errorf("the retry ended %s on %v: %s", rec.Status, rec.Deployment.Digests, rec.Error)
	}
}

func TestTheAutoPassLeavesAnAppTheGateWouldRefuse(t *testing.T) {
	ctx := context.Background()
	// web's live image and api's both hold the zlib critical; only web's tag moves to a clean image.
	e, _, _ := updateSetup(t, map[string]string{updLive: resultText(zlibLine, busyboxLine), updAPILive: resultText(zlibLine)})
	e.registry.AddIndex("acme/api", "1", updDigest4)
	a := webApp("duo")
	a.Services = append(a.Services, app.Service{Name: "api", Image: "acme/api:1", Ports: []app.Port{{Name: "http", ContainerPort: 90}}, Health: &app.HealthCheck{Path: "/"}})
	deployApp(t, e, a)
	waitRun(t, e, updLive, 1)
	waitRun(t, e, updAPILive, 1)
	if _, err := e.svc.SetScanSettings(ctx, ScanSettings{NotifyLevel: "critical", RefuseFixableCritical: true, DailyHour: 4}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetImageUpdateSettings(ctx, "duo", ImageUpdateSettings{Auto: ImageAutoTag}); err != nil {
		t.Fatal(err)
	}
	e.registry.AddIndex("acme/web", "1", updDigest2)
	checkAndScan(t, e, "duo", updNew)

	// The gate would refuse api's image, which the update keeps: the pass leaves the app.
	runAuto(t, e)
	time.Sleep(30 * time.Millisecond)
	if n := len(deploymentsOf(t, e, "duo")); n != 1 {
		t.Fatalf("%d deployments with the gate on, want the first alone", n)
	}

	// With the gate off, the same pass updates web.
	if _, err := e.svc.SetScanSettings(ctx, ScanSettings{NotifyLevel: "critical", DailyHour: 4}); err != nil {
		t.Fatal(err)
	}
	runAuto(t, e)
	waitFor(t, "the automatic update", func() bool { return len(deploymentsOf(t, e, "duo")) == 2 })
	if latest := deploymentsOf(t, e, "duo")[0]; latest.Deployment.Trigger != app.TriggerAutoUpdate {
		t.Errorf("latest trigger = %q, want autoupdate", latest.Deployment.Trigger)
	}
}

func TestAnUpdateWithNoConditionNeverOverwritesADeployMadeMeanwhile(t *testing.T) {
	e := updateEnv(t)
	ctx := context.Background()
	deployApp(t, e, webApp("web1"))
	moveTag(t, e, "web1", updNew)

	// The owner saves a change while the update is between its read of the app and its save.
	changed := webApp("web1")
	changed.Services[0].Env = []app.EnvVar{{Name: "OWNER", Value: "kept"}}
	e.svc.scan.afterUpdateRead = func() {
		e.svc.scan.afterUpdateRead = nil
		if _, err := e.svc.Deploy(ctx, changed, app.TriggerManual); err != nil {
			t.Errorf("the owner's deploy: %v", err)
		}
	}
	_, err := e.svc.UpdateImages(ctx, "web1", nil, Condition{}, app.TriggerManual)
	if !errors.Is(err, ErrAppChanged) {
		t.Fatalf("UpdateImages with no condition after a save = %v; want ErrAppChanged", err)
	}
	stored, err := e.store.GetApp(ctx, "web1")
	if err != nil {
		t.Fatal(err)
	}
	if env := stored.App.Services[0].Env; len(env) != 1 || env[0].Value != "kept" {
		t.Errorf("stored env = %+v; the owner's change was overwritten", env)
	}
}
