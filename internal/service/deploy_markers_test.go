package service

import (
	"context"
	"reflect"
	"testing"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// webAndWorker is whoami's web service and a worker with the same image and
// no port, each with a secret.
func webAndWorker(webKey, workerKey string) app.App {
	a := whoami()
	worker := a.Services[0]
	worker.Name = "worker"
	worker.Ports, worker.Domains, worker.Health = nil, nil, nil
	a.Services[0].Secrets = []app.Secret{set("API_KEY", webKey)}
	worker.Secrets = []app.Secret{set("API_KEY", workerKey)}
	a.Services = append(a.Services, worker)
	return a
}

func groupMarkers(job *api.Job) map[string]string {
	out := map[string]string{}
	for _, g := range job.TaskGroups {
		out[*g.Name] = g.Meta[nomadjob.MetaDeployment]
	}
	return out
}

// A deploy rolls the services whose secret values changed and no others: only
// their groups get the new marker, and the record says so.
func TestDeployRollsOnlyTheServiceWhoseSecretChanged(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	first := deployHealthy(t, e, webAndWorker("w1", "k1"))
	d1 := first.Deployment.ID
	if replaced, known := first.Replaced(); !known || !reflect.DeepEqual(replaced, []string{"web", "worker"}) {
		t.Errorf("the first deploy replaced %v (known %v), want both services", replaced, known)
	}
	e.nomad.SetStable("whoami", 0)

	// Only the worker's value changes.
	second, err := e.svc.Deploy(ctx, webAndWorker("w1", "k2"), app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	d2 := second.Deployment.ID
	want := map[string]string{"web": d1, "worker": d2}
	if got := groupMarkers(e.nomad.Job("whoami")); !reflect.DeepEqual(got, want) {
		t.Errorf("group markers in Nomad = %v, want %v", got, want)
	}
	final := waitFinal(t, e.store, d2)
	if final.Status != store.StatusHealthy {
		t.Fatalf("second deploy = %s (%s), want healthy", final.Status, final.Error)
	}
	if !reflect.DeepEqual(final.Markers, want) {
		t.Errorf("the record's markers = %v, want %v", final.Markers, want)
	}
	if replaced, known := final.Replaced(); !known || !reflect.DeepEqual(replaced, []string{"worker"}) {
		t.Errorf("the second deploy replaced %v (known %v), want only the worker", replaced, known)
	}
	if got := e.secrets.Live("whoami"); !got.Equal(secrets.Sets{"web": {"API_KEY": "w1"}, "worker": {"API_KEY": "k2"}}) {
		t.Errorf("live secrets = %v", got)
	}
}

// The same definition again, once its version is Stable, replaces nothing: the
// record follows the live version, ends healthy, and says so.
func TestDeployThatChangesNothing(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	first := deployHealthy(t, e, webAndWorker("w1", "k1"))
	e.nomad.SetStable("whoami", 0)

	second, err := e.svc.Deploy(ctx, webAndWorker("w1", "k1"), app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	final := waitFinal(t, e.store, second.Deployment.ID)
	if final.Status != store.StatusHealthy {
		t.Fatalf("second deploy = %s (%s), want healthy", final.Status, final.Error)
	}
	if final.JobVersion == nil || first.JobVersion == nil || *final.JobVersion != *first.JobVersion {
		t.Errorf("job version %v, want the live version %v", final.JobVersion, first.JobVersion)
	}
	if replaced, known := final.Replaced(); !known || len(replaced) != 0 {
		t.Errorf("replaced %v (known %v), want known and empty", replaced, known)
	}
	if e.nomad.Versions("whoami") != 1 {
		t.Errorf("job versions = %d, want 1", e.nomad.Versions("whoami"))
	}
}
