package service

import (
	"context"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Work that goes on by itself once a request has started it has a time limit of its own, not the request's:
// against a Nomad that answers each read a little later than the whole of the request's limit, it still works.
func TestWorkAPostStartsIsNotCutByTheRequestsLimit(t *testing.T) {
	const limit, late = 200 * time.Millisecond, 300 * time.Millisecond
	// slow makes every read late and gives back a request's context, with its clock.
	slow := func(e *env) context.Context {
		e.svc.SetNomadReadLimitForTests(limit)
		e.nomad.DelayReads(late)
		return e.svc.LimitNomadReads(context.Background())
	}

	t.Run("a deploy", func(t *testing.T) {
		e := newEnv(t)
		deployHealthy(t, e, whoami())
		rec, err := e.svc.Deploy(slow(e), changedWhoami(), app.TriggerManual)
		if err != nil {
			t.Fatalf("Deploy: %v", err)
		}
		e.nomad.DelayReads(0)
		if final := waitFinal(t, e.store, rec.Deployment.ID); final.Error != "" {
			t.Errorf("deployment = %s (%s)", final.Status, final.Error)
		}
	})
	t.Run("Stop, then Start", func(t *testing.T) {
		e := newEnv(t)
		deployHealthy(t, e, whoami())
		if _, err := e.svc.StopApp(slow(e), "whoami", app.TriggerManual); err != nil {
			t.Fatalf("StopApp: %v", err)
		}
		if _, err := e.svc.StartApp(slow(e), "whoami", app.TriggerManual); err != nil {
			t.Fatalf("StartApp: %v", err)
		}
	})
	t.Run("Run now", func(t *testing.T) {
		l := newSchedLab(t)
		sc := l.create("report", "0 3 * * *")
		if _, err := l.svc.RunScheduleNow(slow(l.env), sc.ID); err != nil {
			t.Fatalf("RunScheduleNow: %v", err)
		}
	})
	t.Run("a volume backup", func(t *testing.T) {
		l := newVolumeLab(t)
		ctx := slow(l.env)
		l.nomad.DelayReads(late, "/v1/job/") // the copies, read by the run itself and not by the checks before it
		if _, err := l.svc.BackUpNow(ctx, "whoami", "web"); err != nil {
			t.Fatalf("BackUpNow: %v", err)
		}
	})
	t.Run("a delete", func(t *testing.T) {
		e := newEnv(t)
		deployHealthy(t, e, whoami())
		if err := e.svc.DeleteApp(slow(e), "whoami"); err != nil {
			t.Fatalf("DeleteApp: %v", err)
		}
	})
}

// A deploy's budget gives up what its request already spent waiting for Nomad, so both end before the write
// timeout.
func TestBudgetAfterTakesOffTheNomadTimeUsed(t *testing.T) {
	e := newEnv(t)
	e.svc.budget = 25 * time.Second
	if got := e.svc.budgetAfter(context.Background()); got != 25*time.Second {
		t.Errorf("without a clock = %v", got)
	}
	ctx := deploy.WithReadLimit(context.Background(), 10*time.Second)
	if got := e.svc.budgetAfter(ctx); got != 25*time.Second {
		t.Errorf("an unused clock = %v", got)
	}
	deploy.SpendReadLimit(ctx)
	if got := e.svc.budgetAfter(ownTime(ctx)); got != 25*time.Second {
		t.Errorf("a clock hidden = %v", got)
	}
	if got := e.svc.budgetAfter(ctx); got != 15*time.Second {
		t.Errorf("a spent clock = %v, want 15s", got)
	}
}

// A check before the deploy that waits out the request's limit and is let pass leaves the deploy that much less:
// a register that then stalls ends at the budget, not at the limit and the budget one after the other.
func TestACheckThatStalledShortensTheDeploysBudget(t *testing.T) {
	const limit, budget = 2 * time.Second, 4 * time.Second
	e := newVolumeLab(t)
	e.svc.SetDeployTimingForTests(budget, 100*time.Millisecond)
	e.svc.SetNomadReadLimitForTests(limit)
	next := kuma(false)
	next.Services[0].Volumes, next.Services[0].Backup = nil, nil // a dropped volume is looked up, to say where it stays
	e.nomad.StallReads("/v1/volumes")
	t.Cleanup(e.nomad.ReleaseReads)
	e.nomad.HoldJobRegisters(func() {})
	t.Cleanup(func() { e.nomad.HoldJobRegisters(nil) })

	start := time.Now()
	_, err := e.svc.Deploy(e.svc.LimitNomadReads(context.Background()), next, app.TriggerManual)
	if err != nil {
		t.Logf("Deploy: %v", err)
	}
	took := time.Since(start)
	if took < budget {
		t.Fatalf("took %v: the register didn't wait out what was left of the %v budget", took, budget)
	}
	// Without the time taken off it is limit+budget, 6 s.
	if took > budget+limit-500*time.Millisecond {
		t.Errorf("took %v, want about %v", took, budget)
	}
}

// A server's sync asks Nomad before it takes the servers' lock, so one that waits for a stalled Nomad holds up
// no one else: the owner still removes a join that is waiting.
func TestAStalledSyncHoldsNoServerLock(t *testing.T) {
	ctx := context.Background()
	l := newServersLab(t)
	join := l.newJoin(t, "three") // waiting: removing it asks Nomad nothing
	l.svc.watchers.Wait()         // the label passes a join started read the nodes too: the one that arrives must be the sync's
	arrived := l.nomad.StallReads("/v1/nodes")
	t.Cleanup(l.nomad.ReleaseReads)

	synced := make(chan error, 1)
	go func() {
		_, err := l.svc.NodeSync(ctx, l.twoToken, healthyReport(1))
		synced <- err
	}()
	<-arrived

	removed := make(chan error, 1)
	go func() { removed <- l.svc.RemoveServer(ctx, join.Server.ID) }()
	select {
	case err := <-removed:
		if err != nil {
			t.Errorf("RemoveServer: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("RemoveServer waits for a sync that waits for Nomad")
	}
	l.nomad.ReleaseReads()
	<-synced
}

// A sync of the server that runs the console doesn't wait for a console address change that holds its lock: it
// answers without the change, and a later sync hands it over.
func TestASyncDoesNotWaitForTheConsoleAddressLock(t *testing.T) {
	l := newServersLab(t)
	l.svc.consoleAddr.mu.Lock()
	defer l.svc.consoleAddr.mu.Unlock()
	report := healthyReport(2)
	report.RunsConsole = true

	synced := make(chan NodeAnswer, 1)
	go func() {
		ans, err := l.svc.NodeSync(context.Background(), l.twoToken, report)
		if err != nil {
			t.Error(err)
		}
		synced <- ans
	}()
	select {
	case ans := <-synced:
		if ans.ConsoleAddress != nil {
			t.Errorf("answer = %+v", ans.ConsoleAddress)
		}
	case <-time.After(consoleSyncWait + 20*time.Second):
		t.Fatal("the sync waits for the console address lock")
	}
}

// A route write that Nomad didn't answer may be applied later. When the change it was for has failed by then,
// the pass takes the domain out of the route again, though the route should say what it said before the write.
func TestAnUnansweredConsoleRouteWriteIsUndoneByThePass(t *testing.T) {
	ctx := context.Background()
	e := newConsoleEnv(t)
	e.svc.consoleAddressPass(ctx) // this process knows that the route says nothing
	e.svc.SetNomadReadLimitForTests(100 * time.Millisecond)
	e.routeOK.Store(false)
	e.nomad.StallWrites("/v1/var/")
	t.Cleanup(e.nomad.ReleaseWrites)
	c, err := e.svc.StartConsoleAddressChange(ctx, "new.example.com", 30, false)
	if err != nil {
		t.Fatalf("StartConsoleAddressChange: %v", err)
	}
	e.wait(t, c.ID, store.ConsoleCheckFailed)

	e.nomad.ReleaseWrites()
	e.nomad.SetVariable(deploy.ConsoleHostsPath, map[string]string{"hosts": "console.example.com new.example.com"})
	e.svc.consoleAddressPass(ctx)
	if got := e.hosts(); got != "" {
		t.Errorf("the route still says %q after the change failed", got)
	}
}

// A build that is still stopping makes Nomad refuse to delete the app's build cache. The wait for it leaves the
// deploy that follows most of the request's time.
func TestABuildCacheInUseTakesLittleOfTheDeploysTime(t *testing.T) {
	l := newBuildLab(t, nil)
	rec := l.deploy(t, builtApp())
	waitFinal(t, l.store, rec.Deployment.ID)
	l.nomad.ClaimHostVolume("shop_caravana-build", "alloc-build")
	ctx := l.svc.LimitNomadReads(context.Background())
	image := whoami()
	image.ID = "shop"
	if warnings := l.svc.dropBuildCache(ctx, builtApp(), image); len(warnings) != 1 {
		t.Errorf("warnings = %v, want the one about the cache that stays", warnings)
	}
	if used := deploy.NomadTimeUsed(ctx); used > buildCacheWait+2*time.Second {
		t.Errorf("the wait took %s of the request's Nomad time, want about %s", used, buildCacheWait)
	}
}
