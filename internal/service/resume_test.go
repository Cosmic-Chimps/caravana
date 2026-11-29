package service

import (
	"context"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/registry/registrytest"
	"github.com/cosmic-chimps/caravana/internal/secrets/secretstest"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/store/storetest"
)

// leftover sets up what a previous run left behind: the stored app and one
// deployment record in status, and (if inNomad) a Nomad job version that
// carries the deployment's ID.
func leftover(t *testing.T, status store.Status, version *uint64, inNomad bool) (*store.Store, *deploytest.Nomad, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, storetest.Dir(t))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.SaveApp(ctx, whoami(), nil); err != nil {
		t.Fatal(err)
	}
	id := "leftover"
	if _, err := st.CreateDeployment(ctx, "whoami", app.Deployment{ID: id, Trigger: app.TriggerManual, Digests: map[string]string{}}, nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	if status == store.StatusRunning {
		if _, err := st.UpdateDeployment(ctx, id, store.DeploymentUpdate{Status: store.StatusRunning, JobVersion: version}); err != nil {
			t.Fatal(err)
		}
	}

	nomad := deploytest.New(t)
	nomad.Succeed()
	if inNomad {
		nomad.AddForeignJob(&api.Job{ID: new("whoami"), Name: new("whoami"),
			Meta: map[string]string{"caravana.app": "whoami", "caravana.deployment": id}})
	}
	return st, nomad, id
}

func TestResume(t *testing.T) {
	reg := func(t *testing.T) *registrytest.Server { return registrytest.New(t) }

	t.Run("running is watched again", func(t *testing.T) {
		st, nomad, id := leftover(t, store.StatusRunning, new(uint64(0)), true)
		startService(t, st, reg(t), nomad, secretstest.New())
		if final := waitFinal(t, st, id); final.Status != store.StatusHealthy {
			t.Errorf("final = %s, want healthy", final.Status)
		}
	})

	t.Run("pending that reached Nomad", func(t *testing.T) {
		st, nomad, id := leftover(t, store.StatusPending, nil, true)
		startService(t, st, reg(t), nomad, secretstest.New())
		final := waitFinal(t, st, id)
		if final.Status != store.StatusHealthy || final.JobVersion == nil || *final.JobVersion != 0 {
			t.Errorf("final = %s v%v, want healthy at version 0", final.Status, final.JobVersion)
		}
	})

	t.Run("pending that never reached Nomad", func(t *testing.T) {
		st, nomad, id := leftover(t, store.StatusPending, nil, false)
		startService(t, st, reg(t), nomad, secretstest.New())
		final := waitFinal(t, st, id)
		if final.Status != store.StatusFailed || final.Error != "Caravana stopped before registering this deployment" {
			t.Errorf("final = %s %q, want failed: stopped before registering", final.Status, final.Error)
		}
	})

	t.Run("nomad down at start", func(t *testing.T) {
		st, nomad, id := leftover(t, store.StatusRunning, new(uint64(0)), true)
		nomad.Down()
		start := time.Now()
		startService(t, st, reg(t), nomad, secretstest.New())
		if time.Since(start) > time.Second {
			t.Errorf("Start took %v; it must not wait on Nomad", time.Since(start))
		}
		time.Sleep(20 * time.Millisecond)
		if rec, _ := st.GetDeployment(context.Background(), id); rec.Status != store.StatusRunning {
			t.Errorf("status while Nomad is down = %s, want running", rec.Status)
		}
		nomad.Up()
		if final := waitFinal(t, st, id); final.Status != store.StatusHealthy {
			t.Errorf("final = %s, want healthy", final.Status)
		}
	})

	t.Run("shutdown leaves it running", func(t *testing.T) {
		st, nomad, id := leftover(t, store.StatusRunning, new(uint64(0)), true)
		nomad.Default() // no rollout ever appears
		svc := New(st, newDeployer(t, reg(t), nomad), secretstest.New(), discardLogger())
		ctx, cancel := context.WithCancel(context.Background())
		if err := svc.Start(ctx); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
		cancel()
		done := make(chan struct{})
		go func() { svc.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Wait did not return after the context was cancelled")
		}
		if rec, _ := st.GetDeployment(context.Background(), id); rec.Status != store.StatusRunning {
			t.Errorf("status = %s, want running for the next start", rec.Status)
		}
	})
}

// A running deployment that no job version carries (task sg56): a deploy that
// changed no service made no version of its own, and Caravana stopped before it
// recorded the live one. It follows the live version when the live job is Stable
// and every marker names an earlier deployment of the app; else it fails, saying
// Caravana couldn't tell.
func TestResumeAnUnchangedDeploy(t *testing.T) {
	ctx := context.Background()
	reg := func(t *testing.T) *registrytest.Server { return registrytest.New(t) }
	// leftoverOn adds the earlier deployment the live job's group names, and the
	// live job, Stable or not.
	leftoverOn := func(t *testing.T, stable bool, marker string) (*store.Store, *deploytest.Nomad, string) {
		st, nomad, id := leftover(t, store.StatusRunning, nil, false)
		// "earlier" is made before the leftover by the store's clock, "later" after it.
		st.SetClock(func() time.Time { return time.Now().Add(-time.Hour) })
		if _, err := st.CreateDeployment(ctx, "whoami", app.Deployment{ID: "earlier", Trigger: app.TriggerManual, Digests: map[string]string{}}, nil, nil, ""); err != nil {
			t.Fatal(err)
		}
		st.SetClock(func() time.Time { return time.Now().Add(time.Hour) })
		if _, err := st.CreateDeployment(ctx, "whoami", app.Deployment{ID: "later", Trigger: app.TriggerManual, Digests: map[string]string{}}, nil, nil, ""); err != nil {
			t.Fatal(err)
		}
		st.SetClock(time.Now)
		nomad.AddForeignJob(&api.Job{ID: new("whoami"), Name: new("whoami"), Meta: map[string]string{"caravana.app": "whoami"},
			TaskGroups: []*api.TaskGroup{{Name: new("web"), Meta: map[string]string{"caravana.deployment": marker}}}})
		if stable {
			nomad.SetStable("whoami", 0)
		}
		return st, nomad, id
	}

	t.Run("the live job is Stable and names an earlier deployment", func(t *testing.T) {
		st, nomad, id := leftoverOn(t, true, "earlier")
		startService(t, st, reg(t), nomad, secretstest.New())
		final := waitFinal(t, st, id)
		if final.Status != store.StatusHealthy || final.JobVersion == nil || *final.JobVersion != 0 {
			t.Fatalf("final = %s v%v %q, want healthy at the live version 0", final.Status, final.JobVersion, final.Error)
		}
		if replaced, known := final.Replaced(); !known || len(replaced) != 0 {
			t.Errorf("replaced = %v (known %v), want known and none", replaced, known)
		}
	})

	t.Run("the live job isn't Stable", func(t *testing.T) {
		st, nomad, id := leftoverOn(t, false, "earlier")
		startService(t, st, reg(t), nomad, secretstest.New())
		if final := waitFinal(t, st, id); final.Status != store.StatusFailed || final.Error != noVersionMessage {
			t.Errorf("final = %s %q, want failed: %s", final.Status, final.Error, noVersionMessage)
		}
	})

	t.Run("a marker of a deployment made after this one", func(t *testing.T) {
		st, nomad, id := leftoverOn(t, true, "later")
		startService(t, st, reg(t), nomad, secretstest.New())
		if final := waitFinal(t, st, id); final.Status != store.StatusFailed {
			t.Errorf("final = %s, want failed: a newer deploy owns the live version", final.Status)
		}
	})

	t.Run("a marker no deployment of the app has", func(t *testing.T) {
		st, nomad, id := leftoverOn(t, true, "someone-else")
		startService(t, st, reg(t), nomad, secretstest.New())
		if final := waitFinal(t, st, id); final.Status != store.StatusFailed {
			t.Errorf("final = %s, want failed", final.Status)
		}
	})
}
