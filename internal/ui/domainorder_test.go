package ui

import (
	"context"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Task 42f9: a domain waiting for a certificate its issuer refused, said where the owner looks, and Try again.

const orderSentinel = "s3cret-sentinel-42f9-challenge-token"

// orderRows has one app, shop, whose domains wait for a certificate in each way an order can stand:
// refused (r1 to r4: three banners and one beyond them), rate limited, ordering after Try again,
// ordering by Caravana, and waiting with nothing known.
func orderRows(t *testing.T) *consoleEnv {
	t.Helper()
	e := newConsoleEnv(t)
	hosts := []string{"r1.example.com", "r2.example.com", "r3.example.com", "r4.example.com", "limited.example.com",
		"owner.example.com", "auto.example.com", "plain.example.com"}
	e.seed(t, domainsApp("shop", hosts...), seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1})
	ctx := context.Background()
	now := e.Clock.Now().UTC()
	here := []string{"203.0.113.1"}
	for _, h := range hosts {
		e.seedCheck(t, checkSeed{host: h, app: "shop", dns: edge.DNSOK, seen: here, expected: here, cert: edge.CertPending, issuer: edge.TraefikOwn})
	}
	refuse := func(host string, p store.ACMEError) {
		t.Helper()
		if err := e.Store.SetDomainACMEError(ctx, host, &p); err != nil {
			t.Fatal(err)
		}
	}
	for _, h := range hosts[:4] {
		refuse(h, store.ACMEError{Type: "connection", Status: 400, Address: "203.0.113.7", At: now.Add(-10 * time.Minute)})
	}
	until := now.Add(40 * time.Minute)
	refuse("limited.example.com", store.ACMEError{Type: "rateLimited", Status: 429, At: now.Add(-10 * time.Minute), RetryAfter: &until})
	for host, by := range map[string]string{"owner.example.com": store.OrderedByOwner, "auto.example.com": store.OrderedByCaravana} {
		if err := e.Store.SetDomainOrdered(ctx, []string{host}, now.Add(-time.Minute), by); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func TestDomainsSayWhyTheCertificateIsRefused(t *testing.T) {
	e := orderRows(t)
	body := e.pageOf(t, "/domains")
	page := text(body)

	// The count line, the banners (three) and "and N more".
	for _, want := range []string{"8 domains · 5 need you · 3 getting a certificate",
		"has no certificate: Let's Encrypt refused it at",
		"It couldn't connect to 203.0.113.7, the address DNS gave it. Check that DNS points here and that nothing in front of the host redirects /.well-known/acme-challenge/, then Try again.",
		"and 2 more"} {
		if !strings.Contains(page, want) {
			t.Errorf("/domains lacks %q:\n%s", want, page)
		}
	}
	if n := strings.Count(body, `class="cv-panel cv-dmbanner"`); n != 3 {
		t.Errorf("%d banners, want %d", n, 3)
	}
	// Try again stands where the banner's Check again was, and is a post to the row's order.
	banners := regexp.MustCompile(`(?s)<div class="cv-panel cv-dmbanner">.*?</form>\s*</div>`).FindAllString(body, -1)
	var banner string
	var beyond []string // the refused rows with no banner
	for _, h := range []string{"r1", "r2", "r3", "r4"} {
		found := false
		for _, b := range banners {
			if strings.Contains(b, h+".example.com has no certificate") || strings.Contains(text(b), h+".example.com has no certificate") {
				found = true
				if h == "r1" || banner == "" {
					banner = b
				}
			}
		}
		if !found {
			beyond = append(beyond, h)
		}
	}
	if len(beyond) == 0 {
		t.Fatal("every refused row has a banner")
	}
	host := strings.TrimPrefix(regexp.MustCompile(`/domains/([a-z0-9]+)\.example\.com/order`).FindString(banner), "/domains/")
	host = strings.TrimSuffix(host, "/order")
	if !strings.Contains(banner, `<form method="post" action="/domains/`+host+`/order" class="cv-dmcheckform"><button type="submit" class="cv-btn cv-btn-secondary cv-btn-sm">Try again</button></form>`) ||
		strings.Contains(banner, "Check again") || !strings.Contains(banner, "cv-mark-failed") {
		t.Errorf("the first banner:\n%s", banner)
	}

	// The row: the cell, the pill, and under a banner the detail says it once.
	r1 := dmRowOf(body, host)
	for _, want := range []string{"certificate refused", "refused ", "Try again", "Check again"} {
		if !strings.Contains(text(r1), want) {
			t.Errorf("%s's row lacks %q:\n%s", host, want, text(r1))
		}
	}
	if strings.Contains(text(r1), "the address DNS gave it") {
		t.Errorf("%s's detail repeats its banner:\n%s", host, text(r1))
	}
	if strings.Contains(r1, `cv-dmcert-warn`) || !strings.Contains(r1, `cv-dmcert" data-label="Certificate"`) || !strings.Contains(r1, `<span class="cv-mark cv-mark-failed"`) {
		t.Errorf("%s's cell and pill aren't drawn as a problem:\n%s", host, r1)
	}
	if strings.Count(r1, `action="/domains/`+host+`/order"`) != 1 {
		t.Errorf("%s's row has no Try again of its own:\n%s", host, r1)
	}
	// Beyond the banners the detail has the sentence, the reason and what to check.
	r4 := text(dmRowOf(body, beyond[0]+".example.com"))
	for _, want := range []string{"Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address DNS gave it. Check that DNS points here and that nothing in front of the host redirects /.well-known/acme-challenge/, then Try again.", "refused ", "Try again"} {
		if !strings.Contains(r4, want) {
			t.Errorf("%s's row lacks %q:\n%s", beyond[0], want, r4)
		}
	}

	// A rate limit says when, and offers no button until then.
	limited := dmRowOf(body, "limited.example.com")
	lt := text(limited)
	for _, want := range []string{"rate limited until ", "certificate refused", "refused "} {
		if !strings.Contains(lt, want) {
			t.Errorf("limited's row lacks %q:\n%s", want, lt)
		}
	}
	if !strings.Contains(text(body), "Too many failed checks for this domain: it allows 5 an hour. Try again after ") {
		t.Errorf("the rate limit's banner:\n%s", page)
	}
	if strings.Contains(body, `action="/domains/limited.example.com/order"`) {
		t.Error("a rate limited domain offers Try again")
	}

	// A new order says since when and by what, and offers no second button.
	owner, auto := text(dmRowOf(body, "owner.example.com")), text(dmRowOf(body, "auto.example.com"))
	for host, row := range map[string]string{"owner": owner, "auto": auto} {
		for _, want := range []string{"ordering again since ", "Ordering it again since ", ". The row changes when the certificate arrives."} {
			if !strings.Contains(row, want) {
				t.Errorf("%s's row lacks %q:\n%s", host, want, row)
			}
		}
	}
	if !strings.Contains(owner, ", after Try again.") || !strings.Contains(auto, ", since DNS began to point here.") {
		t.Errorf("who ordered:\nowner: %s\nauto: %s", owner, auto)
	}
	for _, h := range []string{"owner", "auto"} {
		if strings.Contains(body, `action="/domains/`+h+`.example.com/order"`) {
			t.Errorf("%s is ordering and still offers Try again", h)
		}
	}
	if strings.Contains(owner, "certificate refused") {
		t.Error("an ordering row is drawn as refused")
	}

	// Waiting with nothing known: today's sentence and link, and Try again too.
	plain := dmRowOf(body, "plain.example.com")
	for _, want := range []string{"getting certificate", "waiting for Let's Encrypt", "Waiting for Let's Encrypt. DNS points here; the certificate usually arrives within a minute.", "Try again"} {
		if !strings.Contains(text(plain), want) {
			t.Errorf("plain's row lacks %q:\n%s", want, text(plain))
		}
	}
	if strings.Contains(text(plain), "refused") {
		t.Errorf("plain's row says refused:\n%s", text(plain))
	}

	// The app's page draws the same rows and Try again comes back to it.
	appPage := e.pageOf(t, "/apps/shop/domains")
	if !strings.Contains(appPage, `<form method="post" action="/domains/plain.example.com/order" class="cv-dmcheckform"><input type="hidden" name="app" value="shop">`) {
		t.Errorf("the app's page has no Try again that comes back to it:\n%s", text(appPage))
	}
}

// Another issuer is named in the cell, the banner and the sentence; a CAA refusal and a refused name say
// what to do, or that nothing helps.
func TestRefusalWordsByReason(t *testing.T) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	order := func(typ string) service.DomainOrder {
		return service.DomainOrder{LastError: &store.ACMEError{Type: typ, At: now.Add(-time.Hour)}}
	}
	if got := refusalSentence(now, "ZeroSSL", order("caa")).String(); got != "ZeroSSL refused: the domain's CAA record doesn't allow this issuer." {
		t.Errorf("sentence = %q", got)
	}
	for typ, want := range map[string]string{
		"caa":                "The domain's CAA record doesn't allow this issuer. Change the CAA record to allow it, then Try again.",
		"rejectedIdentifier": "It won't issue a certificate for this name.",
		"serverInternal":     "It had an error on its side. Try again in a few minutes.",
		"dns":                "It couldn't look up the domain's DNS record. Check that DNS points here",
		"tls":                "The connection for its check failed in TLS: something redirects http to https before Traefik. Check that DNS points here",
	} {
		if got := refusalAdvice(now, order(typ)).String(); !strings.HasPrefix(got, want) {
			t.Errorf("%s: advice = %q, want it to start %q", typ, got, want)
		}
	}
	if got := refusalAdvice(now, order("rejectedIdentifier")).String(); strings.Contains(got, "Try again") {
		t.Errorf("a name the issuer won't certify is told to try again: %q", got)
	}
	limited := service.DomainOrder{LastError: &store.ACMEError{Type: "rateLimited", At: now.Add(-10 * time.Minute)}}
	if got := refusalSentence(now, "", limited).String(); got != "Let's Encrypt refused: too many failed checks for this domain: it allows 5 an hour; try again after 14:50 UTC." {
		t.Errorf("limited sentence = %q", got)
	}
	cell, ok := orderCellOf(now, "ZeroSSL", order("connection"))
	if !ok || cell.Text != "refused " || cell.Warn || cell.Clock == nil || cell.Clock.Text != "13:00 UTC" {
		t.Errorf("cell = %+v", cell)
	}
	// A limit that ended is an ordinary refusal that can be tried again.
	over := service.DomainOrder{LastError: &store.ACMEError{Type: "rateLimited", At: now.Add(-3 * time.Hour)}}
	if cell, _ := orderCellOf(now, "", over); cell.Text != "refused " {
		t.Errorf("cell of an ended limit = %q", cell.Text)
	}
	if form := orderFormFor(now, service.DomainView{Host: "a.example.com", Order: over}, domainCheckForm{}); form == nil {
		t.Error("an ended limit offers no Try again")
	}
}

// Try again: a person who deploys the app orders it again and comes back to the row; a person who may
// only look has no button, and the post is refused.
func TestTryAgainPost(t *testing.T) {
	e := newConsoleEnv(t)
	e.seed(t, domainsApp("shop", "wait.example.com", "away.example.com", "down.example.com"),
		seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1})
	e.seed(t, domainsApp("idle", "idle.example.com"))
	ctx := context.Background()
	e.Svc.SetPublicURL("https://console.example.com")
	resolver := edgetest.FakeResolver{Hosts: map[string][]string{
		"console.example.com": {"203.0.113.1"}, "wait.example.com": {"203.0.113.1"}, "away.example.com": {"198.51.100.9"}, "down.example.com": {"203.0.113.1"}}}
	e.Svc.SetEdge(resolver, &edgetest.FakeDialer{Default: []*x509.Certificate{edgetest.TraefikDefault(t)}})
	e.Svc.SetCertResolver("letsencrypt")
	here := []string{"203.0.113.1"}
	for _, h := range []string{"wait.example.com", "down.example.com"} {
		e.seedCheck(t, checkSeed{host: h, app: "shop", dns: edge.DNSOK, seen: here, expected: here, cert: edge.CertPending, issuer: edge.TraefikOwn})
	}
	e.seedCheck(t, checkSeed{host: "away.example.com", app: "shop", dns: edge.DNSElsewhere, seen: []string{"198.51.100.9"}, expected: here, cert: edge.CertPending, issuer: edge.TraefikOwn})
	refuse := store.ACMEError{Type: "connection", Status: 400, Address: "203.0.113.7", At: e.Clock.Now().UTC().Add(-time.Hour)}
	if err := e.Store.SetDomainACMEError(ctx, "wait.example.com", &refuse); err != nil {
		t.Fatal(err)
	}

	// A person who may only look sees no button, and the post is refused.
	view := e.memberAs(t, "viewer@example.com", service.RoleView)
	if _, body := e.do(t, request{path: "/domains", cookies: []*http.Cookie{view}}); strings.Contains(body, "/order") || !strings.Contains(text(body), "certificate refused") {
		t.Errorf("a viewer's page:\n%s", text(body))
	}
	if resp, _ := e.post(t, view, "/domains/wait.example.com/order", url.Values{}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a viewer's Try again = %d, want 403", resp.StatusCode)
	}

	// The refusals are drawn at the row, with their status.
	for _, tc := range []struct {
		host   string
		form   url.Values
		status int
		want   string
	}{
		{"away.example.com", nil, http.StatusConflict, "away.example.com's DNS doesn't point here yet, so an order would fail again. Caravana orders the certificate on its own once it does."},
		{"idle.example.com", nil, http.StatusConflict, "idle.example.com isn't served: deploy or start its app first."},
		{"nobody.example.com", nil, http.StatusNotFound, "No app has that domain."},
	} {
		resp, body := e.postForm(t, "/domains/"+tc.host+"/order", url.Values{})
		if resp.StatusCode != tc.status || !strings.Contains(text(body), tc.want) {
			t.Errorf("Try again of %s = %d, want %d with %q:\n%s", tc.host, resp.StatusCode, tc.status, tc.want, text(body))
		}
	}
	// From the app's page the refusal is drawn there.
	resp, body := e.postForm(t, "/domains/away.example.com/order", url.Values{"app": {"shop"}})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(text(body), "away.example.com's DNS doesn't point here yet") || !strings.Contains(body, `href="/apps/shop/domains"`) {
		t.Errorf("from the app's page = %d:\n%s", resp.StatusCode, text(body))
	}

	// No issuer: nothing to ask.
	e.Svc.SetCertResolver("")
	if resp, body := e.postForm(t, "/domains/wait.example.com/order", url.Values{}); resp.StatusCode != http.StatusConflict || !strings.Contains(text(body), "no certificate issuer") {
		t.Errorf("no issuer = %d:\n%s", resp.StatusCode, text(body))
	}
	e.Svc.SetCertResolver("letsencrypt")

	// A person who deploys the app can: the answer is the row, open, and it now says an order is on its way.
	deployer := e.memberAs(t, "deployer@example.com", service.RoleDeploy)
	resp, _ = e.post(t, deployer, "/domains/wait.example.com/order", url.Values{})
	if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/domains?open=wait.example.com#domain-wait.example.com" {
		t.Fatalf("Try again = %d to %q", resp.StatusCode, location(t, resp))
	}
	row := text(dmRowOf(e.pageOf(t, "/domains?open=wait.example.com"), "wait.example.com"))
	if !strings.Contains(row, "ordering again since") || !strings.Contains(row, "Ordering it again since") || !strings.Contains(row, ", after Try again.") || strings.Contains(row, "Try again ") {
		t.Errorf("after Try again:\n%s", row)
	}
	// Pressed again at once: the same order, drawn as before.
	resp, _ = e.postForm(t, "/domains/wait.example.com/order", url.Values{"app": {"shop"}})
	if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps/shop/domains?open=wait.example.com#domain-wait.example.com" {
		t.Errorf("the second press = %d to %q", resp.StatusCode, location(t, resp))
	}
}

// memberAs is memberCookie for any address, so a test can have two people.
func (e *consoleEnv) memberAs(t *testing.T, email string, role service.Role) *http.Cookie {
	t.Helper()
	ctx := context.Background()
	inv, err := e.Svc.InvitePerson(ctx, service.PersonInput{Email: email, OrgRole: service.OrgMember,
		Projects: []service.ProjectRole{{Project: app.DefaultProject, Role: role}}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.Svc.AcceptInvite(ctx, inv.Token, "a long enough password 1", "203.0.113.5")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.Auth.StartSessionFor(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "caravana_session", Value: sess.Value}
}

// The Add panel says when the certificate is ordered: after the add when DNS is here, once DNS points here when it isn't.
func TestAddPanelCertificateLine(t *testing.T) {
	e := addEnv(t)
	form := addFormOf(t, e.pageOf(t, "/domains"))
	// Without a certificate resolver nothing is ordered, so nothing is promised.
	panel, _ := e.checkNow(t, form, url.Values{"host": {"away.example.com"}, "app": {"whoami"}})
	if got := text(panel); !strings.Contains(got, "issued after you add it") || strings.Contains(got, "ordered once DNS points here") {
		t.Errorf("without a resolver, the check says:\n%s", got)
	}
	e.Svc.SetCertResolver("letsencrypt")
	for host, want := range map[string]string{
		"here.example.com":    "not yet: HTTPS certificate issued after you add it",
		"away.example.com":    "not yet: HTTPS certificate ordered once DNS points here: Caravana asks again when it sees the record",
		"nothing.example.com": "not yet: HTTPS certificate ordered once DNS points here: Caravana asks again when it sees the record",
	} {
		panel, _ := e.checkNow(t, form, url.Values{"host": {host}, "app": {"whoami"}})
		if !strings.Contains(text(panel), want) {
			t.Errorf("%s: the check lacks %q:\n%s", host, want, text(panel))
		}
	}
}

// A DNS problem says the certificate is ordered again on its own once DNS points here.
func TestDNSProblemsSayWhatHappensNext(t *testing.T) {
	e := statesEnv(t)
	body := e.pageOf(t, "/domains")
	for _, host := range []string{"elsewhere.example.com", "none.example.com"} {
		if got := text(dmRowOf(body, host)); strings.Contains(got, "Once DNS points here") {
			t.Errorf("%s without a certificate resolver promises an order:\n%s", host, got)
		}
	}
	e.Svc.SetCertResolver("letsencrypt")
	body = e.pageOf(t, "/domains")
	for _, host := range []string{"elsewhere.example.com", "none.example.com"} {
		if got := text(dmRowOf(body, host)); !strings.Contains(got, "Once DNS points here, Caravana asks Let's Encrypt for the certificate again.") {
			t.Errorf("%s's detail:\n%s", host, got)
		}
	}
}

// What Traefik logged for a failed order is read by the service and never reaches a page: not the
// challenge's address, not the issuer's text, only the words Caravana wrote.
func TestNothingOfTheIssuersTextIsDrawn(t *testing.T) {
	e := newConsoleEnv(t)
	e.seed(t, domainsApp("shop", "wait.example.com"), seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1})
	e.Svc.SetPublicURL("https://console.example.com")
	e.Svc.SetEdge(edgetest.FakeResolver{Hosts: map[string][]string{"console.example.com": {"203.0.113.1"}, "wait.example.com": {"203.0.113.1"}}},
		&edgetest.FakeDialer{Default: []*x509.Certificate{edgetest.TraefikDefault(t)}})
	e.Svc.SetCertResolver("letsencrypt")
	e.Svc.SetACME("production", "ops@example.com")
	now := time.Now().UTC()
	const alloc = "7a7a7a7a-0000-4000-8000-0000000000aa"
	e.Nomad.SetTraefikJob("traefik:v3.7.13", "--accesslog=true")
	e.Nomad.SetCopies("traefik", api.AllocationListStub{ID: alloc, TaskGroup: "traefik", JobVersion: 3, ClientStatus: "running",
		CreateTime: now.Add(-time.Hour).UnixNano(), TaskStates: map[string]*api.TaskState{"traefik": {StartedAt: now.Add(-time.Hour)}}})
	e.Nomad.AddLogFile(alloc, "stderr", 0, []string{fmt.Sprintf(
		`%s ERR Unable to obtain ACME certificate for domains error="unable to generate a certificate for the domains [wait.example.com]: resolver: one or more domains had a problem: [wait.example.com: invalid authorization: acme: error: 400 :: urn:ietf:params:acme:error:connection :: 203.0.113.7: Timeout during connect (likely firewall problem) %s]" domains=["wait.example.com"] providerName=letsencrypt.acme routerName=shop@nomad`,
		now.Add(-5*time.Minute).Format(time.RFC3339), orderSentinel)}, now)

	if _, err := e.Svc.CheckDomain(context.Background(), "wait.example.com", ""); err != nil {
		t.Fatal(err)
	}
	page := e.pageOf(t, "/domains")
	if !strings.Contains(text(page), "Let's Encrypt refused it at") {
		t.Fatalf("the refusal wasn't read from Traefik's log:\n%s", text(page))
	}
	searched := []string{"/domains", "/parts/domains", "/apps/shop/domains", "/parts/domains?app=shop&page=app", "/apps"}
	for _, path := range searched {
		_, body := e.get(t, path)
		if strings.Contains(body, orderSentinel) || strings.Contains(body, "Timeout during connect") || strings.Contains(body, "firewall") {
			t.Errorf("%s holds the issuer's text", path)
		}
	}
	if logs := e.Logs.String(); strings.Contains(logs, orderSentinel) {
		t.Error("the log holds the issuer's text")
	}
	home := text(e.pageOf(t, "/apps"))
	if !strings.Contains(home, "wait.example.com has no certificate: Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address DNS gave it.") {
		t.Errorf("the needs-you list:\n%s", home)
	}
}

// The needs-you list on the Apps home names a refused certificate: the check state the watcher writes
// (cert_pending, DNS pointing here) with the issuer's refusal read from Traefik's log.
func TestNeedsYouNamesARefusedCertificate(t *testing.T) {
	e := newConsoleEnv(t)
	e.Svc.SetACME("production", "ops@example.com")
	e.seed(t, domainsApp("shop", "r1.example.com"), seedDeploy{ID: "d1", Trigger: app.TriggerManual, Status: store.StatusHealthy, Version: 1})
	here := []string{"203.0.113.1"}
	e.seedCheck(t, checkSeed{host: "r1.example.com", app: "shop", dns: edge.DNSOK, seen: here, expected: here, cert: edge.CertPending, issuer: edge.TraefikOwn})
	ctx := context.Background()
	rec, err := e.Store.GetDomainCheck(ctx, "r1.example.com")
	if err != nil {
		t.Fatal(err)
	}
	rec.State = string(edge.StateCertPending)
	if err := e.Store.UpsertDomainCheck(ctx, rec); err != nil {
		t.Fatal(err)
	}
	refused := store.ACMEError{Type: "connection", Status: 400, Address: "203.0.113.7", At: e.Clock.Now().UTC().Add(-10 * time.Minute)}
	if err := e.Store.SetDomainACMEError(ctx, "r1.example.com", &refused); err != nil {
		t.Fatal(err)
	}

	body := e.pageOf(t, "/apps")
	row := regexp.MustCompile(`(?s)shop: .*?Open domain`).FindString(text(body))
	t.Logf("the needs-you row: %s", row)
	for _, want := range []string{"shop: r1.example.com has no certificate: Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address DNS gave it.", "Open domain"} {
		if !strings.Contains(text(body), want) {
			t.Errorf("the Apps home lacks %q:\n%s", want, text(body))
		}
	}
	if !strings.Contains(body, `href="/domains?open=r1.example.com#domain-r1.example.com"`) {
		t.Errorf("Open domain doesn't lead to the row:\n%s", body)
	}
	if !strings.Contains(text(body), "has a domain with no certificate") && !strings.Contains(text(body), "needs you") {
		t.Errorf("no group words on the home:\n%s", text(body))
	}
}
