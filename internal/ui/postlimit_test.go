package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// An action that reads Nomad before it acts answers within the request's limit too. These tests stall a fake
// Nomad under a post and look at what the answer says: each is waited for with a generous bound, and the
// limit is what ends it.

var pathParam = regexp.MustCompile(`\{[^}]*\}`)

// Every route that isn't a stream has the request's Nomad clock, but the posts postlimit.go names, and every
// name there is a route.
func TestEveryRouteTakesTheNomadClockUnlessNamed(t *testing.T) {
	e := newConsoleEnv(t)
	var ran string
	var clocked bool
	var table []route
	keys := map[string]bool{}
	for _, rt := range e.Server.routeTable() {
		key := rt.method + " " + rt.path
		keys[key] = true
		rt.handler = func(_ http.ResponseWriter, r *http.Request) {
			deploy.SpendReadLimit(r.Context()) // only a clock can be spent
			ran, clocked = key, deploy.NomadTimeUsed(r.Context()) > 0
		}
		table = append(table, rt)
	}
	mux := e.Server.mux(table)
	for _, rt := range table {
		key := rt.method + " " + rt.path
		path := pathParam.ReplaceAllString(strings.ReplaceAll(rt.path, "{$}", ""), "x")
		ran = ""
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(rt.method, path, nil))
		if ran != key {
			t.Errorf("%s %s reached %q, want %q", rt.method, path, ran, key)
			continue
		}
		want := !streamRoutes[rt.path] && postsNotLimited[key] == ""
		if clocked != want {
			t.Errorf("%s: clock = %v, want %v", key, clocked, want)
		}
	}
	for key := range postsNotLimited {
		if !keys[key] {
			t.Errorf("postsNotLimited names %q, which is no route: remove the entry", key)
		}
	}
}

// postBounded is e.postForm with a bound on the wait, so a post that never answers fails the test.
func (e *consoleEnv) postBounded(t *testing.T, path string, form url.Values) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.URL+path, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(e.Cookie)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: noRedirects.CheckRedirect}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v (a post that waits for a stalled Nomad never answers)", path, err)
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("POST %s: read the answer: %v", path, err)
	}
	return resp, string(raw)
}

// wantRefusal fails unless the answer has the status and says want, and no part of a raw Nomad error.
func wantRefusal(t *testing.T, resp *http.Response, body string, status int, want string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Errorf("status = %d, want %d:\n%s", resp.StatusCode, status, text(body))
	}
	got := text(body)
	if !strings.Contains(got, want) {
		t.Errorf("the answer lacks %q:\n%s", want, got)
	}
	if strings.Contains(got, "nomad unavailable") {
		t.Errorf("the answer holds Nomad's raw error:\n%s", got)
	}
}

func TestStalledNomadServerActionsSayItDidNotAnswerInTime(t *testing.T) {
	t.Run("Remove server, Cancel join and a join command", func(t *testing.T) {
		e := serversEnv(t)
		e.readyServer(t, "fsn-1")
		j, _ := e.join(t, "fsn-2")
		waiting, err := e.Svc.CreateJoin(context.Background(), "fsn-4", "", "https://console.test")
		if err != nil {
			t.Fatal(err)
		}
		e.stallNomad(t)

		resp, body := e.postBounded(t, "/ops/servers/fsn-1/remove", url.Values{})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad didn't answer in time, so caravana can't tell whether fsn-1 is running. Try again in a moment.")

		resp, body = e.postBounded(t, "/ops/servers/joins/"+j.Server.ID+"/cancel", url.Values{})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad didn't answer in time, so caravana can't tell whether fsn-2 is running. Try again in a moment.")

		resp, body = e.postBounded(t, "/ops/servers", url.Values{"name": {"fsn-3"}, "pool": {"gpu"}})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad didn't answer in time, so the join command can't be made. Try again in a moment.")
		for _, typed := range []string{`value="fsn-3"`, `value="gpu"`} {
			if !strings.Contains(body, typed) {
				t.Errorf("the form lost %s:\n%s", typed, text(body))
			}
		}

		// A waiting join is cancelled without asking Nomad.
		resp, body = e.postBounded(t, "/ops/servers/joins/"+waiting.Server.ID+"/cancel", url.Values{})
		if resp.StatusCode != http.StatusSeeOther {
			t.Errorf("cancel a waiting join = %d, want 303:\n%s", resp.StatusCode, text(body))
		}
		for _, name := range []string{"fsn-1", "fsn-2"} {
			if _, err := e.Store.ServerByName(context.Background(), name); err != nil {
				t.Errorf("server %s: %v, want it kept", name, err)
			}
		}
	})

	t.Run("a Nomad that can't be reached keeps its words", func(t *testing.T) {
		e := serversEnv(t)
		e.readyServer(t, "fsn-1")
		e.Nomad.Down()
		resp, body := e.postBounded(t, "/ops/servers/fsn-1/remove", url.Values{})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad can't be reached right now, so caravana can't tell whether fsn-1 is running. Try again in a moment.")
		resp, body = e.postBounded(t, "/ops/servers", url.Values{"name": {"fsn-3"}})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad can't be reached right now, so the join command can't be made. Try again in a moment.")
		if !strings.Contains(text(body), "Make the command to start.") {
			t.Errorf("the Checks panel is empty:\n%s", text(body))
		}
	})
}

// A dial that timed out is Nomad unreachable, not a stall: it keeps the unreachable words.
func TestADialTimeoutKeepsTheUnreachableWords(t *testing.T) {
	err := &deployDialError{"nomad unavailable: Nomad is unreachable at http://10.0.0.1:4646 (list nodes): dial tcp 10.0.0.1:4646: i/o timeout"}
	got := removeRefusalWords(err, "fsn-1")
	if !strings.HasPrefix(got, "Nomad can't be reached right now,") {
		t.Errorf("removeRefusalWords(dial timeout) = %q", got)
	}
}

// deployDialError is the error of a dial that timed out, as deploy words it.
type deployDialError struct{ words string }

func (e *deployDialError) Error() string { return e.words }
func (e *deployDialError) Unwrap() []error {
	return []error{deploy.ErrNomadUnavailable, context.DeadlineExceeded}
}

func TestStalledNomadRestartSaysTheAppWasNotRestarted(t *testing.T) {
	e := actionsEnv(t)
	e.stallNomad(t)
	var resp *http.Response
	var body string
	for range 100 { // the deploy actionsEnv waits for holds the app's lock a moment longer than its record says
		resp, body = e.postBounded(t, "/apps/whoami/restart", url.Values{})
		if resp.StatusCode != http.StatusConflict {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The app page is drawn again after the clock is spent: it says what it can't read, and is no 500.
	wantRefusal(t, resp, body, http.StatusBadGateway,
		"Nomad didn't answer in time, so the app wasn't restarted. Try again in a moment.")
	acts, err := e.Svc.ListActions(context.Background(), "whoami", 20)
	if err != nil || len(acts) != 0 {
		t.Errorf("actions = %+v, %v, want none recorded", acts, err)
	}
}

// Run a command lists the app's copies before it sends anything, so a stall there ran nothing.
func TestStalledNomadRunACommandSaysNothingWasRun(t *testing.T) {
	e := actionsEnv(t)
	e.stallNomad(t)
	resp, body := e.postBounded(t, "/apps/whoami/copies/"+actCopy1+"/run", url.Values{"command": {"date -u"}})
	wantRefusal(t, resp, body, http.StatusBadGateway,
		"Nomad didn't answer in time, so date -u wasn't run. Try again in a moment.")
	acts, err := e.Svc.ListActions(context.Background(), "whoami", 20)
	if err != nil || len(acts) != 0 {
		t.Errorf("actions = %+v, %v, want none recorded", acts, err)
	}
}

func TestStalledNomadSettingsTestsSayNothingWasTested(t *testing.T) {
	t.Run("a secret provider", func(t *testing.T) {
		e := newSourcesEnv(t)
		e.addProvider(t, "bella-prod", bellaForm("bella-prod"))
		before, err := e.Svc.SecretProvider(context.Background(), "bella-prod")
		if err != nil {
			t.Fatal(err)
		}
		e.stallNomad(t)
		resp, body := e.postBounded(t, "/settings/secret-providers/test", url.Values{"name": {"bella-prod"}})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad didn't answer in time, so the provider wasn't tested. Test it again in a moment.")
		e.Nomad.ReleaseReads()
		after, err := e.Svc.SecretProvider(context.Background(), "bella-prod")
		if err != nil || (after.LastTest == nil) != (before.LastTest == nil) {
			t.Errorf("last test = %+v (%v), want it unchanged", after.LastTest, err)
		}
		e.Nomad.Down()
		resp, body = e.postBounded(t, "/settings/secret-providers/test", url.Values{"name": {"bella-prod"}})
		if got := text(body); resp.StatusCode != http.StatusBadGateway || !strings.Contains(got, "Nomad is unreachable at") {
			t.Errorf("unreachable = %d:\n%s", resp.StatusCode, got)
		}
	})

	t.Run("a notification channel", func(t *testing.T) {
		e := newConsoleEnv(t)
		rcv := newNotifyReceiver(t)
		in := serviceInput("ntfy", "phone", rcv.URL+"/topic")
		in.Token = "tk_sentinel"
		created, err := e.Svc.CreateNotificationChannel(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		e.stallNomad(t)
		resp, body := e.postBounded(t, "/settings/notifications/"+created.ID+"/test", url.Values{})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad didn't answer in time, so no message was sent. Send a test again in a moment.")
		if strings.Contains(body, "tk_sentinel") {
			t.Error("the page holds the token")
		}
		e.Nomad.ReleaseReads()
		e.Nomad.Down()
		resp, body = e.postBounded(t, "/settings/notifications/"+created.ID+"/test", url.Values{})
		if got := text(body); resp.StatusCode != http.StatusBadGateway ||
			!strings.Contains(got, "Nomad couldn't give the channel's secret, so no message was sent: ") {
			t.Errorf("unreachable = %d:\n%s", resp.StatusCode, got)
		}
	})

	// A zone's token Nomad couldn't give says nothing of Cloudflare, and stores no test.
	t.Run("a DNS zone", func(t *testing.T) {
		e := newDNSEnv(t)
		e.addZone(t, "example.com", false)
		e.stallNomad(t)
		form := url.Values{"zone": {"example.com"}}
		resp, body := e.postBounded(t, "/settings/dns/test", form)
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad didn't answer in time, so the zone's token couldn't be read. Test it again in a moment.")
		e.Nomad.ReleaseReads()
		e.Nomad.Down()
		resp, body = e.postBounded(t, "/settings/dns/test", form)
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad couldn't be reached, so the zone's token couldn't be read. Test it again in a moment.")
		if strings.Contains(text(body), "could not be reached for zone") {
			t.Errorf("the page blames Cloudflare:\n%s", text(body))
		}
		z, err := e.Svc.DNSZone(context.Background(), "example.com")
		if err != nil || z.LastTest != nil {
			t.Errorf("last test = %+v (%v), want none", z.LastTest, err)
		}
		for _, ev := range e.auditEntries(t) {
			if string(ev.Action) == "tested" {
				t.Errorf("the audit log has a test that didn't happen: %+v", ev)
			}
		}
	})
}

func TestStalledNomadConsoleAddressStartSaysItCannotTell(t *testing.T) {
	const want = "Nomad didn't answer in time, so Caravana can't tell whether the address can change. Try again in a moment."
	t.Run("Traefik's job", func(t *testing.T) {
		e := newAddressEnv(t)
		e.stallNomad(t)
		resp, body := e.postBounded(t, "/ops/console-address/changes", url.Values{"domain": {"new.example.com"}})
		wantRefusal(t, resp, body, http.StatusBadGateway, want)
	})

	t.Run("the DNS zone's token", func(t *testing.T) {
		e := newAddressEnv(t)
		token := "dns-token"
		if _, _, err := e.Svc.SaveDNSZone(context.Background(), service.DNSZoneInput{Zone: "example.com", Provider: "cloudflare", Token: &token}); err != nil {
			t.Fatal(err)
		}
		e.Svc.SetNomadReadLimitForTests(stallLimit)
		e.Nomad.StallReads("/v1/var/")
		t.Cleanup(e.Nomad.ReleaseReads)
		resp, body := e.postBounded(t, "/ops/console-address/changes",
			url.Values{"domain": {"fresh.example.com"}, "createDNSRecord": {"on"}})
		wantRefusal(t, resp, body, http.StatusBadGateway, want)
		if _, open, err := e.Store.OpenConsoleAddressChange(context.Background()); err != nil || open {
			t.Errorf("open change = %v, %v, want none", open, err)
		}
	})

	t.Run("a Nomad that can't be reached", func(t *testing.T) {
		e := newAddressEnv(t)
		e.Nomad.Down()
		resp, body := e.postBounded(t, "/ops/console-address/changes", url.Values{"domain": {"new.example.com"}})
		wantRefusal(t, resp, body, http.StatusBadGateway,
			"Nomad can't be reached right now, so Caravana can't tell whether the address can change. Try again in a moment.")
	})
}

// Every Nomad read made before a deploy is recorded (the stored secrets, a built service's Git access, a DNS
// zone's token) says the deploy didn't start, and no attempt is claimed.
func TestStalledNomadBeforeADeploySaysItDidNotStart(t *testing.T) {
	const want = "Nomad didn't answer in time, so the deploy didn't start."
	withSecret := func(t *testing.T) *consoleEnv {
		t.Helper()
		e := newConsoleEnv(t)
		a := whoamiApp()
		a.Services[0].Secrets = []app.Secret{{Name: "TOKEN", Value: new("s3cret-sentinel-preflight")}}
		rec, err := e.Svc.Deploy(context.Background(), a, app.TriggerManual)
		if err != nil {
			t.Fatalf("Deploy: %v", err)
		}
		e.waitDeploy(t, rec.Deployment.ID)
		return e
	}
	stall := func(t *testing.T, e *consoleEnv, prefix string) {
		t.Helper()
		e.Svc.SetNomadReadLimitForTests(stallLimit)
		e.Nomad.StallReads(prefix)
		t.Cleanup(e.Nomad.ReleaseReads)
	}
	// post waits out the lock a deploy that just ended may still hold, then posts.
	check := func(t *testing.T, e *consoleEnv, appID, path string, form url.Values) {
		t.Helper()
		before := len(e.deployments(t, appID))
		resp, body := e.postBounded(t, path, form)
		wantRefusal(t, resp, body, http.StatusBadGateway, want)
		if strings.Contains(text(body), "The attempt is in the history") {
			t.Errorf("the page claims an attempt:\n%s", text(body))
		}
		if strings.Contains(body, "s3cret-sentinel-preflight") {
			t.Error("the page holds the secret")
		}
		if after := len(e.deployments(t, appID)); after != before {
			t.Errorf("deployments = %d, want %d: nothing is recorded", after, before)
		}
	}

	// A Deploy with another image is checked before it is recorded; one with the same image is recorded first,
	// and answers within its budget with the attempt in the history.
	t.Run("Deploy, the stored secrets", func(t *testing.T) {
		e := withSecret(t)
		e.Reg.AddIndex("traefik/whoami", "1.0", otherDigest)
		stall(t, e, "/v1/vars")
		check(t, e, "whoami", "/apps/whoami/deploy", url.Values{"image.web": {"traefik/whoami:1.0"}})
	})
	t.Run("a variables save, the stored secrets", func(t *testing.T) {
		e := withSecret(t)
		_, page := e.get(t, "/apps/whoami/variables")
		f := formWith(t, page, "/apps/whoami/variables/env")
		f.Values.Set("env", "MODE=other")
		stall(t, e, "/v1/vars")
		check(t, e, "whoami", "/apps/whoami/variables/env", f.Values)
	})
	t.Run("Refresh secrets, the stored secrets", func(t *testing.T) {
		e := refsEnv(t)
		e.duoWithRef(t)
		stall(t, e.consoleEnv, "/v1/vars")
		check(t, e.consoleEnv, "duo", "/apps/duo/secrets/refresh", url.Values{})
	})
	t.Run("Deploy, a built service's Git access", func(t *testing.T) {
		e := newConsoleEnv(t)
		e.seedBuilt(t, uiShopRepo, app.BuildAccessToken)
		stall(t, e, "/v1/var/")
		check(t, e, "shop", "/apps/shop/deploy", url.Values{})
	})
	// The zone is added after the app's deploy, so its host has no record yet and the next deploy asks for the
	// zone's token before it records anything.
	t.Run("Deploy, a DNS zone's token", func(t *testing.T) {
		e := newDNSEnv(t)
		rec, err := e.Svc.Deploy(context.Background(), whoamiApp(), app.TriggerManual)
		if err != nil {
			t.Fatalf("Deploy: %v", err)
		}
		e.waitDeploy(t, rec.Deployment.ID)
		e.addZone(t, "example.com", false)
		e.Reg.AddIndex("traefik/whoami", "1.0", otherDigest)
		stall(t, e.consoleEnv, "/v1/var/")
		check(t, e.consoleEnv, "whoami", "/apps/whoami/deploy", url.Values{"image.web": {"traefik/whoami:1.0"}})
	})
}

// New app saves the app and records its first deploy before it reads anything more of Nomad, so a stall there is
// waited out on the deploy's budget, and putting the secrets back after it must still end before the write timeout.
func TestAStalledFirstDeployAnswersBeforeTheWriteTimeout(t *testing.T) {
	const budget = time.Second
	e := newDNSEnv(t)
	e.addZone(t, "example.com", false)
	e.Svc.SetDeployTimingForTests(budget, 100*time.Millisecond)
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.WriteTimeout = budget + 7*time.Second // under the 10 s the secrets get when there is room
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	e.Nomad.StallReads("/v1/var/")
	t.Cleanup(e.Nomad.ReleaseReads)

	resp, body := e.postBounded(t, "/apps", postedForm("shop", "traefik/whoami:latest", "80", "shop.example.com", "/"))
	wantRefusal(t, resp, body, http.StatusBadGateway, "Nomad didn't answer in time, so the deploy didn't start.")
	if got := text(body); !strings.Contains(got, "shop was saved, but its first deploy didn't start") {
		t.Errorf("the form doesn't say the app was saved:\n%s", got)
	}
}

// A Stop that waited out a stalled Nomad on its own budget leaves its refusal page no Nomad time, so the page
// still arrives before the write timeout, however long the request's limit is.
func TestAStalledStopAnswersBeforeTheWriteTimeout(t *testing.T) {
	const budget = 3 * time.Second // the first deploy has it too: room for a loaded machine
	e := newConsoleEnvWith(t, func(svc *service.Service, _ *deploytest.Nomad) {
		svc.SetDeployTimingForTests(budget, 100*time.Millisecond)
	})
	rec, err := e.Svc.Deploy(context.Background(), whoamiApp(), app.TriggerManual)
	if err != nil {
		t.Fatalf("Deploy: %v", err)
	}
	e.waitDeploy(t, rec.Deployment.ID)
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.WriteTimeout = budget + 3*time.Second
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	e.Svc.SetNomadReadLimitForTests(time.Minute)
	// The stop is a write; the page drawn after it reads.
	e.Nomad.StallWrites()
	e.Nomad.StallReads()
	t.Cleanup(e.Nomad.ReleaseWrites)
	t.Cleanup(e.Nomad.ReleaseReads)

	// Recent actions on that page keeps the recorded error as it is, so only the sentence is checked.
	resp, body := e.postBounded(t, "/apps/whoami/stop", url.Values{})
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502:\n%s", resp.StatusCode, text(body))
	}
	const want = "Nomad didn't answer in time, so the app may not have changed. The attempt is in Recent actions."
	if got := text(body); !strings.Contains(got, want) {
		t.Errorf("the answer lacks %q:\n%s", want, got)
	}
}

// A schedule's Stop run and Delete write Nomad on the request's clock: the words these pages already have.
func TestStalledNomadScheduleWritesAnswer(t *testing.T) {
	e := schedEnv(t)
	sc := e.schedule(t, "whoami", "report", "0 3 * * *", "true")
	run, err := e.Svc.RunScheduleNow(context.Background(), sc.ID)
	if err != nil {
		t.Fatalf("RunScheduleNow: %v", err)
	}
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	e.Nomad.StallWrites()
	t.Cleanup(e.Nomad.ReleaseWrites)
	const want = "Caravana couldn't do that to report: Nomad didn't answer in time. Try again in a moment."

	resp, body := e.postBounded(t, "/schedules/"+sc.ID+"/runs/"+run.ID+"/stop", url.Values{})
	wantRefusal(t, resp, body, http.StatusBadGateway, want)
	resp, body = e.postBounded(t, "/schedules/"+sc.ID+"/delete", url.Values{})
	wantRefusal(t, resp, body, http.StatusBadGateway, want)
	if _, err := e.Svc.GetSchedule(context.Background(), sc.ID); err != nil {
		t.Errorf("the schedule: %v, want it kept", err)
	}
}
