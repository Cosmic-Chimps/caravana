package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/app/apptest"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/registry/registrytest"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/secrets/secretstest"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/store/storetest"
	"golang.org/x/crypto/bcrypt"
)

const (
	whoamiDigest = "sha256:c4717a8d1f0134a7444e24f881160e033991f23027c6c5a9a3f8fd22e70d1d44"
	movedDigest  = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// env is a service wired to a real store, a fake registry, a fake Nomad and
// an in-memory secret store.
type env struct {
	svc      *Service
	store    *store.Store
	registry *registrytest.Server
	nomad    *deploytest.Nomad
	secrets  *secretstest.Store
	sources  *fakeSources
	dir      string     // the store's folder
	window   *fakeClock // the clock the store and the service share once a test calls windowClock
}

// newEnv opens a store in a temp dir and starts a service on it. The fake
// registry knows traefik/whoami:latest; the fake Nomad's rollouts succeed.
func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvPrepared(t, nil)
}

// newEnvPrepared is newEnv with a step that sets the fake Nomad up before the
// service starts: a stream it refuses, say, which the service finds at its start.
func newEnvPrepared(t *testing.T, prepare func(*deploytest.Nomad)) *env {
	t.Helper()
	dir := storetest.Dir(t)
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{store: st, dir: dir, registry: registrytest.New(t), nomad: deploytest.New(t), secrets: secretstest.New()}
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	if prepare != nil {
		prepare(e.nomad)
	}
	e.svc = startService(t, st, e.registry, e.nomad, e.secrets)
	e.sources = newFakeSources()
	e.svc.SetSecretSources(e.sources.factory)
	return e
}

// newDeployer returns a deployer wired to the fakes, with every wait short.
func newDeployer(t *testing.T, reg *registrytest.Server, nomad *deploytest.Nomad) *deploy.Deployer {
	t.Helper()
	return newDeployerAt(t, reg.Endpoints(), nomad)
}

// newDeployerAt is newDeployer with the registry client's endpoints given: a
// registry host (as an image writes it) → the URL of the fake that stands for it.
func newDeployerAt(t *testing.T, endpoints map[string]string, nomad *deploytest.Nomad) *deploy.Deployer {
	t.Helper()
	client, err := deploy.NewNomadClient(nomad.Addr(), "")
	if err != nil {
		t.Fatalf("nomad client: %v", err)
	}
	d := deploy.New(client, &registry.Client{Endpoints: endpoints},
		nomadjob.Settings{Entrypoint: "websecure", DefaultCPUMHz: 100, DefaultMemoryMB: 64, DefaultMemoryMaxMB: 256})
	d.Timing = deploy.Timing{
		ImageTimeout:   5 * time.Second,
		PollGap:        time.Millisecond,
		BackoffStart:   time.Millisecond,
		BackoffMax:     5 * time.Millisecond,
		VersionRetries: []time.Duration{time.Millisecond, time.Millisecond},
		RenderGap:      time.Millisecond,
		RenderWait:     120 * time.Millisecond,
		// Five tries of a command Nomad answered early, with short waits between them.
		UnansweredWaits: []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond},
	}
	return d
}

// Set moves the fake clock (defined in auth_test.go) to t. The service gets one
// in startService, for its scheduler and run IDs.
func (c *fakeClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// startService builds and starts a service; the test's cleanup stops it and
// waits for its watchers.
func startService(t *testing.T, st *store.Store, reg *registrytest.Server, nomad *deploytest.Nomad, sec secrets.Provider) *Service {
	t.Helper()
	return startServiceWith(t, st, newDeployer(t, reg, nomad), sec)
}

// startServiceWith is startService for a deployer the test built itself.
func startServiceWith(t *testing.T, st *store.Store, d *deploy.Deployer, sec secrets.Provider) *Service {
	t.Helper()
	return startServiceLogging(t, st, d, sec, discardLogger())
}

// startServiceLogging is startServiceWith with the logger the test chose, for
// tests that read what the service logs.
func startServiceLogging(t *testing.T, st *store.Store, d *deploy.Deployer, sec secrets.Provider, log *slog.Logger) *Service {
	t.Helper()
	svc := New(st, d, sec, log)
	svc.teamHash = cheapTeamHash
	svc.retryGap = 5 * time.Millisecond
	svc.backupPoll = 10 * time.Millisecond
	// Rollouts: read again at least every 20 ms and no more often than every
	// millisecond, so a test doesn't depend on Nomad's events to see one end.
	// Tests of the events set rolloutResync to an hour.
	svc.rolloutResync = 20 * time.Millisecond
	svc.rolloutMinGap = time.Millisecond
	// Volume runs: short waits, and no scheduler pass after the first, which
	// finds nothing yet. Tests of the scheduler call runDueVolumeBackups.
	svc.clock = &fakeClock{t: time.Date(2026, 10, 15, 3, 0, 0, 0, time.UTC)}
	svc.scheduleGap = time.Hour
	svc.volume = volumeTiming{limit: time.Minute, grace: 150 * time.Millisecond, poll: 2 * time.Millisecond, comeBack: 150 * time.Millisecond}
	// Schedules: one pass each at Start, which finds nothing; tests of the
	// clock and the watcher call runDueSchedules and followScheduleRuns.
	svc.scheduleScanGap = time.Hour
	svc.scheduleWatchGap = time.Hour
	// Domains: no watcher pass, and checks that never leave the process (a
	// resolver that finds nothing, a dialer that is refused). Tests of the
	// checks give their own fakes with SetEdge.
	svc.domainIdleGap, svc.domainWatchGap = time.Hour, time.Hour
	svc.SetEdge(edgetest.FakeResolver{}, &edgetest.FakeDialer{})
	// Monitoring: no tick after Start. Tests of the sampler call sampleTick.
	svc.metricsGap = time.Hour
	// DNS: no pass after the first, which finds nothing. Tests of the pass call dnsPass.
	svc.dnsGap = time.Hour
	// The host's OS files: none, so a test never reads the machine it runs on.
	svc.SetHostRoot(fstest.MapFS{})
	// The updater: no pass after Start's first, which finds nothing. Tests of the watcher call
	// updatePass or followUpdateRun.
	svc.updater.gap = time.Hour
	// Server labels: the reconcile at Start finds nothing yet; tests of it call reconcileNodeLabels.
	svc.labelGap = time.Hour
	// A restore's goroutines look at what they wait for every few milliseconds.
	svc.selfRestore.poll = 5 * time.Millisecond
	// Clean-ups: the pass at Start finds nothing; tests of it call cleanupPass.
	svc.cleanupGap = time.Hour
	// Previews: the reaper's pass is one gap after Start; tests of it call reapPreviews.
	svc.previewGap = time.Hour
	// Sites that follow Caravana's image: no pass after Start; tests call followSiteImages.
	svc.siteFollowDelay, svc.siteFollowPoll = time.Hour, 5*time.Millisecond
	// Console address: the pass at Start finds nothing yet; tests of it call consoleAddressPass.
	svc.consoleAddr.passGap = time.Hour
	// Caravana's own backup: the daily pass is an hour after Start; tests call selfBackupTick.
	svc.selfBackup.gap = time.Hour
	// Audit log: the prune pass is an hour after Start; tests of it call pruneAudit or runAuditPrune.
	svc.auditFirstGap = time.Hour

	ctx, cancel := context.WithCancel(context.Background())
	if err := svc.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	processEnds.Store(svc, cancel)
	t.Cleanup(func() {
		cancel()
		svc.Wait()
	})
	// Nomad's event stream announces itself with a Resync, which publishes a
	// notice of every kind to each open page. Wait for it, so that no test's own
	// subscription hears it. A Nomad that is down or refuses the stream fails to
	// connect, which ends the wait too.
	deadline := time.Now().Add(2 * time.Second)
	for svc.resyncs.Load() == 0 && !svc.eventsLost.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	return svc
}

// processEnds holds, for each service a test started, the cancel of the context it was started with:
// endProcess is the process ending (SIGTERM), after which a test calls Wait.
var processEnds sync.Map // *Service -> context.CancelFunc

// endProcess cancels the context svc was started with, as Caravana does when it is told to stop.
func endProcess(svc *Service) {
	if cancel, ok := processEnds.Load(svc); ok {
		cancel.(context.CancelFunc)()
	}
}

func whoami() app.App { return apptest.Whoami().App }

// changedWhoami is whoami with one env variable more: a deploy of it changes
// the service, so Nomad makes a new job version (an identical deploy makes
// none once the live version is Stable).
func changedWhoami() app.App {
	a := whoami()
	a.Services[0].Env = []app.EnvVar{{Name: "CHANGED", Value: "1"}}
	return a
}

// waitFinal polls the store until the deployment has a final status.
func waitFinal(t *testing.T, st *store.Store, id string) store.DeploymentRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rec, err := st.GetDeployment(context.Background(), id)
		if err != nil {
			t.Fatalf("GetDeployment(%s): %v", id, err)
		}
		switch rec.Status {
		case store.StatusHealthy, store.StatusFailed, store.StatusReverted, store.StatusSuperseded:
			return rec
		}
		if time.Now().After(deadline) {
			t.Fatalf("deployment %s still %s after 5s", id, rec.Status)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// waitIdle waits until the app's rollout watchers have ended and its lock is
// free (WaitAppIdleForTests). A deploy's helper calls it once the deployment is
// final, so the test's next stop, start, restart, pin or unpin, which take the
// lock with TryLock, isn't told the app is busy.
func waitIdle(t *testing.T, s *Service, appID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.WaitAppIdleForTests(ctx, appID); err != nil {
		t.Fatal(err)
	}
}

// waitFor polls cond until it's true, for up to 5 seconds.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

// cheapTeamHash is deploy.TeamPasswordHash at bcrypt's lowest cost, for the service the tests start: a
// Team-only password's hash at cost 10 takes seconds under -race on a loaded machine, inside a deploy's
// one-second test budget (task cqfb). CheckTeamPassword reads any cost.
func cheapTeamHash(password string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		return "", fmt.Errorf("hash the team password: %w", err)
	}
	return string(h), nil
}
