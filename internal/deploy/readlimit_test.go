package deploy

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/secrets"
)

// fakeClock is a clock a test moves by hand.
type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time          { return f.t }
func (f *fakeClock) advance(d time.Duration) { f.t = f.t.Add(d) }

func newTestReadClock(limit time.Duration) (*readClock, *fakeClock) {
	f := &fakeClock{t: time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)}
	return &readClock{limit: limit, now: f.now}, f
}

// The clock counts the time Nomad is being asked and no other: reads at once share one deadline, time
// between reads is free, and a request that has used its whole allowance has none left.
func TestReadClockCountsOnlyNomadTime(t *testing.T) {
	const limit = 10 * time.Second
	t.Run("a first read has the whole limit", func(t *testing.T) {
		c, _ := newTestReadClock(limit)
		if left := c.start(); left != limit {
			t.Errorf("left = %v, want %v", left, limit)
		}
	})
	t.Run("reads at once share one deadline", func(t *testing.T) {
		c, f := newTestReadClock(limit)
		c.start() // read A at 0 s
		f.advance(3 * time.Second)
		if left := c.start(); left != 7*time.Second { // read B at 3 s, while A still goes
			t.Errorf("left for a second read while one goes = %v, want 7s: a page waits one limit, not one per read", left)
		}
		f.advance(time.Second)
		c.end() // A ends at 4 s: B still goes, so the spell goes on
		f.advance(time.Second)
		c.end() // B ends at 5 s: the spell was 5 s long
		if c.used != 5*time.Second || c.busy != 0 {
			t.Errorf("used = %v, busy = %d, want 5s and 0", c.used, c.busy)
		}
	})
	t.Run("time between reads is not counted", func(t *testing.T) {
		c, f := newTestReadClock(limit)
		c.start()
		f.advance(2 * time.Second)
		c.end()
		f.advance(time.Hour) // the store, a wait for a Logs turn, rendering
		if left := c.start(); left != 8*time.Second {
			t.Errorf("left after 2 s of Nomad time and an hour elsewhere = %v, want 8s", left)
		}
	})
	t.Run("a spent clock has nothing left", func(t *testing.T) {
		c, f := newTestReadClock(limit)
		c.start()
		f.advance(limit)
		c.end()
		if left := c.start(); left > 0 {
			t.Errorf("left after the whole limit = %v, want none", left)
		}
	})
}

// With no clock in the context, limitRead leaves it alone; WithoutReadLimit hides one; a limit of
// nothing sets none.
func TestLimitReadWithoutAClock(t *testing.T) {
	base := context.Background()
	for _, tc := range []struct {
		name string
		ctx  context.Context
	}{
		{"no clock", base},
		{"a clock hidden", WithoutReadLimit(WithReadLimit(base, time.Second))},
		{"a limit of nothing", WithReadLimit(base, 0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, done := limitRead(tc.ctx)
			defer done()
			if ctx != tc.ctx {
				t.Error("limitRead changed a context with no clock")
			}
			if _, has := ctx.Deadline(); has {
				t.Error("the context has a deadline")
			}
		})
	}
	// A clock set again after one was hidden counts.
	ctx, done := limitRead(WithReadLimit(WithoutReadLimit(WithReadLimit(base, time.Hour)), time.Minute))
	defer done()
	if _, has := ctx.Deadline(); !has {
		t.Error("a clock set after a hidden one has no deadline")
	}
}

// stalledReads makes every GET of a fake Nomad wait and returns a deployer for it.
func stalledReads(t *testing.T) (*Deployer, <-chan string) {
	t.Helper()
	d, _, nomad := newTestDeployer(t)
	return d, nomad.StallReads()
}

// A read that Nomad doesn't answer ends at the limit with the words of "didn't answer in time", that the
// service's NomadTimedOut tests for, and still wraps ErrNomadUnavailable. A request that is cancelled says
// so, and a limit that isn't set waits for the caller.
func TestReadLimitCutsAStalledRead(t *testing.T) {
	d, arrived := stalledReads(t)
	ctx := WithReadLimit(context.Background(), 100*time.Millisecond)
	start := time.Now()
	_, err := d.Copies(ctx, "blog")
	if !errors.Is(err, ErrNomadUnavailable) || !timedOutWords(err) {
		t.Fatalf("Copies against a stalled Nomad = %v, want ErrNomadUnavailable with \"didn't answer in time\"", err)
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %v: the read ignored the limit", took)
	}
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Error("the fake Nomad never saw the request")
	}

	// A caller that goes away is not a stall.
	cctx, cancel := context.WithCancel(WithReadLimit(context.Background(), time.Hour))
	go func() { <-arrived; cancel() }()
	_, err = d.Copies(cctx, "blog")
	if err == nil || timedOutWords(err) || !strings.Contains(err.Error(), "cancelled before") {
		t.Errorf("Copies of a cancelled request = %v, want \"cancelled before Nomad answered\"", err)
	}
}

// timedOutWords is service.NomadTimedOut's test, without the import cycle: the text of a stall.
func timedOutWords(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "nomad unavailable") && strings.Contains(msg, "didn't answer in time")
}

// A request that has used its whole Nomad time fails its next read at once, without asking Nomad: the
// time is the request's, not each read's.
func TestReadLimitSpentFailsTheNextReadAtOnce(t *testing.T) {
	d, arrived := stalledReads(t)
	ctx := WithReadLimit(context.Background(), 100*time.Millisecond)
	if _, err := d.Copies(ctx, "blog"); err == nil {
		t.Fatal("the first read of a stalled Nomad succeeded")
	}
	select {
	case <-arrived:
	case <-time.After(10 * time.Second):
		t.Fatal("the fake Nomad never saw the first request")
	}
	_, err := d.AllCopies(ctx)
	if !timedOutWords(err) {
		t.Errorf("the second read of a spent request = %v, want \"didn't answer in time\"", err)
	}
	select {
	case p := <-arrived:
		t.Errorf("a spent request still asked Nomad (%s)", p)
	default:
	}
}

// Reads started at once share one deadline: two stalled reads under a 200 ms limit both end near 200 ms,
// not one after the other.
func TestReadLimitIsSharedByReadsAtOnce(t *testing.T) {
	d, _ := stalledReads(t)
	ctx := WithReadLimit(context.Background(), 200*time.Millisecond)
	errs := make(chan error, 2)
	start := time.Now()
	for range 2 {
		go func() { _, err := d.Copies(ctx, "blog"); errs <- err }()
	}
	for range 2 {
		if err := <-errs; !timedOutWords(err) {
			t.Errorf("a read at once = %v, want \"didn't answer in time\"", err)
		}
	}
	// Sequential reads would take 400 ms; the bound is generous so a loaded machine doesn't fail it.
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
}

// A read that WithoutReadLimit hides is not cut: it waits for its caller, here a context that ends later.
func TestWithoutReadLimitIsNotCut(t *testing.T) {
	d, arrived := stalledReads(t)
	ctx := WithoutReadLimit(WithReadLimit(context.Background(), 50*time.Millisecond))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errc := make(chan error, 1)
	go func() { _, err := d.Copies(ctx, "blog"); errc <- err }()
	<-arrived
	select {
	case err := <-errc:
		t.Fatalf("a read with the clock hidden ended on its own: %v", err)
	case <-time.After(300 * time.Millisecond): // six limits: it would have ended
	}
	cancel()
	if err := <-errc; err == nil || timedOutWords(err) {
		t.Errorf("after the caller cancelled: %v, want a cancellation", err)
	}
}

// Every Deployer method that only reads Nomad ends at the limit against a Nomad that stalls, with the words
// service.NomadTimedOut tests for: one table over the methods that take the clock (internal/service tests
// the words themselves).
func TestEveryLimitedReadSaysItDidNotAnswerInTime(t *testing.T) {
	calls := []struct {
		name string
		call func(context.Context, *Deployer) error
	}{
		{"Copies", func(ctx context.Context, d *Deployer) error { _, err := d.Copies(ctx, "blog"); return err }},
		{"AllCopies", func(ctx context.Context, d *Deployer) error { _, err := d.AllCopies(ctx); return err }},
		{"LogCopies", func(ctx context.Context, d *Deployer) error { _, err := d.LogCopies(ctx, []string{"blog"}); return err }},
		{"LogFiles", func(ctx context.Context, d *Deployer) error { _, err := d.LogFiles(ctx, "c1", "web"); return err }},
		{"ReadLogAt", func(ctx context.Context, d *Deployer) error {
			_, err := d.ReadLogAt(ctx, "c1", "alloc/logs/web.stdout.0", 0, 10)
			return err
		}},
		{"ProxyCopies", func(ctx context.Context, d *Deployer) error { _, err := d.ProxyCopies(ctx); return err }},
		{"ProxyCopy", func(ctx context.Context, d *Deployer) error { _, err := d.ProxyCopy(ctx); return err }},
		{"ProxyAccessLog", func(ctx context.Context, d *Deployer) error { _, err := d.ProxyAccessLog(ctx); return err }},
		{"IngressFeatures", func(ctx context.Context, d *Deployer) error { _, err := d.IngressFeatures(ctx); return err }},
		{"ConsoleRouteSupported", func(ctx context.Context, d *Deployer) error { _, err := d.ConsoleRouteSupported(ctx); return err }},
		{"Nodes", func(ctx context.Context, d *Deployer) error { _, err := d.Nodes(ctx); return err }},
		{"NodeFacts", func(ctx context.Context, d *Deployer) error { _, err := d.NodeFacts(ctx); return err }},
		{"NodeFactsOf", func(ctx context.Context, d *Deployer) error { _, err := d.NodeFactsOf(ctx, "n1"); return err }},
		{"TraefikImage", func(ctx context.Context, d *Deployer) error { _, err := d.TraefikImage(ctx); return err }},
		{"NodeLabels", func(ctx context.Context, d *Deployer) error { _, _, err := d.NodeLabels(ctx, "n1"); return err }},
		{"QueuedCopies", func(ctx context.Context, d *Deployer) error { _, err := d.QueuedCopies(ctx); return err }},
		{"Progress", func(ctx context.Context, d *Deployer) error { _, _, err := d.Progress(ctx, "blog", 1); return err }},
		{"RefusedChecks", func(ctx context.Context, d *Deployer) error { _, _, err := d.RefusedChecks(ctx, "blog", 1); return err }},
		{"ListFiles", func(ctx context.Context, d *Deployer) error { _, err := d.ListFiles(ctx, "c1", ""); return err }},
		{"StatFile", func(ctx context.Context, d *Deployer) error {
			_, err := d.StatFile(ctx, "c1", "web/local/x")
			return err
		}},
		{"ReadFile", func(ctx context.Context, d *Deployer) error {
			return d.ReadFile(ctx, "c1", "web/local/x", 3, io.Discard)
		}},
		{"HostStats", func(ctx context.Context, d *Deployer) error { _, err := d.HostStats(ctx, "", ""); return err }},
		{"Reservations", func(ctx context.Context, d *Deployer) error { _, err := d.Reservations(ctx); return err }},
		{"ScaleState", func(ctx context.Context, d *Deployer) error { _, err := d.ScaleState(ctx, "blog"); return err }},
		{"HostVolumes", func(ctx context.Context, d *Deployer) error { _, err := d.HostVolumes(ctx, "blog"); return err }},
		{"AllHostVolumes", func(ctx context.Context, d *Deployer) error { _, err := d.AllHostVolumes(ctx); return err }},
		{"HostVolumeDetail", func(ctx context.Context, d *Deployer) error { _, err := d.HostVolumeDetail(ctx, "v1"); return err }},
		{"BackupRuns", func(ctx context.Context, d *Deployer) error { _, err := d.BackupRuns(ctx, "blog", "db"); return err }},
		{"BuildJobs", func(ctx context.Context, d *Deployer) error { _, err := d.BuildJobs(ctx, "blog"); return err }},
		{"BuildState", func(ctx context.Context, d *Deployer) error {
			_, err := d.BuildState(ctx, "blog_build-0123456789ab")
			return err
		}},
		{"Live", func(ctx context.Context, d *Deployer) error { _, _, err := d.Live(ctx, "blog"); return err }},
		{"RunningCopy", func(ctx context.Context, d *Deployer) error {
			_, _, err := d.RunningCopy(ctx, "blog", "web")
			return err
		}},
		{"VolumeSizes", func(ctx context.Context, d *Deployer) error { _, err := d.VolumeSizes(ctx, "c1"); return err }},
		// The helpers that read a variable or list volumes for a Settings, Schedules or Security page.
		{"NotificationSecret", func(ctx context.Context, d *Deployer) error { _, err := d.NotificationSecret(ctx, "ntfy1"); return err }},
		{"ReadGitAccess", func(ctx context.Context, d *Deployer) error {
			_, _, err := d.ReadGitAccess(ctx, "blog", "web")
			return err
		}},
		{"RegistryCredentials", func(ctx context.Context, d *Deployer) error {
			_, _, _, err := d.RegistryCredentials(ctx, "ghcr.io")
			return err
		}},
		{"BackupSecret", func(ctx context.Context, d *Deployer) error {
			_, err := d.BackupSecret(ctx, DestinationSecretPath("main"))
			return err
		}},
		{"DNSZoneTokenFor", func(ctx context.Context, d *Deployer) error {
			_, _, err := d.DNSZoneTokenFor(ctx, "example.com")
			return err
		}},
		{"SecretProviderCredentials", func(ctx context.Context, d *Deployer) error {
			_, _, err := d.SecretProviderCredentials(ctx, "vault")
			return err
		}},
		{"ScanVolumeNode", func(ctx context.Context, d *Deployer) error { _, _, err := d.ScanVolumeNode(ctx); return err }},
		{"RestoreStatus", func(ctx context.Context, d *Deployer) error {
			_, _, err := d.RestoreStatus(ctx, "blog", "db")
			return err
		}},
		{"BuildLog", func(ctx context.Context, d *Deployer) error { _, _, err := d.BuildLog(ctx, "a1"); return err }},
		{"ReadLogTail", func(ctx context.Context, d *Deployer) error {
			// A tail read without files (the frame stream) ends at the limit with the same words, not as an empty output.
			return d.Logs(ctx, "c1", "web", LogStdout, 1<<10, false, make(chan LogLine, 8))
		}},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, _ := stalledReads(t)
			ctx := WithReadLimit(context.Background(), 100*time.Millisecond)
			err := tc.call(ctx, d)
			if err == nil {
				t.Fatalf("%s against a stalled Nomad succeeded", tc.name)
			}
			if !errors.Is(err, ErrNomadUnavailable) || !timedOutWords(err) {
				t.Errorf("%s = %v, want ErrNomadUnavailable with \"didn't answer in time\"", tc.name, err)
			}
		})
	}
}

// A tail whose caller's own deadline ran out, with no read clock (a background pass), is still an empty
// output and no error, as before 75bk: only the request's read limit makes a stalled tail a failure.
func TestTailOnTheCallersOwnDeadlineIsNoFailure(t *testing.T) {
	d, arrived := stalledReads(t)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	errc := make(chan error, 1)
	go func() { errc <- d.Logs(ctx, "c1", "web", LogStdout, 1<<10, false, make(chan LogLine, 8)) }()
	<-arrived
	if err := <-errc; err != nil {
		t.Errorf("a tail cut by its caller's own deadline = %v, want nil (no output)", err)
	}
}

// Usage returns no error of its own: a copy it couldn't read in time carries one, with the same words.
func TestUsageSaysItDidNotAnswerInTime(t *testing.T) {
	d, _ := stalledReads(t)
	ctx := WithReadLimit(context.Background(), 100*time.Millisecond)
	started := time.Now()
	got := d.Usage(ctx, []Copy{{ID: "c1", Status: CopyHealthy, StartedAt: &started}})
	u, ok := got["c1"]
	if !ok || u.Err == nil || !timedOutWords(u.Err) {
		t.Errorf("Usage of a stalled Nomad = %+v, want an Err that says \"didn't answer in time\"", got)
	}
}

// Every short write ends at the limit against a Nomad that stalls it, with the same words as a read: a
// variable, a purge, a stop, and the secret store's writes.
func TestEveryLimitedWriteSaysItDidNotAnswerInTime(t *testing.T) {
	sets := func(value string) secrets.Sets { return secrets.Sets{"web": {"KEY": value}} }
	for _, tc := range []struct {
		name string
		call func(context.Context, *Deployer, *Variables) error
	}{
		{"writeVariable", func(ctx context.Context, d *Deployer, _ *Variables) error {
			return d.writeVariable(ctx, "caravana/test", map[string]string{"a": "b"})
		}},
		{"deleteVariable", func(ctx context.Context, d *Deployer, _ *Variables) error {
			return d.deleteVariable(ctx, "caravana/test")
		}},
		{"purgeJob", func(ctx context.Context, d *Deployer, _ *Variables) error { return d.purgeJob(ctx, "blog") }},
		{"OrderCertificates", func(ctx context.Context, d *Deployer, _ *Variables) error { return d.OrderCertificates(ctx) }},
		{"StopScheduleRun", func(ctx context.Context, d *Deployer, _ *Variables) error {
			return d.StopScheduleRun(ctx, "blog_run-1")
		}},
		{"Variables.Replace", func(ctx context.Context, _ *Deployer, v *Variables) error {
			return v.Replace(ctx, "blog", "d3", sets("three"))
		}},
		{"Variables.Commit", func(ctx context.Context, _ *Deployer, v *Variables) error {
			return v.Commit(ctx, "blog", "d2")
		}},
		{"Variables.Restore", func(ctx context.Context, _ *Deployer, v *Variables) error {
			return v.Restore(ctx, "blog", "d2")
		}},
		{"Variables.Delete", func(ctx context.Context, _ *Deployer, v *Variables) error { return v.Delete(ctx, "blog") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, _, nomad := newTestDeployer(t)
			v := NewVariables(d.nomad)
			// Two deploys of the app's secrets, so there are sets and a kept copy that d2 owns.
			for _, dep := range []struct{ id, value string }{{"d1", "one"}, {"d2", "two"}} {
				if err := v.Replace(context.Background(), "blog", dep.id, sets(dep.value)); err != nil {
					t.Fatalf("Replace %s: %v", dep.id, err)
				}
			}
			nomad.StallWrites()
			t.Cleanup(nomad.ReleaseWrites)
			err := tc.call(WithReadLimit(context.Background(), 200*time.Millisecond), d, v)
			if err == nil {
				t.Fatalf("%s against a stalled Nomad succeeded", tc.name)
			}
			if !timedOutWords(err) {
				t.Errorf("%s = %v, want \"didn't answer in time\"", tc.name, err)
			}
		})
	}
}

// NomadTimeUsed is what a request has spent of its clock, the call going included; SpendReadLimit leaves it none.
func TestNomadTimeUsedAndSpendReadLimit(t *testing.T) {
	base := context.Background()
	if got := NomadTimeUsed(base); got != 0 {
		t.Errorf("without a clock = %v, want 0", got)
	}
	SpendReadLimit(base) // nothing to spend

	const limit = 10 * time.Second
	c, f := newTestReadClock(limit)
	ctx := context.WithValue(base, readClockKey{}, c)
	c.start()
	f.advance(3 * time.Second)
	if got := NomadTimeUsed(ctx); got != 3*time.Second {
		t.Errorf("while a call goes = %v, want 3s", got)
	}
	c.end()
	f.advance(5 * time.Second)
	if got := NomadTimeUsed(ctx); got != 3*time.Second {
		t.Errorf("after it = %v, want 3s", got)
	}
	if got := NomadTimeUsed(WithoutReadLimit(ctx)); got != 0 {
		t.Errorf("with the clock hidden = %v, want 0", got)
	}

	SpendReadLimit(context.WithoutCancel(ctx))
	if got := NomadTimeUsed(ctx); got != limit {
		t.Errorf("spent = %v, want %v", got, limit)
	}
	if left := c.start(); left > 0 {
		t.Errorf("a spent clock has %v left", left)
	}
	f.advance(time.Second)
	c.end()
	SpendReadLimit(ctx) // never gives time back
	if got := NomadTimeUsed(ctx); got != limit+time.Second {
		t.Errorf("after an overrun = %v, want %v", got, limit+time.Second)
	}
}

// Try again's write and the rewrite of the registry copies end at the limit whichever of their calls stalls,
// the ones that go straight to the client too.
func TestCertificateOrderAndRegistryCopiesAreCutAtTheLimit(t *testing.T) {
	stalledAt := func(t *testing.T, prefix string, call func(context.Context, *Deployer) error) {
		t.Helper()
		ctx := context.Background()
		d, _, nomad := newTestDeployer(t)
		a, dep := privApp()
		if err := d.SaveRegistrySecret(ctx, privHost, "deploy", registrySecret); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Register(ctx, a, dep, ownsIDs(), privHosts, nil); err != nil {
			t.Fatal(err)
		}
		nomad.StallReads(prefix)
		t.Cleanup(nomad.ReleaseReads)
		if err := call(WithReadLimit(ctx, 200*time.Millisecond), d); err == nil || !timedOutWords(err) {
			t.Errorf("= %v, want \"didn't answer in time\"", err)
		}
	}
	order := func(ctx context.Context, d *Deployer) error { return d.OrderCertificates(ctx) }
	sync := func(ctx context.Context, d *Deployer) error { return d.SyncRegistryCopies(ctx, privHost, privHosts) }
	t.Run("OrderCertificates, the read", func(t *testing.T) { stalledAt(t, "/v1/var/", order) })
	t.Run("SyncRegistryCopies, the list", func(t *testing.T) { stalledAt(t, "/v1/vars", sync) })
	t.Run("SyncRegistryCopies, a job", func(t *testing.T) { stalledAt(t, "/v1/job/", sync) })
}

// The look at Team-only's variable ignores what is no entry: Try again's item and the marker.
func TestTeamPasswordsHeld(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	entries := map[string]string{"r-auth": TeamLine("hash")}
	for _, tc := range []struct {
		name  string
		items map[string]string
		want  map[string]string
		held  bool
	}{
		{"no variable and no entry", nil, map[string]string{}, true},
		{"no variable", nil, entries, false},
		{"the entries", map[string]string{"r-auth": TeamLine("hash"), OrderItem: "order:x"}, entries, true},
		{"the marker alone", map[string]string{teamMarkerItem: "none"}, map[string]string{}, true},
		{"the old hash", map[string]string{"r-auth": TeamLine("old")}, entries, false},
		{"an entry more", map[string]string{"r-auth": TeamLine("hash"), "s-auth": TeamLine("other")}, entries, false},
	} {
		if tc.items != nil {
			nomad.SetVariable(TraefikVariablePath, tc.items)
		}
		held, err := d.TeamPasswordsHeld(ctx, tc.want)
		if err != nil || held != tc.held {
			t.Errorf("%s: held = %v, %v, want %v", tc.name, held, err, tc.held)
		}
	}
}
