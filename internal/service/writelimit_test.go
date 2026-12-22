package service

import (
	"context"
	"errors"
	"maps"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/dns"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The actions that write Nomad Variables, against a Nomad that stalls (7vjm).

// stallLimit is the Nomad time a test's request has. Only the call the test stalls is meant to use it up.
const stallLimit = time.Second

// limited is the context of a request: one clock of Nomad time over all its calls, as a handler sets it.
func limited() context.Context { return deploy.WithReadLimit(context.Background(), stallLimit) }

// wantTimedOut fails unless err is Nomad not answering in time.
func wantTimedOut(t *testing.T, err error) {
	t.Helper()
	if err == nil || !NomadTimedOut(err.Error()) {
		t.Fatalf("error = %v, want Nomad not answering in time", err)
	}
}

// wantWithin fails when what began at start took as long as a call nothing cut.
func wantWithin(t *testing.T, start time.Time, most time.Duration) {
	t.Helper()
	if took := time.Since(start); took > most {
		t.Errorf("took %s, want at most %s", took, most)
	}
}

// cancelledAfter runs write with a request that is cancelled once Nomad has taken its write and not answered
// (writes is StallAppliedWrites' channel), as when the owner closes the page. landed says the write is there.
func cancelledAfter(t *testing.T, writes <-chan string, landed func() bool, write func(context.Context) error) {
	t.Helper()
	// A limit no test reaches, so that only the cancel ends the write.
	req, cancel := context.WithCancel(deploy.WithReadLimit(context.Background(), time.Minute))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- write(req) }()
	select {
	case <-writes:
	case err := <-done:
		t.Fatalf("ended before its write: %v", err)
	}
	if !landed() {
		t.Fatal("the write didn't land, so this isn't the case under test")
	}
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want the request's cancel", err)
	}
	if msg := err.Error(); strings.Contains(msg, "s3cret-sentinel") || strings.Contains(msg, "PRIVATE KEY") {
		t.Errorf("the error holds a secret: %v", err)
	}
}

// teamPasswordCase is one way of giving a Team-only domain a new password.
type teamPasswordCase struct {
	name string
	// setup returns a service with one Team-only domain that has a password, its host and router, and the
	// action that gives it a new one and returns it.
	setup func(t *testing.T) (e *teamEnv, host, router string, change func(context.Context) (string, error))
}

var teamPasswordCases = []teamPasswordCase{
	{"rotate", func(t *testing.T) (*teamEnv, string, string, func(context.Context) (string, error)) {
		const host = "admin.example.com"
		e := newTeamEnv(t)
		e.deployResult(t, teamApp("shop", app.Domain{Host: host, TeamOnly: true}))
		return e, host, nomadjob.DomainRouterName("shop", "web", host), func(ctx context.Context) (string, error) {
			return e.svc.RotateTeamPassword(ctx, "shop", host)
		}
	}},
	{"preview settings", func(t *testing.T) (*teamEnv, string, string, func(context.Context) (string, error)) {
		const host = "pr-7-blog.example.test"
		e := newPreviewEnv(t)
		ctx := context.Background()
		if _, err := e.svc.SetPreviewSettings(ctx, "blog", PreviewSettingsInput{Password: ptr(previewPassword)}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.CreateEnvironment(ctx, "blog", "pr-7"); err != nil {
			t.Fatal(err)
		}
		e.deployResult(t, previewWeb("pr-7", host))
		return e, host, nomadjob.DomainRouterName("blog--pr-7--web", "web", host), func(ctx context.Context) (string, error) {
			const next = "s3cret-sentinel-next-preview"
			_, err := e.svc.SetPreviewSettings(ctx, "blog", PreviewSettingsInput{Password: ptr(next)})
			if err != nil {
				return "", err
			}
			return next, nil
		}
	}},
}

// D5: a new password whose write Nomad didn't answer is looked at. Landed, it is shown. Not landed or not
// told, the old row comes back and the background writes the table's hash into the variable, as it does for a
// request that is cancelled while it waits.
func TestNewTeamPasswordWhenNomadStalls(t *testing.T) {
	ctx := context.Background()
	for _, tc := range teamPasswordCases {
		t.Run(tc.name, func(t *testing.T) {
			setup := func(t *testing.T) (*teamEnv, string, func() string, store.TeamPasswordRecord, func(context.Context) (string, error)) {
				e, host, router, change := tc.setup(t)
				e.svc.SetKeepTryingForTests(time.Second, 10*time.Millisecond, 30*time.Second)
				middleware := nomadjob.TeamAuthMiddleware(router)
				old, err := e.store.TeamPassword(ctx, host)
				if err != nil {
					t.Fatal(err)
				}
				return e, host, func() string { return e.teamVariable()[middleware] }, old, change
			}
			oldRowBack := func(t *testing.T, e *teamEnv, host string, old store.TeamPasswordRecord) {
				t.Helper()
				if row, err := e.store.TeamPassword(ctx, host); err != nil || row.Hash != old.Hash {
					t.Errorf("the row didn't come back (%v)", err)
				}
			}

			t.Run("landed", func(t *testing.T) {
				e, host, line, old, change := setup(t)
				e.nomad.StallAppliedWrites("/v1/var/")
				defer e.nomad.ReleaseWrites()
				password, err := change(limited())
				if err != nil {
					t.Fatalf("change = %v, want the password: the variable took it", err)
				}
				row, err := e.store.TeamPassword(ctx, host)
				if err != nil || row.Hash == old.Hash || !deploy.CheckTeamPassword(row.Hash, password) {
					t.Errorf("the table doesn't verify the password shown (%v)", err)
				}
				if line() != deploy.TeamLine(row.Hash) {
					t.Error("the variable doesn't hold the table's hash")
				}
			})

			t.Run("not landed", func(t *testing.T) {
				e, host, line, old, change := setup(t)
				writes := e.nomad.StallWrites("/v1/var/")
				password, err := change(limited())
				wantTimedOut(t, err)
				if password != "" {
					t.Error("a password came with the error")
				}
				oldRowBack(t, e, host, old)
				<-writes // the change's own write
				<-writes // the background's, held too
				// Something no table says, so that only a write of the background puts it right.
				items := maps.Clone(e.teamVariable())
				for k := range items {
					items[k] = "team:not-this"
				}
				e.nomad.SetVariable(deploy.TraefikVariablePath, items)
				e.nomad.ReleaseWrites()
				waitFor(t, "the background to write the table's hash", func() bool { return line() == deploy.TeamLine(old.Hash) })
			})

			t.Run("can't tell", func(t *testing.T) {
				e, host, line, old, change := setup(t)
				writes := e.nomad.StallAppliedWrites("/v1/var/")
				var password string
				done := make(chan error, 1) // a goroutine reports through a channel, which the test waits on
				go func() {
					var err error
					password, err = change(limited())
					done <- err
				}()
				<-writes
				e.nomad.StallReads("/v1/var/") // the look gets no answer either
				err := <-done
				wantTimedOut(t, err)
				if password != "" {
					t.Error("a password came with the error")
				}
				oldRowBack(t, e, host, old)
				if line() == deploy.TeamLine(old.Hash) {
					t.Fatal("the write didn't land, so this isn't the case under test")
				}
				e.nomad.ReleaseReads()
				e.nomad.ReleaseWrites()
				waitFor(t, "the old hash to be back in the variable", func() bool { return line() == deploy.TeamLine(old.Hash) })
			})

			t.Run("cancelled", func(t *testing.T) {
				e, host, line, old, change := setup(t)
				writes := e.nomad.StallAppliedWrites("/v1/var/")
				defer e.nomad.ReleaseWrites()
				cancelledAfter(t, writes, func() bool { return line() != deploy.TeamLine(old.Hash) }, func(req context.Context) error {
					password, err := change(req)
					if password != "" {
						t.Error("a password came with the error")
					}
					return err
				})
				oldRowBack(t, e, host, old)
				e.nomad.ReleaseWrites()
				waitFor(t, "the old hash to be back in the variable", func() bool { return line() == deploy.TeamLine(old.Hash) })
			})

			t.Run("a newer password wins", func(t *testing.T) {
				e, host, line, old, change := setup(t)
				writes := e.nomad.StallWrites("/v1/var/")
				_, err := change(limited())
				wantTimedOut(t, err)
				<-writes
				<-writes
				e.nomad.FailVariables(500) // the background's tries fail while the table changes
				e.nomad.ReleaseWrites()
				newer, err := e.svc.teamHash("s3cret-sentinel-newer")
				if err != nil {
					t.Fatal(err)
				}
				// Under the lock, as RotateTeamPassword writes the row: a try reads the table before or after, never
				// before and writes after.
				e.svc.teamMu.Lock()
				err = e.store.SetTeamPassword(ctx, host, old.AppID, newer, time.Now().UTC())
				e.svc.teamMu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				e.nomad.FailVariables(0)
				waitFor(t, "the newer hash in the variable", func() bool { return line() == deploy.TeamLine(newer) })
			})
		})
	}
}

// The background gives up once, with one warning.
func TestKeepTryingGivesUpWithOneWarning(t *testing.T) {
	e := newTeamEnv(t)
	e.svc.SetKeepTryingForTests(time.Second, time.Millisecond, 50*time.Millisecond)
	var mu sync.Mutex
	tries := 0
	e.svc.keepTrying("put the thing back", func(context.Context) error {
		mu.Lock()
		defer mu.Unlock()
		tries++
		return errors.New("still no")
	}, "thing", "t1")
	waitFor(t, "the warning", func() bool { return strings.Contains(e.logs.String(), "put the thing back") })
	if n := strings.Count(e.logs.String(), "put the thing back"); n != 1 {
		t.Errorf("warnings = %d, want 1", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if tries < 2 {
		t.Errorf("tries = %d, want more than one", tries)
	}
}

// The background pass orders with no request clock: the write is still cut.
func TestCertificateOrderWithoutAClockIsCut(t *testing.T) {
	e := newEnv(t)
	e.svc.SetNomadReadLimitForTests(200 * time.Millisecond)
	e.nomad.StallWrites("/v1/var/")
	defer e.nomad.ReleaseWrites()
	start := time.Now()
	_, err := e.svc.orderNow(context.Background(), []string{"a.example.com"}, store.OrderedByCaravana)
	wantTimedOut(t, err)
	wantWithin(t, start, 5*time.Second)
}

// An uploaded certificate whose variable Nomad didn't answer, in time or before the request was cancelled, is
// taken back: no row, and no key in Nomad.
func TestUploadCertificateWhenNomadStalls(t *testing.T) {
	setup := func(t *testing.T) (*teamEnv, byoCert, <-chan string) {
		e := certEnv(t)
		e.svc.SetKeepTryingForTests(time.Second, 10*time.Millisecond, 30*time.Second)
		c := newBYOCert(t, []string{"a.example.com"}, 30*24*time.Hour)
		return e, c, e.nomad.StallAppliedWrites("/v1/var/" + deploy.CertificatesVariablePrefix)
	}
	takenBack := func(t *testing.T, e *teamEnv) {
		t.Helper()
		e.nomad.ReleaseWrites()
		waitFor(t, "the variable to be taken back", func() bool { return len(certVariablePaths(e)) == 0 })
		if list, err := e.svc.UploadedCertificates(context.Background()); err != nil || len(list) != 0 {
			t.Errorf("certificates = %d, %v; want none", len(list), err)
		}
	}

	t.Run("no answer", func(t *testing.T) {
		e, c, writes := setup(t)
		_, err := e.svc.UploadCertificate(limited(), c.chainPEM, c.keyPEM)
		wantTimedOut(t, err)
		if strings.Contains(err.Error(), "PRIVATE KEY") {
			t.Error("the error holds the key")
		}
		<-writes
		if len(certVariablePaths(e)) == 0 {
			t.Fatal("the write didn't land, so this isn't the case under test")
		}
		takenBack(t, e)
	})

	t.Run("cancelled", func(t *testing.T) {
		e, c, writes := setup(t)
		defer e.nomad.ReleaseWrites()
		cancelledAfter(t, writes, func() bool { return len(certVariablePaths(e)) != 0 }, func(req context.Context) error {
			_, err := e.svc.UploadCertificate(req, c.chainPEM, c.keyPEM)
			return err
		})
		takenBack(t, e)
	})
}

// A new channel whose secret Nomad didn't answer, in time or before the request was cancelled, isn't saved,
// and its secret is taken back.
func TestCreateNotificationChannelWhenNomadStalls(t *testing.T) {
	const prefix = "caravana/notifications/"
	held := func(e *teamEnv) int {
		n := 0
		for _, p := range e.nomad.VariablePaths() {
			if strings.HasPrefix(p, prefix) {
				n++
			}
		}
		return n
	}
	in := channelInput(notify.KindWebhook, "https://hooks.example.test/s3cret-sentinel-hook")
	setup := func(t *testing.T) (*teamEnv, <-chan string) {
		e := newTeamEnv(t)
		e.svc.SetKeepTryingForTests(time.Second, 10*time.Millisecond, 30*time.Second)
		return e, e.nomad.StallAppliedWrites("/v1/var/" + prefix)
	}
	takenBack := func(t *testing.T, e *teamEnv) {
		t.Helper()
		e.nomad.ReleaseWrites()
		waitFor(t, "the secret to be removed", func() bool { return held(e) == 0 })
		if list, err := e.svc.NotificationChannels(context.Background()); err != nil || len(list) != 0 {
			t.Errorf("channels = %d, %v; want none", len(list), err)
		}
	}

	t.Run("no answer", func(t *testing.T) {
		e, writes := setup(t)
		_, err := e.svc.CreateNotificationChannel(limited(), in)
		wantTimedOut(t, err)
		if strings.Contains(err.Error(), "s3cret-sentinel") {
			t.Errorf("the error holds the address: %v", err)
		}
		<-writes
		if held(e) != 1 {
			t.Fatalf("secrets = %d, want the one the write left", held(e))
		}
		takenBack(t, e)
	})

	t.Run("cancelled", func(t *testing.T) {
		e, writes := setup(t)
		defer e.nomad.ReleaseWrites()
		cancelledAfter(t, writes, func() bool { return held(e) == 1 }, func(req context.Context) error {
			_, err := e.svc.CreateNotificationChannel(req, in)
			return err
		})
		takenBack(t, e)
	})
}

// A Pin or Unpin whose request is cancelled while Nomad stalls leaves the store's pins as they were.
func TestPinsWhenTheRequestIsCancelled(t *testing.T) {
	type pins map[string]string // backup ID to label
	for _, tc := range []struct {
		name   string
		before func(first, second string) pins
		change func(ctx context.Context, e *env, first, second string) error
	}{
		{"pin", func(_, _ string) pins { return pins{} }, func(ctx context.Context, e *env, first, _ string) error {
			_, err := e.svc.PinBackup(ctx, "whoami", first, "golden")
			return err
		}},
		{"a label that moves", func(first, _ string) pins { return pins{first: "golden"} }, func(ctx context.Context, e *env, _, second string) error {
			_, err := e.svc.PinBackup(ctx, "whoami", second, "golden")
			return err
		}},
		{"unpin", func(first, _ string) pins { return pins{first: "golden"} }, func(ctx context.Context, e *env, first, _ string) error {
			_, err := e.svc.UnpinBackup(ctx, "whoami", first)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			e := newEnv(t)
			saveDestination(t, e, "main", "s3cret-sentinel-main")
			deployHealthy(t, e, db())
			first, second := seedBackup(t, e, 1, false).ID, seedBackup(t, e, 2, false).ID
			want := tc.before(first, second)
			for id, label := range want {
				if _, err := e.svc.PinBackup(ctx, "whoami", id, label); err != nil {
					t.Fatal(err)
				}
			}
			published := func() string { return e.nomad.Variable("nomad/jobs/whoami_web_backup")["BACKUP_PINNED"] }
			was := published()
			writes := e.nomad.StallAppliedWrites("/v1/var/")
			defer e.nomad.ReleaseWrites()
			cancelledAfter(t, writes, func() bool { return published() != was }, func(req context.Context) error {
				return tc.change(req, e, first, second)
			})
			for _, id := range []string{first, second} {
				if b, err := e.store.GetBackup(ctx, "whoami", id); err != nil || b.Pin != want[id] {
					t.Errorf("backup %s has the label %q (%v), want %q as before", id, b.Pin, err, want[id])
				}
			}
		})
	}
}

// Saving a destination that several services use is cut within the request's limit, and saving again
// finishes what the first one didn't reach.
func TestRepointWithASlowNomad(t *testing.T) {
	e := newEnv(t)
	saveDestination(t, e, "main", "s3cret-sentinel-main")
	a := db()
	for _, name := range []string{"web2", "web3"} {
		other := a.Services[0]
		other.Name, other.Domains = name, nil
		a.Services = append(a.Services, other)
	}
	deployHealthy(t, e, a)
	in := DestinationInput{Endpoint: "http://10.0.0.9:9000", Region: "r", Bucket: "moved", AccessKeyID: "AK9"}
	moved := func() int {
		n := 0
		for _, name := range []string{"web", "web2", "web3"} {
			if v := e.nomad.Variable("nomad/jobs/whoami_" + name + "_backup"); strings.HasPrefix(v["BACKUP_PATH"], "moved/") {
				n++
			}
		}
		return n
	}

	e.nomad.DelayReads(350*time.Millisecond, "/v1/var/")
	start := time.Now()
	_, err := e.svc.SaveBackupDestination(limited(), "main", in)
	wantTimedOut(t, err)
	wantWithin(t, start, 5*time.Second)
	if want := "saved, but some backup jobs may still use the old destination: "; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error = %q, want it to begin %q", err, want)
	}
	if strings.Contains(err.Error(), "s3cret-sentinel") {
		t.Error("the error holds the secret key")
	}
	if n := moved(); n == 3 {
		t.Fatalf("all %d services moved, so nothing was cut", n)
	}

	e.nomad.DelayReads(0)
	if _, err := e.svc.SaveBackupDestination(limited(), "main", in); err != nil {
		t.Fatalf("saving again = %v", err)
	}
	if n := moved(); n != 3 {
		t.Errorf("services moved = %d, want 3", n)
	}
}

// Saving a registry whose copies Nomad didn't answer says they may be old, and saving again writes them.
func TestSaveRegistryWhenNomadStalls(t *testing.T) {
	e, a := privateEnv(t)
	host := e.registry.Host()
	saveRegistry(t, e, registryPassword)
	deployHealthy(t, e, a)
	old := pullItems(host, "deploy", registryPassword)
	next := "next-" + registryPassword

	e.nomad.StallWrites("/v1/var/nomad/jobs/")
	_, err := e.svc.SaveRegistry(limited(), host, "deploy", &next)
	wantTimedOut(t, err)
	if want := "saved, but apps already deployed may still have the old credentials: "; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error = %q, want it to begin %q", err, want)
	}
	if strings.Contains(err.Error(), registryPassword) {
		t.Error("the error holds the password")
	}
	if got := e.nomad.Variable(copyPath); !maps.Equal(got, old) {
		t.Error("the copy changed although its write was held")
	}

	e.nomad.ReleaseWrites()
	if _, err := e.svc.SaveRegistry(limited(), host, "deploy", &next); err != nil {
		t.Fatalf("saving again = %v", err)
	}
	if got := e.nomad.Variable(copyPath); !maps.Equal(got, pullItems(host, "deploy", next)) {
		t.Error("the copy doesn't hold the new password")
	}
}

// deadlineProvider notes the deadline of each Update.
type deadlineProvider struct {
	dns.Provider // embedded: its other methods are this one's too

	mu        *sync.Mutex
	deadlines *[]time.Time
}

func (p deadlineProvider) Update(ctx context.Context, zoneID string, r dns.Record) error {
	at, _ := ctx.Deadline()
	p.mu.Lock()
	*p.deadlines = append(*p.deadlines, at)
	p.mu.Unlock()
	return p.Provider.Update(ctx, zoneID, r)
}

// A zone's save gives all its calls to the provider one deadline.
func TestProxySettingUpdatesShareADeadline(t *testing.T) {
	e := newDNSEnv(t, false)
	e.deploy(t, "web", "a.example.com", "b.example.com")
	var mu sync.Mutex
	var deadlines []time.Time
	factory := e.p.Factory()
	e.svc.SetDNSProviders(func(kind, token string) (dns.Provider, error) {
		p, err := factory(kind, token)
		return deadlineProvider{p, &mu, &deadlines}, err
	})
	start := time.Now()
	if _, _, err := e.svc.SaveDNSZone(limited(), DNSZoneInput{Zone: "example.com", Provider: "cloudflare", Proxied: true}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(deadlines) != 2 || deadlines[0] != deadlines[1] {
		t.Fatalf("deadlines = %v, want the same one twice", deadlines)
	}
	if d := deadlines[0].Sub(start); d <= 0 || d > dnsCallsTimeout+time.Second {
		t.Errorf("deadline %s after the start, want at most %s", d, dnsCallsTimeout)
	}
}

// A zone's save that finds Nomad slow when it reads the token for the records says it saved, with Nomad's
// error and not the provider's.
func TestProxySettingWhenNomadIsSlow(t *testing.T) {
	e := newDNSEnv(t, false)
	e.deploy(t, "web", "web.example.com")
	e.nomad.DelayReads(600*time.Millisecond, "/v1/var/")
	_, _, err := e.svc.SaveDNSZone(limited(), DNSZoneInput{Zone: "example.com", Provider: "cloudflare", Proxied: true})
	var pe *DNSProviderError
	if !errors.As(err, &pe) || !errors.Is(err, deploy.ErrNomadUnavailable) {
		t.Fatalf("SaveDNSZone() = %v, want a zone's error that carries Nomad's", err)
	}
	if want := "saved, but the old setting stays on 1 record; the next save tries again"; pe.Words != want {
		t.Errorf("words = %q, want %q", pe.Words, want)
	}
	if strings.Contains(err.Error(), dnsSentinel) {
		t.Error("the error holds the token")
	}
}
