package deploy

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/app/apptest"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// threeServices is an app of three services: web and db with a port, worker
// without. They share one image digest, which is enough: each group is its
// own translation.
func threeServices() (app.App, app.Deployment) {
	a := whoami()
	web := a.Services[0]
	web.Domains = nil
	web.Replicas = new(1)
	db := web
	db.Name = "db"
	worker := web
	worker.Name = "worker"
	worker.Ports, worker.Health = nil, nil
	a.Services = []app.Service{web, worker, db}
	return a, app.Deployment{ID: "d1", Trigger: app.TriggerManual, Digests: map[string]string{
		"web": apptest.WhoamiDigest, "worker": apptest.WhoamiDigest, "db": apptest.WhoamiDigest,
	}}
}

// markersOf reads the deployment marker of each group of the live job.
func markersOf(job *api.Job) map[string]string {
	out := map[string]string{}
	for _, g := range job.TaskGroups {
		out[*g.Name] = g.Meta[nomadjob.MetaDeployment]
	}
	return out
}

// findGroup is job's group called name, or nil.
func findGroup(job *api.Job, name string) *api.TaskGroup {
	for _, g := range job.TaskGroups {
		if *g.Name == name {
			return g
		}
	}
	return nil
}

func wantMarkers(t *testing.T, got map[string]string, want map[string]string) {
	t.Helper()
	for name, id := range want {
		if got[name] != id {
			t.Errorf("group %s carries %q, want %q (all: %v)", name, got[name], id, got)
		}
	}
}

func TestRegisterRollsOnlyWhatChanged(t *testing.T) {
	ctx := context.Background()

	// deployFirst registers d1 and makes its version Stable, as a successful rollout does.
	deployFirst := func(t *testing.T, prepare ...func(a *app.App)) (*Deployer, *threeFixture) {
		t.Helper()
		d, _, nomad := newTestDeployer(t)
		a, dep := threeServices()
		for _, p := range prepare {
			p(&a)
		}
		reg, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil)
		if err != nil {
			t.Fatalf("first Register() = %v", err)
		}
		if reg.Unchanged {
			t.Error("the first deploy is Unchanged")
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d1"})
		wantMarkers(t, markersOf(nomad.Job("whoami")), map[string]string{"web": "d1", "worker": "d1", "db": "d1"})
		nomad.SetStable("whoami", 0)
		return d, &threeFixture{app: a, nomad: nomad}
	}
	second := func(f *threeFixture, mutate func(a *app.App)) (app.App, app.Deployment) {
		a := f.app
		a.Services = append([]app.Service(nil), a.Services...)
		mutate(&a)
		_, dep := threeServices()
		dep.ID = "d2"
		return a, dep
	}

	t.Run("one service changed", func(t *testing.T) {
		d, f := deployFirst(t)
		a, dep := second(f, func(a *app.App) { a.Services[1].Env = []app.EnvVar{{Name: "MODE", Value: "fast"}} })
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		want := map[string]string{"web": "d1", "worker": "d2", "db": "d1"}
		wantMarkers(t, reg.Markers, want)
		wantMarkers(t, markersOf(f.nomad.Job("whoami")), want)
		if reg.Unchanged || reg.JobVersion == nil || *reg.JobVersion != 1 {
			t.Errorf("Unchanged = %v, JobVersion = %v; want a new version 1", reg.Unchanged, reg.JobVersion)
		}
	})

	t.Run("a service added and removed", func(t *testing.T) {
		// Task zk3k: the names sidecars read the app's own names from its
		// variable, so a new service changes no other group. Every service has
		// a name, the worker too.
		d, f := deployFirst(t)
		namesPath := nomadjob.NamesVariablePath("whoami")
		if got, want := f.nomad.Variable(namesPath), map[string]string{"web": "whoami-web-internal", "db": "whoami-db-internal", "worker": "whoami-worker-internal"}; !maps.Equal(got, want) {
			t.Errorf("names after the first deploy = %v, want %v", got, want)
		}
		a, dep := second(f, func(a *app.App) {
			cache := a.Services[0]
			cache.Name = "cache"
			a.Services = append(a.Services, cache)
		})
		dep.Digests["cache"] = apptest.WhoamiDigest
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d1", "cache": "d2"})
		if got := f.nomad.Variable(namesPath); got["cache"] != "whoami-cache-internal" || len(got) != 4 {
			t.Errorf("names after adding cache = %v", got)
		}
		f.nomad.SetStable("whoami", 1)

		// Removing it replaces nothing else; its name stays listed until the
		// next deploy, in case this one is reverted.
		a, dep = second(f, func(a *app.App) {})
		dep.ID = "d3"
		reg, err = d.Register(ctx, a, dep, ownsIDs("d1", "d2"), nil, nil)
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d1"})
		if _, named := reg.Markers["cache"]; named {
			t.Errorf("Markers = %v, want cache, which only stops, left out", reg.Markers)
		}
		if got := f.nomad.Variable(namesPath); len(got) != 4 {
			t.Errorf("names right after removing cache = %v, want cache still listed", got)
		}
		// Task 423s: cache stays in the job at count 0 for this deploy, so
		// Nomad's volume check still finds its copies' group.
		if g := findGroup(f.nomad.Job("whoami"), "cache"); g == nil || *g.Count != 0 || g.Meta[nomadjob.MetaDeployment] != "d2" {
			t.Fatalf("cache right after its removal = %+v, want the group at count 0 with its marker d2", g)
		}
		f.nomad.SetStable("whoami", 2)
		dep.ID = "d4"
		if _, err := d.Register(ctx, a, dep, ownsIDs("d1", "d2", "d3"), nil, nil); err != nil {
			t.Fatalf("Register() = %v", err)
		}
		if got := f.nomad.Variable(namesPath); len(got) != 3 || got["cache"] != "" {
			t.Errorf("names a deploy later = %v, want web, db and worker", got)
		}
		if g := findGroup(f.nomad.Job("whoami"), "cache"); g != nil {
			t.Errorf("cache a deploy later = %+v, want the group gone", g)
		}

		// Deleting the app's jobs takes the list with them.
		if err := d.DeleteAppJobs(ctx, "whoami"); err != nil {
			t.Fatal(err)
		}
		if got := f.nomad.Variable(namesPath); got != nil {
			t.Errorf("names after DeleteAppJobs = %v", got)
		}
	})

	t.Run("a removed service added back", func(t *testing.T) {
		// A group at count 0 runs nothing: the service added back under its
		// name starts copies, so it carries this deployment's marker.
		d, f := deployFirst(t)
		a, dep := second(f, func(a *app.App) { a.Services = []app.Service{a.Services[0], a.Services[2]} })
		delete(dep.Digests, "worker")
		if _, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil); err != nil {
			t.Fatalf("Register() = %v", err)
		}
		f.nomad.SetStable("whoami", 1)
		a, dep = second(f, func(a *app.App) {})
		dep.ID = "d3"
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1", "d2"), nil, nil)
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d3", "db": "d1"})
		if g := findGroup(f.nomad.Job("whoami"), "worker"); g == nil || *g.Count != 1 {
			t.Errorf("worker added back = %+v, want one copy", g)
		}
	})

	t.Run("nothing changed", func(t *testing.T) {
		d, f := deployFirst(t)
		a, dep := second(f, func(a *app.App) {})
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		if !reg.Unchanged || reg.JobVersion == nil || *reg.JobVersion != 0 {
			t.Errorf("Unchanged = %v, JobVersion = %v; want unchanged at the live version 0", reg.Unchanged, reg.JobVersion)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d1"})
		if f.nomad.Versions("whoami") != 1 {
			t.Errorf("versions = %d, want 1: an identical deploy makes no version", f.nomad.Versions("whoami"))
		}
	})

	t.Run("secret values changed", func(t *testing.T) {
		d, f := deployFirst(t)
		a, dep := second(f, func(a *app.App) {})
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, map[string]bool{"web": true})
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		want := map[string]string{"web": "d2", "worker": "d1", "db": "d1"}
		wantMarkers(t, reg.Markers, want)
		wantMarkers(t, markersOf(f.nomad.Job("whoami")), want)
		if reg.Unchanged {
			t.Error("a changed secret is Unchanged")
		}
	})

	t.Run("a scale step keeps the marker", func(t *testing.T) {
		// An autoscale step changes only the count (a new job version). The
		// next deploy translates the count the group has now, so the spec is
		// the same and the marker stays.
		d, f := deployFirst(t, func(a *app.App) {
			a.Services[0].Scale = &app.Scale{Min: 1, Max: 3, Target: app.ScaleTarget{CPU: 70}}
		})
		if v, found, err := d.Scale(ctx, "whoami", "web", 2, "load"); err != nil || !found || v != 1 {
			t.Fatalf("Scale = %d, %v, %v; want version 1", v, found, err)
		}
		f.nomad.SetStable("whoami", 1)
		a, dep := second(f, func(a *app.App) {})
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatalf("Register() = %v", err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d1"})
		// A new version (the canary count follows the count, which a scale step
		// leaves alone), but the groups keep their markers, so no copy is replaced.
		if reg.Unchanged || reg.JobVersion == nil || *reg.JobVersion != 2 || reg.Counts["web"] != 2 {
			t.Errorf("Unchanged = %v, JobVersion = %v, counts %v; want version 2 with 2 copies",
				reg.Unchanged, reg.JobVersion, reg.Counts)
		}
	})

	t.Run("a failed live version rolls everything", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		a, dep := threeServices()
		if _, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil); err != nil {
			t.Fatal(err)
		}
		nomad.SetDeployment("whoami", 0, api.DeploymentStatusFailed)
		dep.ID = "d2"
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d2", "worker": "d2", "db": "d2"})
		if reg.Unchanged {
			t.Error("a forced deploy is Unchanged")
		}
	})

	t.Run("a running rollout doesn't force", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		a, dep := threeServices()
		if _, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil); err != nil {
			t.Fatal(err)
		}
		nomad.SetDeployment("whoami", 0, api.DeploymentStatusRunning)
		a.Services = append([]app.Service(nil), a.Services...)
		a.Services[2].Env = []app.EnvVar{{Name: "X", Value: "1"}}
		dep.ID = "d2"
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d2"})
	})

	t.Run("a stopped live job rolls everything", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		a, dep := threeServices()
		if _, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil); err != nil {
			t.Fatal(err)
		}
		nomad.SetStable("whoami", 0)
		if err := d.StopApp(ctx, a.ID, nil, nil); err != nil {
			t.Fatalf("StopApp: %v", err)
		}
		dep.ID = "d2"
		reg, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantMarkers(t, reg.Markers, map[string]string{"web": "d2", "worker": "d2", "db": "d2"})
	})
}

type threeFixture struct {
	app   app.App
	nomad *deploytest.Nomad
}

// A job registered before the markers moved to the groups has the marker on
// the job and no spec hash on its groups: it is ours, and every group changes.
func TestRegisterOverAJobFromBeforeGroupMarkers(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	a, dep := threeServices()

	old := &api.Job{
		ID: new("whoami"), Name: new("whoami"),
		Meta: map[string]string{"caravana.app": "whoami", nomadjob.MetaDeployment: "d0"},
		TaskGroups: []*api.TaskGroup{
			{Name: new("web")}, {Name: new("worker")}, {Name: new("db")},
		},
	}
	nomad.AddForeignJob(old)
	nomad.SetStable("whoami", 0)

	reg, err := d.Register(ctx, a, dep, ownsIDs("d0"), nil, nil)
	if err != nil {
		t.Fatalf("Register() = %v, want the job owned through its job-level marker", err)
	}
	wantMarkers(t, reg.Markers, map[string]string{"web": "d1", "worker": "d1", "db": "d1"})
	if reg.Unchanged {
		t.Error("a first change over an old job is Unchanged")
	}
}

func TestOwnershipThroughAGroupMarker(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	a, dep := threeServices()
	if _, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil); err != nil {
		t.Fatal(err)
	}

	// Only the web group's marker is known: that is enough.
	job := nomad.Job("whoami")
	job.TaskGroups[1].Meta[nomadjob.MetaDeployment] = "someone-else"
	job.TaskGroups[2].Meta[nomadjob.MetaDeployment] = "someone-else"
	dep.ID = "d2"
	if _, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil); err != nil {
		t.Errorf("Register() = %v, want the job ours through the web group's marker", err)
	}

	// A job none of whose markers we own is refused, and Purge leaves it.
	nomad.AddForeignJob(labJobWithGroups())
	if _, err := d.Register(ctx, a, dep, ownsIDs("d1"), nil, nil); !errors.Is(err, ErrJobConflict) {
		t.Errorf("Register over a foreign job = %v, want ErrJobConflict", err)
	}
	if err := d.Purge(ctx, "whoami", ownsIDs("d1")); err != nil || nomad.Purged("whoami") {
		t.Errorf("Purge of a foreign job = %v, purged = %v; want it left alone", err, nomad.Purged("whoami"))
	}
}

func labJobWithGroups() *api.Job {
	return &api.Job{
		ID: new("whoami"), Name: new("whoami"),
		Meta:       map[string]string{"caravana.app": "whoami"},
		TaskGroups: []*api.TaskGroup{{Name: new("web"), Meta: map[string]string{nomadjob.MetaDeployment: "lab-manual"}}},
	}
}

func TestPurgeOwnedThroughAGroupMarker(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	a, dep := threeServices()
	if _, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := d.Purge(ctx, "whoami", ownsIDs("d1")); err != nil || !nomad.Purged("whoami") {
		t.Errorf("Purge = %v, purged = %v; want the job purged through a group marker", err, nomad.Purged("whoami"))
	}
}

func TestFindVersionByGroupAndJobMarker(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)

	// Version 0: an old job with the marker on the job. Version 1 and 2: group markers.
	nomad.AddForeignJob(&api.Job{ID: new("whoami"), Name: new("whoami"),
		Meta:       map[string]string{nomadjob.MetaDeployment: "old"},
		TaskGroups: []*api.TaskGroup{{Name: new("web")}}})
	a, dep := threeServices()
	nomad.SetStable("whoami", 0)
	if _, err := d.Register(ctx, a, dep, ownsIDs("old"), nil, nil); err != nil {
		t.Fatal(err)
	}
	nomad.SetStable("whoami", 1)
	a.Services = append([]app.Service(nil), a.Services...)
	a.Services[1].Env = []app.EnvVar{{Name: "A", Value: "1"}}
	dep.ID = "d2"
	if _, err := d.Register(ctx, a, dep, ownsIDs("old", "d1"), nil, nil); err != nil {
		t.Fatal(err)
	}

	for id, want := range map[string]uint64{"old": 0, "d1": 1, "d2": 2} {
		if v, found, err := d.FindVersion(ctx, "whoami", id); err != nil || !found || v != want {
			t.Errorf("FindVersion(%s) = %d, %v, %v; want %d", id, v, found, err, want)
		}
	}
	if _, found, _ := d.FindVersion(ctx, "whoami", "nobody"); found {
		t.Error("FindVersion found a deployment nobody carries")
	}
}

func TestRolloutOutcomeOfAStableVersionWithoutARollout(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	a, dep := threeServices()
	if _, err := d.Register(ctx, a, dep, ownsIDs(), nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, done, err := d.RolloutOutcome(ctx, "whoami", 0); err != nil || done {
		t.Fatalf("RolloutOutcome with no rollout and no stable version = done %v, %v; want not done", done, err)
	}
	nomad.SetStable("whoami", 0)
	out, done, err := d.RolloutOutcome(ctx, "whoami", 0)
	if err != nil || !done || out.Result != OutcomeHealthy {
		t.Errorf("RolloutOutcome of a stable version = %+v, done %v, %v; want healthy", out, done, err)
	}
}

func TestKeepRemovedGroups(t *testing.T) {
	group := func(name string, count int, canary int) *api.TaskGroup {
		return &api.TaskGroup{Name: new(name), Count: new(count),
			Update: &api.UpdateStrategy{Canary: new(canary), AutoPromote: new(true), AutoRevert: new(true)},
			Meta:   map[string]string{nomadjob.MetaDeployment: "d1"}}
	}
	live := &api.Job{ID: new("shop"), TaskGroups: []*api.TaskGroup{
		group("web", 2, 2), group("extra", 3, 3), group("gone", 0, 0),
	}}
	job := &api.Job{ID: new("shop"), TaskGroups: []*api.TaskGroup{group("web", 2, 2)}}

	kept := keepRemovedGroups(job, live)
	if len(kept) != 1 || kept[0] != "extra" {
		t.Fatalf("kept = %v, want [extra]: gone is at count 0 already", kept)
	}
	if len(job.TaskGroups) != 2 {
		t.Fatalf("job has %d groups, want web and extra", len(job.TaskGroups))
	}
	extra := job.TaskGroups[1]
	if *extra.Name != "extra" || *extra.Count != 0 || *extra.Update.Canary != 0 || *extra.Update.AutoPromote ||
		!*extra.Update.AutoRevert || extra.Meta[nomadjob.MetaDeployment] != "d1" {
		t.Errorf("extra = count %d, update %+v, meta %v; want count 0, no canary or auto-promote, its marker", *extra.Count, *extra.Update, extra.Meta)
	}
	if *live.TaskGroups[1].Count != 3 || *live.TaskGroups[1].Update.Canary != 3 {
		t.Error("keepRemovedGroups changed the live job")
	}

	stopped := &api.Job{ID: new("shop"), Stop: new(true), TaskGroups: live.TaskGroups}
	job = &api.Job{ID: new("shop"), TaskGroups: []*api.TaskGroup{group("web", 2, 2)}}
	if kept := keepRemovedGroups(job, stopped); kept != nil || len(job.TaskGroups) != 1 {
		t.Errorf("over a stopped job kept %v, want nothing: it has no copies", kept)
	}
	if kept := keepRemovedGroups(job, nil); kept != nil {
		t.Errorf("with no live job kept %v", kept)
	}
}
