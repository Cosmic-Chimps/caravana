package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
	"github.com/cosmic-chimps/caravana/internal/store"
)

const sentinelOrder = "s3cret-sentinel-42f9-challenge-token"

func timeAt(t time.Time) *time.Time { return &t }

func TestAutoOrderDue(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { return timeAt(now.Add(-d)) }
	failed := func(at time.Time) *store.ACMEError { return &store.ACMEError{Type: "connection", At: at} }
	tests := []struct {
		name string
		in   orderInput
		want bool
	}{
		{"DNS just began to point here", orderInput{Pending: true, Here: true, Transition: true}, true},
		{"not waiting for a certificate", orderInput{Pending: false, Here: true, Transition: true}, false},
		{"DNS isn't here", orderInput{Pending: true, Here: false, Transition: true}, false},
		{"here all along and nothing was refused", orderInput{Pending: true, Here: true}, false},
		{"a refusal older than DNS pointing here", orderInput{Pending: true, Here: true, HereSince: ago(10 * time.Minute),
			Order: DomainOrder{LastError: failed(now.Add(-time.Hour))}}, true},
		{"a refusal newer than DNS pointing here", orderInput{Pending: true, Here: true, HereSince: ago(time.Hour),
			Order: DomainOrder{LastError: failed(now.Add(-10 * time.Minute))}}, false},
		{"ordered after the refusal an hour ago and DNS was here since", orderInput{Pending: true, Here: true, HereSince: ago(time.Hour),
			Order: DomainOrder{LastError: failed(now.Add(-3 * time.Hour)), OrderedAt: ago(90 * time.Minute), OrderedBy: "owner"}}, false},
		{"someone ordered in the last hour", orderInput{Pending: true, Here: true, Transition: true,
			Order: DomainOrder{OrderedAt: ago(30 * time.Minute), OrderedBy: "owner"}}, false},
		{"an order after the refusal, DNS here before it", orderInput{Pending: true, Here: true, HereSince: ago(3 * time.Hour),
			Order: DomainOrder{LastError: failed(now.Add(-2 * time.Hour)), OrderedAt: ago(90 * time.Minute)}}, false},
		{"rate limited", orderInput{Pending: true, Here: true, Transition: true,
			Order: DomainOrder{LastError: &store.ACMEError{Type: "rateLimited", At: now.Add(-10 * time.Minute)}}}, false},
		{"rate limit over", orderInput{Pending: true, Here: true, Transition: true,
			Order: DomainOrder{LastError: &store.ACMEError{Type: "rateLimited", At: now.Add(-2 * time.Hour)}}}, true},
		{"rate limit with the CA's time still ahead", orderInput{Pending: true, Here: true, Transition: true,
			Order: DomainOrder{LastError: &store.ACMEError{Type: "rateLimited", At: now.Add(-2 * time.Hour), RetryAfter: timeAt(now.Add(time.Hour))}}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.Now = now
			if got := autoOrderDue(tt.in); got != tt.want {
				t.Errorf("autoOrderDue = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDomainOrderStates(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	e := &store.ACMEError{Type: "connection", Status: 400, Address: "203.0.113.7", At: at}
	if o := (DomainOrder{}); o.Refused() || o.Ordering() {
		t.Error("an empty order is neither refused nor ordering")
	}
	if o := (DomainOrder{LastError: e}); !o.Refused() || o.Ordering() {
		t.Errorf("an error alone: refused %v ordering %v", o.Refused(), o.Ordering())
	}
	if o := (DomainOrder{LastError: e, OrderedAt: timeAt(at.Add(time.Minute))}); o.Refused() || !o.Ordering() {
		t.Errorf("an order after the error: refused %v ordering %v", o.Refused(), o.Ordering())
	}
	if o := (DomainOrder{OrderedAt: timeAt(at)}); o.Refused() || !o.Ordering() {
		t.Errorf("an order and no error: refused %v ordering %v", o.Refused(), o.Ordering())
	}
	o := DomainOrder{LastError: e}
	if got, want := o.Refusal("Let's Encrypt"), "Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address DNS gave it."; got != want {
		t.Errorf("Refusal = %q, want %q", got, want)
	}
	limited := DomainOrder{LastError: &store.ACMEError{Type: "rateLimited", At: at}}
	if got := limited.LimitedUntil(); !got.Equal(at.Add(time.Hour)) {
		t.Errorf("LimitedUntil without a CA time = %v", got)
	}
	if got := limited.Refusal(""); !strings.HasPrefix(got, "The certificate authority refused: too many failed checks") || !strings.Contains(got, "try again after 13:00 UTC") {
		t.Errorf("Refusal = %q", got)
	}
}

func TestHereSince(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	earlier := now.Add(-2 * time.Hour)
	here := edge.DNS{Status: edge.DNSOK}
	away := edge.DNS{Status: edge.DNSElsewhere, Seen: parseAddrs([]string{"198.51.100.9"}), Expected: parseAddrs([]string{"203.0.113.1"})}
	prevHere := &store.DomainCheckRecord{DNSStatus: edge.DNSOK, CheckedAt: earlier.Add(time.Hour), DNSHereSince: &earlier}
	prevHereOld := &store.DomainCheckRecord{DNSStatus: edge.DNSOK, CheckedAt: earlier} // a row from before the column
	prevAway := &store.DomainCheckRecord{DNSStatus: edge.DNSElsewhere, DNSSeen: []string{"198.51.100.9"}, DNSExpected: []string{"203.0.113.1"}, DNSHereSince: nil}
	for _, tt := range []struct {
		name string
		prev *store.DomainCheckRecord
		dns  edge.DNS
		want *time.Time
	}{
		{"never checked, here", nil, here, &now},
		{"kept while it stays", prevHere, here, &earlier},
		{"an old row is dated by its check", prevHereOld, here, &earlier},
		{"starts now", prevAway, here, &now},
		{"not here", prevHere, away, nil},
	} {
		got := hereSince(tt.prev, tt.dns, now)
		if (got == nil) != (tt.want == nil) || (got != nil && !got.Equal(*tt.want)) {
			t.Errorf("%s: hereSince = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// orderEnv is a served shop.example.com that Traefik gives its own certificate (a resolver is set),
// with a running Traefik allocation whose stderr will hold the failed orders.
func orderEnv(t *testing.T, resolver edgetest.FakeResolver) (*env, *lockedBuffer, *edgetest.FakeDialer) {
	t.Helper()
	dialer := edgeOf(t) // Traefik's own certificate for every host
	e := newEnv(t)
	logs := &lockedBuffer{}
	e.svc = startServiceLogging(t, e.store, e.svc.deployer, e.secrets, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	e.svc.clock.(*fakeClock).Set(time.Now().UTC())
	e.svc.SetPublicURL("https://console.example.com")
	if resolver.Hosts == nil {
		resolver.Hosts = map[string][]string{}
	}
	resolver.Hosts["console.example.com"] = []string{hostV4.String()}
	e.svc.SetEdge(resolver, dialer)
	e.svc.SetEdgeAddress("127.0.0.1:8443")
	e.svc.SetCertResolver("letsencrypt")
	e.svc.SetACME("production", "ops@example.com")
	seedDomainApp(t, e, domainApp("shop", app.Domain{Host: "shop.example.com"}), true)

	e.nomad.SetTraefikJob("traefik:v3.7.13", "--accesslog=true")
	now := time.Now()
	stub := copyStub(copyTraefik, "traefik", "running", now.Add(-time.Hour))
	stub.CreateTime = now.Add(-time.Hour).UnixNano()
	e.nomad.SetCopies("traefik", stub)
	return e, logs, dialer
}

// failureLine is one line of Traefik's log (the real shape of lego v5.4.1), a failed order for host. The
// challenge token in the URL is the sentinel.
func failureLine(at time.Time, host, problem string) string {
	return fmt.Sprintf(`%s ERR Unable to obtain ACME certificate for domains error="unable to generate a certificate for the domains [%s]: resolver: one or more domains had a problem: [%s: invalid authorization: acme: error: 400 :: urn:ietf:params:acme:error:%s :: Get \"http://%s:80/.well-known/acme-challenge/%s\": context deadline exceeded]" domains=[%q] providerName=letsencrypt.acme routerName=shop@nomad`,
		at.UTC().Format(time.RFC3339), host, host, problem, host, sentinelOrder, host)
}

func writeFailure(e *env, at time.Time, host, problem string) {
	e.nomad.AddLogFile(copyTraefik, "stderr", 0, []string{
		`2026-12-01T10:00:00Z INF Configuration loaded from file: /secrets/traefik.yml`,
		failureLine(at, host, problem),
	}, time.Now())
}

// The watcher reads why the order failed from Traefik's log and keeps the problem type alone; when DNS
// starts pointing here it orders again once, and not again within the hour; a certificate that arrives
// clears it all. Nothing of the CA's text is kept anywhere.
func TestDomainWatchReadsFailuresAndOrdersAgain(t *testing.T) {
	ctx := context.Background()
	resolver := edgetest.FakeResolver{Hosts: map[string][]string{"shop.example.com": {"198.51.100.9"}}}
	e, logs, _ := orderEnv(t, resolver)
	writeFailure(e, time.Now().Add(-10*time.Minute), "shop.example.com", "connection")

	// DNS still points at the old server: the failure is read and nothing is ordered.
	if err := e.svc.checkDomainTargets(ctx, DomainFilter{}, true); err != nil {
		t.Fatal(err)
	}
	row, err := e.store.GetDomainCheck(ctx, "shop.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if row.ACMEError == nil || row.ACMEError.Type != "connection" || row.ACMEError.Status != 400 || row.OrderedAt != nil {
		t.Fatalf("after the first pass: %+v (error %+v)", row, row.ACMEError)
	}
	if v := e.nomad.Variable(deploy.TraefikVariablePath); v != nil {
		t.Errorf("ordered while DNS pointed elsewhere: %v", v)
	}
	view, err := e.svc.Domain(ctx, "shop.example.com")
	if err != nil || !view.Order.Refused() || view.Order.Ordering() {
		t.Fatalf("the view's order = %+v, %v", view.Order, err)
	}

	// DNS moves here: one order for the host.
	resolver.Hosts["shop.example.com"] = []string{hostV4.String()}
	e.svc.SetEdge(resolver, nil)
	e.svc.clock.(*fakeClock).Advance(time.Minute)
	if err := e.svc.checkDomainTargets(ctx, DomainFilter{}, true); err != nil {
		t.Fatal(err)
	}
	row, _ = e.store.GetDomainCheck(ctx, "shop.example.com")
	if row.OrderedBy != store.OrderedByCaravana || row.OrderedAt == nil {
		t.Fatalf("the order wasn't recorded: %+v", row)
	}
	first := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]
	if !strings.HasPrefix(first, "order:$2") {
		t.Fatalf("variable = %v", e.nomad.Variable(deploy.TraefikVariablePath))
	}
	view, _ = e.svc.Domain(ctx, "shop.example.com")
	if view.Order.Refused() || !view.Order.Ordering() || view.Order.OrderedBy != "caravana" {
		t.Errorf("the view's order = %+v", view.Order)
	}

	// A pass a minute later orders nothing more.
	e.svc.clock.(*fakeClock).Advance(time.Minute)
	if err := e.svc.checkDomainTargets(ctx, DomainFilter{}, true); err != nil {
		t.Fatal(err)
	}
	if again := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]; again != first {
		t.Error("a second order within the hour")
	}

	// The certificate arrives: the error and the order are forgotten.
	dialer2 := edgeOf(t, "shop.example.com")
	e.svc.SetEdge(resolver, dialer2)
	if err := e.svc.checkDomainTargets(ctx, DomainFilter{}, true); err != nil {
		t.Fatal(err)
	}
	row, _ = e.store.GetDomainCheck(ctx, "shop.example.com")
	if row.ACMEError != nil || row.OrderedAt != nil || row.OrderedBy != "" {
		t.Errorf("after the certificate: %+v", row)
	}
	view, _ = e.svc.Domain(ctx, "shop.example.com")
	if view.Order != (DomainOrder{}) {
		t.Errorf("the view still has an order: %+v", view.Order)
	}

	// Nothing of the CA's text anywhere.
	search := func(where, text string) {
		if strings.Contains(text, sentinelOrder) || strings.Contains(text, "acme-challenge") {
			t.Errorf("%s holds the CA's text", where)
		}
	}
	search("the log", logs.String())
	for _, name := range []string{"caravana.db", "caravana.db-wal"} {
		if raw, err := os.ReadFile(filepath.Join(e.dir, name)); err == nil {
			search(name, string(raw))
		}
	}
	for _, row := range storeRows(t, e.dir) {
		search("a stored row", row)
	}
	search("the variable", fmt.Sprint(e.nomad.Variable(deploy.TraefikVariablePath)))
	att, err := e.svc.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	search("attention", fmt.Sprintf("%+v", att))
}

// A host waiting for its certificate whose issuer refused it and whose DNS points here is a needs-you
// item with the issuer's name and the reason; Try again clears the item until a new refusal.
func TestCertRefusedAttentionAndTryAgain(t *testing.T) {
	ctx := context.Background()
	resolver := edgetest.FakeResolver{Hosts: map[string][]string{"shop.example.com": {hostV4.String()}}}
	e, _, _ := orderEnv(t, resolver)
	// The failure is logged a moment after the first check saw DNS pointing here (a CA that
	// resolved the old address): nothing makes Caravana order again, so the owner is told.
	writeFailure(e, time.Now().Add(30*time.Second), "shop.example.com", "connection")

	// DNS was here from the first check: the log is read, and nothing orders.
	if err := e.svc.checkDomainTargets(ctx, DomainFilter{}, true); err != nil {
		t.Fatal(err)
	}
	att, err := e.svc.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var item *AttentionItem
	for i := range att.Items {
		if att.Items[i].Kind == AttentionDomainCertRefused {
			item = &att.Items[i]
		}
	}
	if item == nil {
		row, _ := e.store.GetDomainCheck(ctx, "shop.example.com")
		t.Fatalf("no domain_cert_refused item: %+v; row %+v (error %+v)", att.Items, row, row.ACMEError)
	}
	if item.Domain != "shop.example.com" || item.ACME.Type != "connection" ||
		!strings.HasPrefix(item.Detail, "shop.example.com has no certificate: Let's Encrypt couldn't connect to ") {
		t.Errorf("item = %+v", item)
	}
	if got := plainText(ProblemParts(*item, func(s string) string { return s })); !strings.Contains(got, "has no certificate: Let's Encrypt couldn't connect") {
		t.Errorf("sentence = %q", got)
	}

	// Try again (a minute later, by the clock): an order is made, the item goes.
	e.svc.clock.(*fakeClock).Advance(time.Minute)
	view, err := e.svc.OrderCertificate(ctx, "shop.example.com")
	if err != nil {
		t.Fatalf("OrderCertificate = %v", err)
	}
	if view.Order.OrderedBy != "owner" || view.Order.Refused() {
		t.Errorf("order = %+v", view.Order)
	}
	first := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]
	att, _ = e.svc.Attention(ctx)
	for _, it := range att.Items {
		if it.Kind == AttentionDomainCertRefused {
			t.Errorf("the item stays after an order: %+v", it)
		}
	}

	// Pressed again with nothing refused since: the same order.
	if _, err := e.svc.OrderCertificate(ctx, "shop.example.com"); err != nil {
		t.Fatal(err)
	}
	if again := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]; again != first {
		t.Error("a second order with nothing refused since")
	}

	// A refusal arrives after the order: Try again within five minutes of it is refused, since each
	// order makes Traefik retry every certificate it lacks.
	e.svc.clock.(*fakeClock).Advance(5 * time.Second)
	writeFailure(e, e.svc.clock.Now().Add(-time.Second), "shop.example.com", "unauthorized")
	_, err = e.svc.OrderCertificate(ctx, "shop.example.com")
	var soon *CertificateOrderTooSoonError
	if !errors.As(err, &soon) || !errors.Is(err, ErrCertificateOrderTooSoon) || !strings.Contains(err.Error(), "try again after ") {
		t.Fatalf("Try again right after an order = %v, want too soon", err)
	}
	if now := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]; now != first {
		t.Error("ordered again within the gap")
	}
	// After the gap it orders.
	e.svc.clock.(*fakeClock).Advance(nudgeGap)
	if _, err := e.svc.OrderCertificate(ctx, "shop.example.com"); err != nil {
		t.Fatal(err)
	}
	if now := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]; now == first {
		t.Error("no new order after the gap")
	}
}

// An order makes Traefik retry every certificate it lacks, so Try again on one domain records an order
// for every domain waiting for one, including one whose DNS points elsewhere (its own hourly spacing
// and the automatic rule then count it), and a second Try again within the gap is refused for both.
func TestOrderRecordsEveryWaitingDomain(t *testing.T) {
	ctx := context.Background()
	resolver := edgetest.FakeResolver{Hosts: map[string][]string{
		"shop.example.com": {hostV4.String()},
		"away.example.com": {"198.51.100.9"},
	}}
	e, _, _ := orderEnv(t, resolver)
	seedDomainApp(t, e, domainApp("away", app.Domain{Host: "away.example.com"}), true)
	if err := e.svc.checkDomainTargets(ctx, DomainFilter{}, true); err != nil {
		t.Fatal(err)
	}
	e.svc.clock.(*fakeClock).Advance(time.Minute)
	if _, err := e.svc.OrderCertificate(ctx, "shop.example.com"); err != nil {
		t.Fatalf("Try again on shop = %v", err)
	}
	now := e.svc.clock.Now().UTC()
	for host, by := range map[string]string{"shop.example.com": "owner", "away.example.com": "owner"} {
		row, err := e.store.GetDomainCheck(ctx, host)
		if err != nil {
			t.Fatal(err)
		}
		if row.OrderedAt == nil || !row.OrderedAt.Equal(now) || row.OrderedBy != by {
			t.Errorf("%s: ordered %v by %q, want %v by %q", host, row.OrderedAt, row.OrderedBy, now, by)
		}
	}
	// away's automatic order is held by the order it just had, whatever its DNS does next.
	row, _ := e.store.GetDomainCheck(ctx, "away.example.com")
	if autoOrderDue(orderInput{Now: now.Add(10 * time.Minute), Pending: true, Here: true, Transition: true, Order: orderOf(&row)}) {
		t.Error("away is due for an automatic order ten minutes after the one it had")
	}

	// A refusal of shop, then Try again two minutes after the order: too soon, nothing written.
	before := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]
	e.svc.clock.(*fakeClock).Advance(time.Minute)
	writeFailure(e, e.svc.clock.Now().Add(-time.Second), "shop.example.com", "connection")
	e.svc.clock.(*fakeClock).Advance(time.Minute)
	_, err := e.svc.OrderCertificate(ctx, "shop.example.com")
	var soon *CertificateOrderTooSoonError
	if !errors.As(err, &soon) || !soon.Until.Equal(now.Add(nudgeGap)) {
		t.Fatalf("second Try again = %v, want too soon until %v", err, now.Add(nudgeGap))
	}
	if after := e.nomad.Variable(deploy.TraefikVariablePath)[deploy.OrderItem]; after != before {
		t.Error("a second order within the gap")
	}
}

func TestOrderCertificateRefusals(t *testing.T) {
	ctx := context.Background()
	resolver := edgetest.FakeResolver{Hosts: map[string][]string{"shop.example.com": {hostV4.String()}}}

	t.Run("not a domain", func(t *testing.T) {
		e, _, _ := orderEnv(t, resolver)
		if _, err := e.svc.OrderCertificate(ctx, "nobody.example.com"); !errors.Is(err, ErrDomainNotFound) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("no issuer", func(t *testing.T) {
		e, _, _ := orderEnv(t, resolver)
		e.svc.SetCertResolver("")
		if _, err := e.svc.OrderCertificate(ctx, "shop.example.com"); !errors.Is(err, ErrNoCertificateIssuer) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("not served", func(t *testing.T) {
		e, _, _ := orderEnv(t, resolver)
		stopDomainApp(t, e, "shop")
		if _, err := e.svc.OrderCertificate(ctx, "shop.example.com"); !errors.Is(err, ErrDomainNotServed) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("a certificate is there", func(t *testing.T) {
		e, _, _ := orderEnv(t, resolver)
		e.svc.SetEdge(resolver, edgeOf(t, "shop.example.com"))
		_, err := e.svc.OrderCertificate(ctx, "shop.example.com")
		if !errors.Is(err, ErrCertificatePresent) || !strings.Contains(err.Error(), "Test CA") {
			t.Errorf("err = %v, want certificate present naming the issuer", err)
		}
	})
	t.Run("DNS isn't here", func(t *testing.T) {
		e, _, _ := orderEnv(t, edgetest.FakeResolver{Hosts: map[string][]string{"shop.example.com": {"198.51.100.9"}}})
		if _, err := e.svc.OrderCertificate(ctx, "shop.example.com"); !errors.Is(err, ErrDNSNotHere) {
			t.Errorf("err = %v", err)
		}
		if v := e.nomad.Variable(deploy.TraefikVariablePath); v != nil {
			t.Errorf("ordered: %v", v)
		}
	})
	t.Run("rate limited", func(t *testing.T) {
		e, _, _ := orderEnv(t, resolver)
		until := time.Now().Add(40 * time.Minute).UTC()
		e.nomad.AddLogFile(copyTraefik, "stderr", 0, []string{fmt.Sprintf(
			`%s ERR Unable to obtain ACME certificate for domains error="acme: error: 429 :: POST :: https://x/new-order :: urn:ietf:params:acme:error:rateLimited :: too many failed authorizations (5) for \"shop.example.com\" in the last 1h0m0s, retry after %s UTC: see https://letsencrypt.org/docs/failed-validation-limit/" domains=["shop.example.com"]`,
			time.Now().Add(-5*time.Minute).UTC().Format(time.RFC3339), until.Format("2006-01-02 15:04:05"))}, time.Now())
		_, err := e.svc.OrderCertificate(ctx, "shop.example.com")
		var limited *CertificateRateLimitedError
		if !errors.As(err, &limited) || !errors.Is(err, ErrCertificateRateLimited) || limited.Until.Sub(until) > time.Second || until.Sub(limited.Until) > time.Second {
			t.Fatalf("err = %v, want a rate limit until %v", err, until)
		}
		if !strings.Contains(err.Error(), "allows 5 failed checks per domain an hour: try again after "+until.Format("15:04 UTC")) {
			t.Errorf("message = %q", err)
		}
		if v := e.nomad.Variable(deploy.TraefikVariablePath); v != nil {
			t.Errorf("ordered while rate limited: %v", v)
		}
	})
}
