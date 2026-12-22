package ui

import (
	"context"
	"crypto/x509"
	"fmt"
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
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The actions that write Nomad Variables, against a Nomad that stalls, can't be reached or answers with an
// error (7vjm). The sentences are the designer's, word for word.

const writeSentinel = "s3cret-sentinel-7vjm"

var alertPattern = regexp.MustCompile(`(?s)class="cv-(?:error|notice)"[^>]*>\s*<span class="cv-mark[^>]*></span>\s*<span>(.*?)</span>\s*</(?:span|div)>`)

// alertsOf is the text of every error and notice a page draws.
func alertsOf(body string) []string {
	var out []string
	for _, m := range alertPattern.FindAllStringSubmatch(body, -1) {
		out = append(out, text(m[1]))
	}
	return out
}

// writePost is a post that writes Nomad Variables, made ready on a console of its own.
type writePost struct {
	e    *consoleEnv
	path string
	form url.Values
}

// post sends it, after holding the request's Nomad time to stallLimit.
func (p writePost) post(t *testing.T) (*http.Response, string) {
	t.Helper()
	p.e.Svc.SetNomadReadLimitForTests(stallLimit)
	return p.e.postBounded(t, p.path, p.form)
}

// wantAlert fails unless the page answers status and one of its alerts is want (or starts with it, when want
// ends with ": "), and holds no secret.
func wantAlert(t *testing.T, resp *http.Response, body string, status int, want string) string {
	t.Helper()
	if resp.StatusCode != status {
		t.Errorf("status = %d, want %d:\n%s", resp.StatusCode, status, text(body))
	}
	if strings.Contains(body, writeSentinel) {
		t.Error("the page holds a secret")
	}
	alerts := alertsOf(body)
	for _, a := range alerts {
		if a == want || (strings.HasSuffix(want, ": ") && strings.HasPrefix(a, want)) {
			return a
		}
	}
	t.Errorf("no alert %q among %q:\n%s", want, alerts, text(body))
	return ""
}

// writeCase is one sentence set of a post.
type writeCase struct {
	name  string
	setup func(t *testing.T) writePost
	// stall holds the call the case is about; by default every write of a variable.
	stall func(e *consoleEnv)
	// stalled and unreachable are the alerts for a Nomad that stalls or can't be reached. "" skips the last.
	stalled, unreachable string
	// down makes Nomad fail the way unreachable is about; by default it can't be reached at all.
	down func(e *consoleEnv)
	// page checks what else the page of a stalled post draws.
	page func(t *testing.T, body string)
}

func stallWrites(prefixes ...string) func(e *consoleEnv) {
	return func(e *consoleEnv) {
		e.Nomad.StallWrites(prefixes...)
	}
}

func runWriteCases(t *testing.T, cases []writeCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name+"/stall", func(t *testing.T) {
			p := tc.setup(t)
			p.e.Svc.SetKeepTryingForTests(time.Second, 10*time.Millisecond, time.Minute)
			stall := tc.stall
			if stall == nil {
				stall = stallWrites("/v1/var/")
			}
			stall(p.e)
			t.Cleanup(p.e.Nomad.ReleaseWrites)
			t.Cleanup(p.e.Nomad.ReleaseReads)
			resp, body := p.post(t)
			wantAlert(t, resp, body, http.StatusBadGateway, tc.stalled)
			if strings.Contains(text(body), "nomad unavailable") {
				t.Errorf("the answer holds Nomad's raw error:\n%s", text(body))
			}
			if tc.page != nil {
				tc.page(t, body)
			}
		})
		if tc.unreachable != "" {
			t.Run(tc.name+"/unreachable", func(t *testing.T) {
				p := tc.setup(t)
				if tc.down != nil {
					tc.down(p.e)
				} else {
					p.e.Nomad.Down()
				}
				resp, body := p.post(t)
				wantAlert(t, resp, body, http.StatusBadGateway, tc.unreachable)
			})
		}
	}
}

// ---- the team password ------------------------------------------------------------------------

// teamDomainPost is New password of a Team-only domain.
func teamDomainPost(t *testing.T) writePost {
	t.Helper()
	e := optionsEnv(t)
	resp, body := e.postForm(t, "/domains/app.example.com/options", optionsOf(e, t, "shop", "web", url.Values{"teamOnly": {"on"}}))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("turn Team only on = %d:\n%s", resp.StatusCode, text(body))
	}
	return writePost{e: e, path: "/domains/app.example.com/team-password", form: url.Values{"app": {"shop"}, "service": {"web"}}}
}

// previewPost saves the preview settings of shop with a new password while pr-7 has a domain.
func previewPost(t *testing.T) writePost {
	t.Helper()
	e := shopConsole(t)
	ctx := context.Background()
	first := writeSentinel + "-first"
	if _, err := e.Svc.SetPreviewSettings(ctx, "shop", service.PreviewSettingsInput{Password: &first}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CreateEnvironment(ctx, "shop", "pr-7"); err != nil {
		t.Fatal(err)
	}
	id := app.Place{Project: "shop", Environment: "pr-7", Name: "web"}.ID()
	e.deploy(t, domainsApp(id, "pr-7.shop.example.com"))
	return writePost{e: e, path: "/projects/shop/previews/settings", form: url.Values{"password": {writeSentinel + "-next"}}}
}

func TestTeamPasswordSentences(t *testing.T) {
	const keptOld = "Nomad couldn't keep the new password, so the old one still works."
	runWriteCases(t, []writeCase{
		{name: "new password", setup: teamDomainPost, unreachable: keptOld,
			stalled: "Nomad didn't answer in time, so the old password may no longer work. Make a new password again."},
		{name: "preview settings", setup: previewPost, unreachable: keptOld,
			stalled: "Nomad didn't answer in time, so the old password may no longer work. Type the new one again and save."},
	})
}

// D5: a password the variable took although Nomad didn't answer is shown, as any new one.
func TestALandedTeamPasswordIsShown(t *testing.T) {
	p := teamDomainPost(t)
	p.e.Nomad.StallAppliedWrites("/v1/var/")
	t.Cleanup(p.e.Nomad.ReleaseWrites)
	resp, body := p.post(t)
	pw := passwordRe.FindStringSubmatch(body)
	if resp.StatusCode != http.StatusOK || pw == nil {
		t.Fatalf("status = %d, want 200 with the password:\n%s", resp.StatusCode, text(body))
	}
	if a := alertsOf(body); len(a) != 0 {
		t.Errorf("alerts = %q, want none", a)
	}
	row, err := p.e.Store.TeamPassword(context.Background(), "app.example.com")
	if err != nil || !deploy.CheckTeamPassword(row.Hash, pw[1]) {
		t.Errorf("the table doesn't verify the password shown (%v)", err)
	}
	router := nomadjob.DomainRouterName("shop", "web", "app.example.com")
	if p.e.Nomad.Variable(deploy.TraefikVariablePath)[nomadjob.TeamAuthMiddleware(router)] != deploy.TeamLine(row.Hash) {
		t.Error("the variable doesn't hold the table's hash")
	}
}

// B12: a look that finds the old password says what a look that gets no answer says.
func TestAnOldOrUntoldTeamPasswordSaysTheSame(t *testing.T) {
	const want = "Nomad didn't answer in time, so the old password may no longer work. Make a new password again."
	for _, tc := range []struct {
		name  string
		stall func(e *consoleEnv)
	}{
		{"the old one found", stallWrites("/v1/var/")}, // not landed
		{"can't tell", func(e *consoleEnv) {
			written := e.Nomad.StallAppliedWrites("/v1/var/")
			go func() { // the look, after the write, gets no answer either
				<-written
				e.Nomad.StallReads("/v1/var/")
			}()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := teamDomainPost(t)
			p.e.Svc.SetKeepTryingForTests(time.Second, 10*time.Millisecond, time.Minute)
			tc.stall(p.e)
			t.Cleanup(p.e.Nomad.ReleaseWrites)
			t.Cleanup(p.e.Nomad.ReleaseReads)
			resp, body := p.post(t)
			wantAlert(t, resp, body, http.StatusBadGateway, want)
			if passwordRe.MatchString(body) {
				t.Error("a password is shown")
			}
		})
	}
}

// ---- try again, pin, git access ---------------------------------------------------------------

// ordering is a console with a certificate issuer and a domain, wait.example.com, that can be ordered again.
func ordering(t *testing.T) *consoleEnv {
	t.Helper()
	e := newConsoleEnv(t)
	e.seed(t, domainsApp("shop", "wait.example.com"),
		seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1})
	e.Svc.SetPublicURL("https://console.example.com")
	here := []string{"203.0.113.1"}
	e.Svc.SetEdge(edgetest.FakeResolver{Hosts: map[string][]string{"console.example.com": here, "wait.example.com": here}},
		&edgetest.FakeDialer{Default: []*x509.Certificate{edgetest.TraefikDefault(t)}})
	e.Svc.SetCertResolver("letsencrypt")
	e.seedCheck(t, checkSeed{host: "wait.example.com", app: "shop", dns: edge.DNSOK, seen: here, expected: here, cert: edge.CertPending, issuer: edge.TraefikOwn})
	refused := store.ACMEError{Type: "connection", Status: 400, Address: "203.0.113.7", At: e.Clock.Now().UTC().Add(-time.Hour)}
	if err := e.Store.SetDomainACMEError(context.Background(), "wait.example.com", &refused); err != nil {
		t.Fatal(err)
	}
	return e
}

// builtWithToken is a console with the built app shop, whose service has a token stored.
func builtWithToken(t *testing.T) *consoleEnv {
	t.Helper()
	e := newConsoleEnv(t)
	e.seedBuilt(t, uiShopRepo, app.BuildAccessToken)
	if _, err := e.Svc.SetGitToken(context.Background(), "shop", "web", "", writeSentinel); err != nil {
		t.Fatal(err)
	}
	return e
}

func removeAccess(t *testing.T) writePost {
	t.Helper()
	return writePost{e: builtWithToken(t), path: "/apps/shop/services/web/git-access/remove", form: url.Values{}}
}

// twoBuilt is Make a new key for the service web, from Configure, of an app that builds worker too.
func twoBuilt(t *testing.T) writePost {
	t.Helper()
	e := newConsoleEnv(t)
	a := e.seedBuilt(t, "git@github.com:acme/shop.git", app.BuildAccessDeployKey)
	worker := a.Services[0]
	worker.Name, worker.Domains = "worker", nil
	a.Services = append(a.Services, worker)
	if _, err := e.Store.SaveApp(context.Background(), a, nil); err != nil {
		t.Fatal(err)
	}
	return writePost{e: e, path: "/apps/shop/services/web/git-access/deploy-key", form: url.Values{"from": {gitFromConfigure}}}
}

// A page never gives two causes: the other service's section names the one the post's words name.
func TestOtherServicesGitAccessSaysWhyItIsUnread(t *testing.T) {
	const unshown = "so the stored key or token can't be shown"
	for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			p := twoBuilt(t)
			p.e.Nomad.FailVariables(status)
			resp, body := p.post(t)
			wantAlert(t, resp, body, http.StatusBadGateway, "Nomad answered with an error, so nothing was changed: ")
			if got := text(body); strings.Count(got, "Nomad answered with an error, "+unshown+": ") != 1 || strings.Contains(got, "can't be reached") {
				t.Errorf("want worker's section to say once that Nomad answered with an error, and no \"can't be reached\":\n%s", got)
			}
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		p := twoBuilt(t)
		p.e.Nomad.Down()
		_, body := p.post(t)
		if got := text(body); strings.Count(got, "Nomad can't be reached right now, "+unshown+".") != 1 {
			t.Errorf("want worker's section to say once that Nomad can't be reached:\n%s", got)
		}
	})
	t.Run("a post refused for what was typed", func(t *testing.T) {
		p := removeAccess(t)
		p.path, p.form = "/apps/shop/services/web/git-access/token", url.Values{"token": {""}, "from": {gitFromConfigure}}
		p.e.Nomad.StallReads("/v1/var/")
		t.Cleanup(p.e.Nomad.ReleaseReads)
		resp, body := p.post(t)
		if got := text(body); resp.StatusCode != http.StatusUnprocessableEntity || strings.Count(got, "Nomad didn't answer in time, "+unshown+".") != 1 {
			t.Errorf("status = %d, want 422 and the reason once:\n%s", resp.StatusCode, got)
		}
	})
}

func TestOrderPinAndGitAccessSentences(t *testing.T) {
	order := func(t *testing.T) writePost {
		return writePost{e: ordering(t), path: "/domains/wait.example.com/order", form: url.Values{}}
	}
	pin := func(action string) func(t *testing.T) writePost {
		return func(t *testing.T) writePost {
			e := backupsEnv(t, true)
			id := seedRuns(t, e, 2)[0]
			if action == "unpin" {
				if _, err := e.Store.PinBackup(context.Background(), "duo", id, "golden", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			return writePost{e: e, path: "/apps/duo/backups/" + id + "/" + action, form: url.Values{"label": {"golden"}}}
		}
	}
	git := func(repo, access, call string, form url.Values) func(t *testing.T) writePost {
		return func(t *testing.T) writePost {
			e := newConsoleEnv(t)
			e.seedBuilt(t, repo, access)
			return writePost{e: e, path: "/apps/shop/services/web/git-access/" + call, form: form}
		}
	}
	// offersOnly wants the refused action's form, to do it again as the sentence says, and neither of the others.
	offersOnly := func(call string) func(t *testing.T, body string) {
		return func(t *testing.T, body string) {
			t.Helper()
			for _, other := range []string{"deploy-key", "token", "remove"} {
				has := strings.Contains(body, `action="/apps/shop/services/web/git-access/`+other+`"`)
				if has != (other == call) {
					t.Errorf("the %s form is on the page: %t, want %t:\n%s", other, has, other == call, text(body))
				}
			}
			const removes = "The stored key or token is deleted. A build that needs it is refused until you make another."
			if call == "remove" && !strings.Contains(text(body), removes) {
				t.Errorf("the page doesn't say %q:\n%s", removes, text(body))
			}
		}
	}
	const unread = "caravana couldn't reach Nomad's variables, where the key or token is kept, so nothing was changed."
	runWriteCases(t, []writeCase{
		{name: "try again", setup: order,
			stalled:     "Nomad didn't answer in time, so the certificate may not have been ordered. Try again in a moment.",
			unreachable: "Nomad couldn't be reached, so nothing was ordered. Try again in a moment."},
		{name: "pin", setup: pin("pin"), stalled: "Nomad didn't answer in time, so the backup job may not have the change. Pin it again."},
		{name: "unpin", setup: pin("unpin"), stalled: "Nomad didn't answer in time, so the backup job may not have the change. Unpin it again."},
		{name: "make a new key", page: offersOnly("deploy-key"), setup: git("git@github.com:acme/shop.git", app.BuildAccessDeployKey, "deploy-key", url.Values{}),
			stalled: "Nomad didn't answer in time, so the deploy key may have changed. Make a new key again.", unreachable: unread},
		{name: "save a token", page: offersOnly("token"), setup: git(uiShopRepo, app.BuildAccessToken, "token", url.Values{"token": {writeSentinel}}),
			stalled: "Nomad didn't answer in time, so the token may not have been saved. Add it again.", unreachable: unread},
		// The other built service of the page has no post of its own to say why its section shows nothing.
		{name: "make a new key, two built services", setup: twoBuilt,
			page: func(t *testing.T, body string) {
				offersOnly("deploy-key")(t, body)
				const why = "Nomad didn't answer in time, so the stored key or token can't be shown."
				if n := strings.Count(text(body), why); n != 1 {
					t.Errorf("%q is on the page %d times, want once, for worker:\n%s", why, n, text(body))
				}
				if strings.Contains(body, "/services/worker/git-access/") {
					t.Error("the page offers an action for worker, whose access couldn't be read")
				}
			},
			stalled: "Nomad didn't answer in time, so the deploy key may have changed. Make a new key again."},
		// Next steps leaves the section out for a repository read anonymously with nothing stored.
		{name: "remove access of a public repository, from Next steps", page: offersOnly("remove"),
			setup: func(t *testing.T) writePost {
				e := newConsoleEnv(t)
				e.seedBuilt(t, uiShopRepo, app.BuildAccessPublic)
				if _, err := e.Svc.SetGitToken(context.Background(), "shop", "web", "", writeSentinel); err != nil {
					t.Fatal(err)
				}
				return writePost{e: e, path: "/apps/shop/services/web/git-access/remove", form: url.Values{"from": {gitFromNext}}}
			},
			stalled: "Nomad didn't answer in time, so the key or token may already be removed. Remove it again."},
		{name: "remove access", setup: removeAccess, page: offersOnly("remove"),
			stalled:     "Nomad didn't answer in time, so the key or token may already be removed. Remove it again.",
			unreachable: unread},
	})
}

// ---- backup storage ---------------------------------------------------------------------------

func TestBackupStorageSentences(t *testing.T) {
	newDestination := func(t *testing.T) writePost {
		e := newConsoleEnv(t)
		form := destForm("main", "backups", "add", "1", "secretAccessKey", writeSentinel)
		return writePost{e: e, path: "/settings/backups", form: form}
	}
	// used is duo with a backed-up postgres service that copies to the default destination, main.
	used := func(t *testing.T) *consoleEnv { return backupsEnv(t, true) }
	edit := func(t *testing.T) writePost {
		return writePost{e: used(t), path: "/settings/backups", form: destForm("main", "moved", "edit", "1")}
	}
	makeDefault := func(t *testing.T) writePost {
		e := used(t)
		addDest(t, e, "offsite", "offsite", writeSentinel)
		return writePost{e: e, path: "/settings/backups/default", form: url.Values{"name": {"offsite"}}}
	}
	addAsDefault := func(t *testing.T) writePost {
		form := destForm("offsite", "offsite", "add", "1", "secretAccessKey", writeSentinel, "default", "1")
		return writePost{e: used(t), path: "/settings/backups", form: form}
	}
	projectBackups := func(t *testing.T) writePost {
		e := used(t)
		addDest(t, e, "offsite", "offsite", writeSentinel)
		ctx := context.Background()
		if _, err := e.Svc.CreateProject(ctx, "shop", "Shop"); err != nil {
			t.Fatal(err)
		}
		a := duoApp()
		a.ID = app.Place{Project: "shop", Environment: "production", Name: "duo"}.ID()
		a.Services[0].Replicas, a.Services[0].Domains = nil, nil
		a.Services[0].Env = append(a.Services[0].Env, app.EnvVar{Name: "POSTGRES_PASSWORD", Value: "pw"})
		a.Services[0].Backup = &app.Backup{Engine: app.BackupPostgres}
		e.deploy(t, a)
		return writePost{e: e, path: "/projects/shop/backups", form: url.Values{"backupDestination": {"offsite"}}}
	}
	remove := func(t *testing.T) writePost {
		e := used(t)
		addDest(t, e, "spare", "spare", writeSentinel)
		return writePost{e: e, path: "/settings/backups/remove", form: url.Values{"name": {"spare"}}}
	}
	jobs := stallWrites("/v1/var/nomad/jobs/")
	const again = "Saved, but Nomad didn't answer in time, so some backup jobs may still use the old destination. "
	runWriteCases(t, []writeCase{
		{name: "save a secret key", setup: newDestination,
			stalled:     "Nomad didn't answer in time, so the secret key may not have been saved. Save the destination again.",
			unreachable: "Nomad couldn't keep the secret key, so nothing was saved: "},
		{name: "save", setup: edit, stall: jobs, stalled: again + "Save again to finish."},
		{name: "a project's backups", setup: projectBackups, stall: jobs, stalled: again + "Save again to finish."},
		{name: "make default", setup: makeDefault, stall: jobs, stalled: again + "Save the new default again under Edit to finish."},
		{name: "add as default", setup: addAsDefault, stall: jobs, stalled: again + "Save the new default again under Edit to finish."},
		{name: "remove", setup: remove,
			stalled: "Removed, but Nomad didn't answer in time, so its secret key may still be stored."},
	})
}

// ---- certificates -----------------------------------------------------------------------------

func TestCertificateSentences(t *testing.T) {
	upload := func(t *testing.T) writePost {
		c := newByoCert(t, 90*24*time.Hour, "*.byo.test")
		return writePost{e: byoEnv(t), path: "/settings/certificates/upload", form: c.form()}
	}
	remove := func(t *testing.T) writePost {
		e := byoEnv(t)
		resp, body := e.postForm(t, "/settings/certificates/upload", newByoCert(t, 90*24*time.Hour, "*.byo.test").form())
		if resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("upload = %d:\n%s", resp.StatusCode, text(body))
		}
		list, err := e.Svc.UploadedCertificates(context.Background())
		if err != nil || len(list) != 1 {
			t.Fatalf("certificates = %+v, %v", list, err)
		}
		return writePost{e: e, path: "/settings/certificates/uploaded/" + list[0].ID + "/remove", form: url.Values{}}
	}
	installers := func(t *testing.T) writePost {
		return writePost{e: byoEnv(t), path: "/settings/certificates/issuer", form: url.Values{"issuer": {"installer"}}}
	}
	custom := func(t *testing.T) writePost {
		e := byoEnv(t)
		dir := acmeDirectoryUI(t, false)
		useDirectory(e, dir)
		return writePost{e: e, path: "/settings/certificates/issuer",
			form: url.Values{"issuer": {"custom"}, "server": {dir.URL + "/directory"}, "email": {"pki@example.com"}}}
	}
	const issuerStall = "Nomad didn't answer in time, so the issuer's settings may not have been saved. Save them again."
	runWriteCases(t, []writeCase{
		{name: "upload", setup: upload,
			stalled:     "Nomad didn't answer in time, so the certificate may not have been saved. Upload it again.",
			unreachable: "Nomad couldn't keep the certificate, so nothing was saved.",
			// A Nomad that can't be reached at all is refused earlier, when Traefik's job is read.
			down: func(e *consoleEnv) { e.Nomad.FailVariables(http.StatusInternalServerError) }},
		{name: "remove", setup: remove,
			stalled:     "Nomad didn't answer in time, so the certificate may already be gone. Remove it again.",
			unreachable: "Nomad couldn't remove the certificate, so nothing changed."},
		{name: "the installer's issuer", setup: installers, stalled: issuerStall},
		{name: "another issuer", setup: custom, stalled: issuerStall},
	})
}

// ---- DNS zones, registries, secret providers ---------------------------------------------------

// dnsSavedZone is a console with the zone example.com saved.
func dnsSavedZone(t *testing.T) *dnsEnv {
	t.Helper()
	e := newDNSEnv(t)
	e.addZone(t, "example.com", false)
	return e
}

func TestDNSZoneSentences(t *testing.T) {
	save := func(t *testing.T) writePost {
		e := newDNSEnv(t)
		return writePost{e: e.consoleEnv, path: "/settings/dns", form: url.Values{"zone": {"example.com"}, "provider": {"cloudflare"}, "token": {dnsSentinel}}}
	}
	remove := func(t *testing.T) writePost {
		return writePost{e: dnsSavedZone(t).consoleEnv, path: "/settings/dns/remove", form: url.Values{"zone": {"example.com"}}}
	}
	// The zone's records are turned to proxied while Nomad is too slow to give the token twice.
	records := func(t *testing.T) writePost {
		e := dnsSavedZone(t)
		e.deploy(t, whoamiApp())
		return writePost{e: e.consoleEnv, path: "/settings/dns",
			form: url.Values{"zone": {"example.com"}, "provider": {"cloudflare"}, "proxied": {"1"}, "edit": {"1"}}}
	}
	const kept = "Saved, but the old setting stays on 1 record; the next save tries again." // B16
	runWriteCases(t, []writeCase{
		{name: "save", setup: save,
			stalled:     "Nomad didn't answer in time, so the token may not have been saved. Save it again.",
			unreachable: "Nomad couldn't keep the token, so nothing was saved: "},
		{name: "remove", setup: remove,
			stalled:     "Nomad didn't answer in time, so the zone is still listed, and its token may already be gone. Remove it again.",
			unreachable: "Nomad couldn't remove the token, so the zone is still listed: "},
		{name: "records not changed", setup: records,
			stall:   func(e *consoleEnv) { e.Nomad.DelayReads(stallLimit*2/3, "/v1/var/") },
			stalled: kept},
	})
}

// registryCopies is a console with credentials for the test registry and duo's deployment that holds a copy.
func registryCopies(t *testing.T) (*consoleEnv, string) {
	t.Helper()
	e := newConsoleEnv(t)
	e.Reg.RequireToken(true)
	e.Reg.RequireLogin("deploy", writeSentinel)
	e.Reg.AddIndex("acme/shop", "v1", sampleDigest)
	host := e.Reg.Host()
	resp, body := e.postForm(t, "/settings/registries", url.Values{"host": {host}, "username": {"deploy"}, "password": {writeSentinel}})
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("save the registry = %d:\n%s", resp.StatusCode, text(body))
	}
	a := whoamiApp()
	a.Services[0].Image = host + "/acme/shop:v1"
	e.deploy(t, a)
	return e, host
}

func TestRegistrySentences(t *testing.T) {
	save := func(t *testing.T) writePost {
		e := newConsoleEnv(t)
		return writePost{e: e, path: "/settings/registries", form: url.Values{"host": {"ghcr.io"}, "username": {"bot"}, "password": {writeSentinel}}}
	}
	remove := func(t *testing.T) writePost {
		e, host := registryCopies(t)
		return writePost{e: e, path: "/settings/registries/remove", form: url.Values{"host": {host}}}
	}
	saveCopies := func(t *testing.T) writePost {
		e, host := registryCopies(t)
		return writePost{e: e, path: "/settings/registries",
			form: url.Values{"host": {host}, "username": {"deploy"}, "password": {writeSentinel + "-next"}, "edit": {"1"}}}
	}
	copies := stallWrites("/v1/var/nomad/jobs/")
	runWriteCases(t, []writeCase{
		{name: "save", setup: save,
			stalled:     "Nomad didn't answer in time, so the credentials may not have been saved. Save them again.",
			unreachable: "Nomad couldn't keep the credentials, so nothing was saved: "},
		{name: "save, the copies", setup: saveCopies, stall: copies,
			stalled: "Saved, but Nomad didn't answer in time, so apps already deployed may still have the old credentials. Save them again to finish."},
		{name: "remove", setup: remove, stall: stallWrites("/v1/var/caravana/"),
			stalled:     "Nomad didn't answer in time, so the registry is still listed, and its credentials may already be gone. Remove it again.",
			unreachable: "Nomad couldn't remove the credentials, so the registry is still listed: "},
		{name: "remove, the copies", setup: remove, stall: copies,
			stalled: "Removed, but Nomad didn't answer in time, so apps already deployed may still have its credentials."},
	})
}

// B10: the row is gone and the copies couldn't be changed.
func TestRegistryRemovedButCopiesRefused(t *testing.T) {
	e, host := registryCopies(t)
	e.Nomad.FailVariableList("nomad/jobs/", http.StatusForbidden)
	resp, body := e.postBounded(t, "/settings/registries/remove", url.Values{"host": {host}})
	got := wantAlert(t, resp, body, http.StatusBadGateway, "Removed, but apps already deployed still have the old credentials: ")
	wantNoWrappers(t, got)
}

func TestSecretProviderSentences(t *testing.T) {
	save := func(t *testing.T) writePost {
		e := newSourcesEnv(t)
		return writePost{e: e.consoleEnv, path: "/settings/secret-providers", form: bellaForm("bella-prod")}
	}
	remove := func(t *testing.T) writePost {
		e := newSourcesEnv(t)
		e.addProvider(t, "bella-prod", bellaForm("bella-prod"))
		return writePost{e: e.consoleEnv, path: "/settings/secret-providers/remove", form: url.Values{"name": {"bella-prod"}}}
	}
	runWriteCases(t, []writeCase{
		{name: "save", setup: save,
			stalled:     "Nomad didn't answer in time, so the credentials may not have been saved. Save them again.",
			unreachable: "Nomad couldn't keep the credentials, so nothing was saved: "},
		{name: "remove", setup: remove,
			stalled:     "Nomad didn't answer in time, so the provider is still listed, and its credentials may already be gone. Remove it again.",
			unreachable: "Nomad couldn't remove the credentials, so the provider is still listed: "},
	})
}

// ---- notifications ----------------------------------------------------------------------------

func TestNotificationSentences(t *testing.T) {
	channel := func(t *testing.T) (*consoleEnv, string) {
		t.Helper()
		e := newConsoleEnv(t)
		in := serviceInput("ntfy", "phone", "https://ntfy.example.test/topic")
		created, err := e.Svc.CreateNotificationChannel(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		return e, created.ID
	}
	add := func(t *testing.T) writePost {
		return writePost{e: newConsoleEnv(t), path: "/settings/notifications",
			form: url.Values{"kind": {"webhook"}, "name": {"hook"}, "url": {"https://hooks.example.test/" + writeSentinel}, "events": {"problems"}}}
	}
	save := func(t *testing.T) writePost {
		e, id := channel(t)
		return writePost{e: e, path: "/settings/notifications/" + id,
			form: url.Values{"kind": {"ntfy"}, "name": {"phone"}, "url": {"https://ntfy.example.test/" + writeSentinel}, "events": {"problems"}}}
	}
	secret := func(t *testing.T) writePost {
		e := newConsoleEnv(t)
		created, err := e.Svc.CreateNotificationChannel(context.Background(), serviceInput("webhook", "hook", "https://hooks.example.test/x"))
		if err != nil {
			t.Fatal(err)
		}
		id := created.ID
		return writePost{e: e, path: "/settings/notifications/" + id + "/secret", form: url.Values{}}
	}
	remove := func(t *testing.T) writePost {
		e, id := channel(t)
		return writePost{e: e, path: "/settings/notifications/" + id + "/remove", form: url.Values{}}
	}
	const saved = "Nomad didn't answer in time, so the channel's secret may not have been saved. Save it again."
	const unsaved = "Nomad couldn't keep the channel's secret, so nothing was saved: "
	runWriteCases(t, []writeCase{
		{name: "add", setup: add, stalled: saved, unreachable: unsaved},
		{name: "save", setup: save, stalled: saved, unreachable: unsaved},
		{name: "new signing secret", setup: secret,
			stalled:     "Nomad didn't answer in time, so the old secret may no longer work. Make a new signing secret again.",
			unreachable: "Nomad couldn't keep the new secret, so the old one still works: "},
		{name: "remove", setup: remove,
			stalled:     "Nomad didn't answer in time, so the channel is still listed, and its secret may already be gone. Remove it again.",
			unreachable: "Nomad couldn't remove the channel's secret, so the channel is still listed: "},
	})
}

// ---- a Nomad that answers with an error (B1-B7, B9) and Restart (B20) ----------------------------

// wantNoWrappers fails when a sentence holds Caravana's own words around Nomad's, or asks to try again as if
// Nomad hadn't answered.
func wantNoWrappers(t *testing.T, alert string) {
	t.Helper()
	for _, not := range []string{"unavailable:", "rejected the job", "Try again", "reached"} {
		if strings.Contains(alert, not) {
			t.Errorf("the sentence holds %q: %q", not, alert)
		}
	}
}

// answeredCase is a post whose Nomad answers with an error.
type answeredCase struct {
	name  string
	setup func(t *testing.T) writePost
	fail  func(e *consoleEnv, status int)
	want  string // the alert up to the cause
}

func failVariables(e *consoleEnv, status int) { e.Nomad.FailVariables(status) }
func failNodes(e *consoleEnv, status int)     { e.Nomad.FailNodeReads(status) }

func TestAnsweredWithAnError(t *testing.T) {
	join := func(t *testing.T) writePost {
		e := serversEnv(t)
		return writePost{e: e, path: "/ops/servers", form: url.Values{"name": {"fsn-3"}, "pool": {"gpu"}}}
	}
	removeServer := func(t *testing.T) writePost {
		e := serversEnv(t)
		e.readyServer(t, "fsn-1")
		return writePost{e: e, path: "/ops/servers/fsn-1/remove", form: url.Values{}}
	}
	cancelJoin := func(t *testing.T) writePost {
		e := serversEnv(t)
		j, _ := e.join(t, "fsn-2")
		return writePost{e: e, path: "/ops/servers/joins/" + j.Server.ID + "/cancel", form: url.Values{}}
	}
	address := func(t *testing.T) writePost {
		e := newAddressEnv(t)
		token := "dns-token"
		if _, _, err := e.Svc.SaveDNSZone(context.Background(), service.DNSZoneInput{Zone: "example.com", Provider: "cloudflare", Token: &token}); err != nil {
			t.Fatal(err)
		}
		return writePost{e: e.consoleEnv, path: "/ops/console-address/changes",
			form: url.Values{"domain": {"fresh.example.com"}, "createDNSRecord": {"on"}}}
	}
	zoneTest := func(t *testing.T) writePost {
		return writePost{e: dnsSavedZone(t).consoleEnv, path: "/settings/dns/test", form: url.Values{"zone": {"example.com"}}}
	}
	tryAgain := func(t *testing.T) writePost {
		return writePost{e: ordering(t), path: "/domains/wait.example.com/order", form: url.Values{}}
	}
	git := func(repo, access, call string, form url.Values) func(t *testing.T) writePost {
		return func(t *testing.T) writePost {
			e := newConsoleEnv(t)
			e.seedBuilt(t, repo, access)
			return writePost{e: e, path: "/apps/shop/services/web/git-access/" + call, form: form}
		}
	}
	removeZone := func(t *testing.T) writePost {
		return writePost{e: dnsSavedZone(t).consoleEnv, path: "/settings/dns/remove", form: url.Values{"zone": {"example.com"}}}
	}
	removeRegistry := func(t *testing.T) writePost {
		e, host := registryCopies(t)
		return writePost{e: e, path: "/settings/registries/remove", form: url.Values{"host": {host}}}
	}
	removeProvider := func(t *testing.T) writePost {
		e := newSourcesEnv(t)
		e.addProvider(t, "bella-prod", bellaForm("bella-prod"))
		return writePost{e: e.consoleEnv, path: "/settings/secret-providers/remove", form: url.Values{"name": {"bella-prod"}}}
	}
	removeChannel := func(t *testing.T) writePost {
		e := newConsoleEnv(t)
		created, err := e.Svc.CreateNotificationChannel(context.Background(), serviceInput("webhook", "hook", "https://hooks.example.test/x"))
		if err != nil {
			t.Fatal(err)
		}
		return writePost{e: e, path: "/settings/notifications/" + created.ID + "/remove", form: url.Values{}}
	}
	restart := func(t *testing.T) writePost {
		return writePost{e: actionsEnv(t), path: "/apps/whoami/restart", form: url.Values{}}
	}
	const answered = "Nomad answered with an error, so "
	cases := []answeredCase{
		{"add a server", join, failVariables, answered + "the join command can't be made: "},
		{"remove a server", removeServer, failNodes, answered + "caravana can't tell whether fsn-1 is running: "},
		{"cancel a join", cancelJoin, failNodes, answered + "caravana can't tell whether fsn-2 is running: "},
		{"console address", address, failVariables, answered + "caravana can't tell whether the address can change: "},
		{"test a zone", zoneTest, failVariables, answered + "the zone's token couldn't be read: "},
		{"try again", tryAgain, failVariables, answered + "nothing was ordered: "},
		{"make a new key", git("git@github.com:acme/shop.git", app.BuildAccessDeployKey, "deploy-key", url.Values{}), failVariables,
			answered + "nothing was changed: "},
		{"save a token", git(uiShopRepo, app.BuildAccessToken, "token", url.Values{"token": {writeSentinel}}), failVariables,
			answered + "nothing was changed: "},
		{"remove access", removeAccess, failVariables, answered + "nothing was changed: "},
		{"restart", restart, func(e *consoleEnv, status int) { e.Nomad.FailAllocations(status) }, answered + "the app wasn't restarted: "},
		{"remove a zone", removeZone, failVariables, "Nomad couldn't remove the token, so the zone is still listed: "},
		{"remove a registry", removeRegistry, failVariables, "Nomad couldn't remove the credentials, so the registry is still listed: "},
		{"remove a provider", removeProvider, failVariables, "Nomad couldn't remove the credentials, so the provider is still listed: "},
		{"remove a channel", removeChannel, failVariables, "Nomad couldn't remove the channel's secret, so the channel is still listed: "},
	}
	for _, tc := range cases {
		for _, status := range []int{http.StatusForbidden, http.StatusInternalServerError} {
			t.Run(tc.name+"/"+http.StatusText(status), func(t *testing.T) {
				p := tc.setup(t)
				tc.fail(p.e, status)
				resp, body := p.post(t)
				for range 100 { // the deploy a setup waits for holds the app's lock a moment longer than its record says
					if resp.StatusCode != http.StatusConflict {
						break
					}
					time.Sleep(50 * time.Millisecond)
					resp, body = p.post(t)
				}
				got := wantAlert(t, resp, body, http.StatusBadGateway, tc.want)
				wantNoWrappers(t, got)
				if strings.Contains(got, "Recent actions") {
					t.Errorf("the sentence names Recent actions: %q", got)
				}
			})
		}
	}
}

func TestRestartWithNomadUnreachable(t *testing.T) {
	e := actionsEnv(t)
	e.Nomad.Down()
	var resp *http.Response
	var body string
	for range 100 {
		resp, body = e.postBounded(t, "/apps/whoami/restart", url.Values{})
		if resp.StatusCode != http.StatusConflict {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The app page says elsewhere what it can't read, in Nomad's words: only the alert is this action's.
	wantAlert(t, resp, body, http.StatusBadGateway, "Nomad couldn't be reached, so the app wasn't restarted. Try again in a moment.")
	if acts, err := e.Svc.ListActions(context.Background(), "whoami", 20); err != nil || len(acts) != 0 {
		t.Errorf("actions = %+v, %v, want none recorded", acts, err)
	}
}

// The words for an error deploy makes: a 403, a 500, a dial that timed out and a stall, on every helper
// that picks between them. A console test can't make a dial time out.
func TestNomadWordsForEachFailure(t *testing.T) {
	answering := func(status int) error {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "boom", status) }))
		t.Cleanup(srv.Close)
		return saveZoneToken(t, context.Background(), srv.URL)
	}
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(silent.Close)
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	dial := &deployDialError{"nomad unavailable: Nomad is unreachable at http://10.0.0.1:4646 (list nodes): dial tcp 10.0.0.1:4646: i/o timeout"}

	const stalled, unreachable = "STALLED", "UNREACHABLE"
	for _, tc := range []struct {
		name string
		err  error
		kind string
	}{
		{"403", answering(http.StatusForbidden), "answered"},
		{"500", answering(http.StatusInternalServerError), "answered"},
		{"dial timeout", dial, unreachable},
		{"stall", saveZoneToken(t, short, silent.URL), stalled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatal("the call succeeded")
			}
			restartStatus, restart, ok := actionRefusal(tc.err, "restart")
			git := &gitPost{}
			gitStatus, gitOK := gitAccessRefusal(fmt.Errorf("write the Git access: %w (%v)", secrets.ErrUnavailable, tc.err), git, ", STALLED") // as service words it
			words := map[string]string{
				"add a server":  nomadRefusal(tc.err, ", "+stalled, unreachable, "the join command can't be made"),
				"remove server": removeRefusalWords(tc.err, "fsn-1"),
				"restart":       restart.String(),
				"git access":    git.Notice.String(),
			}
			if !ok || !gitOK || restartStatus != http.StatusBadGateway || gitStatus != http.StatusBadGateway {
				t.Errorf("statuses = %d (%v), %d (%v), want 502", restartStatus, ok, gitStatus, gitOK)
			}
			want := map[string]string{}
			switch tc.kind {
			case stalled:
				want = map[string]string{
					"add a server":  "Nomad didn't answer in time, STALLED",
					"remove server": "Nomad didn't answer in time, so caravana can't tell whether fsn-1 is running. Try again in a moment.",
					"restart":       "Nomad didn't answer in time, so the app wasn't restarted. Try again in a moment.",
					"git access":    "Nomad didn't answer in time, STALLED",
				}
			case unreachable:
				want = map[string]string{
					"add a server":  unreachable,
					"remove server": "Nomad can't be reached right now, so caravana can't tell whether fsn-1 is running. Try again in a moment.",
					"restart":       "Nomad couldn't be reached, so the app wasn't restarted. Try again in a moment.",
					"git access":    "caravana couldn't reach Nomad's variables, where the key or token is kept, so nothing was changed.",
				}
			default:
				for where, got := range words {
					if !strings.HasPrefix(got, "Nomad answered with an error, so ") {
						t.Errorf("%s = %q", where, got)
					}
					wantNoWrappers(t, got)
				}
			}
			for where, w := range want {
				if words[where] != w {
					t.Errorf("%s = %q, want %q", where, words[where], w)
				}
			}
		})
	}
}

// saveZoneToken is the error of a write to the Nomad at address.
func saveZoneToken(t *testing.T, ctx context.Context, address string) error {
	t.Helper()
	client, err := deploy.NewNomadClient(address, "")
	if err != nil {
		t.Fatal(err)
	}
	return deploy.New(client, &registry.Client{}, nomadjob.Settings{}).SaveDNSZoneToken(ctx, "example.com", writeSentinel)
}
