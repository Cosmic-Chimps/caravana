package service

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/cosmic-chimps/caravana/internal/acmelog"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/logline"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A domain's certificate order (task 42f9). Traefik orders a router's
// certificate when the router appears and again only when its dynamic
// configuration changes, so an order that failed because DNS didn't point here
// yet leaves the domain on Traefik's own certificate for good, and nothing said
// why. Three things fix that:
//
//   - the watcher reads Traefik's own log (its stderr) for the failed orders and
//     keeps, per domain, only the problem type, status, address and times
//     (package acmelog: never the CA's text);
//   - Try again (OrderCertificate) changes Traefik's configuration on purpose
//     (deploy.OrderCertificates), which makes it order again;
//   - the watcher does the same by itself when DNS starts pointing here
//     (autoOrderDue).

const (
	// nudgeGap is the least time between two orders. Each one changes Traefik's configuration, which
	// makes Traefik order every certificate it lacks, not only the one asked for, and every failed
	// order counts against its own domain's limit at the issuer (5 an hour at Let's Encrypt) and the
	// account's. Inside it the owner's Try again answers with the order already made when nothing
	// refused it since, and is refused (CertificateOrderTooSoonError) when something did; an
	// automatic order waits for the next pass.
	nudgeGap = 5 * time.Minute
	// autoOrderSpacing is the least time between automatic orders of one domain. It
	// doesn't bind the owner.
	autoOrderSpacing = time.Hour
	// rateLimitSpan is how long a failed-authorization limit lasts when the CA didn't say
	// when it ends (Let's Encrypt: 5 failures an hour per domain).
	rateLimitSpan = time.Hour
	// acmeLogWindow and acmeLogBudget bound the read of Traefik's log for failed orders.
	acmeLogWindow = 24 * time.Hour
	acmeLogBudget = 1 << 20
)

var (
	// ErrNoCertificateIssuer: Traefik has no certificate resolver here, so nothing orders a
	// certificate (the lab, or an installation made with --acme none).
	ErrNoCertificateIssuer = errors.New("this installation has no certificate issuer")
	// ErrDomainNotServed: the domain's app is stopped or has no healthy deployment, so Traefik
	// has no router for it and no order to make.
	ErrDomainNotServed = errors.New("the domain's app isn't served")
	// ErrCertificatePresent: Traefik already presents a certificate for the domain (its own
	// doesn't count): ordering again wouldn't replace it.
	ErrCertificatePresent = errors.New("the domain already has a certificate that Traefik presents")
	// ErrDNSNotHere: the domain's DNS doesn't point at this host (or at a proxy in front of it),
	// so an order would fail for the same reason again.
	ErrDNSNotHere = errors.New("the domain's DNS doesn't point here")
)

// CertificateRateLimitedError: the issuer limits failed orders per domain and this one has
// reached it, so an order now would only fail again. Until is when it ends.
type CertificateRateLimitedError struct {
	Issuer string
	Until  time.Time
}

func (e *CertificateRateLimitedError) Error() string {
	return fmt.Sprintf("%s allows 5 failed checks per domain an hour: try again after %s", issuerOr(e.Issuer), e.Until.UTC().Format("15:04 UTC"))
}

// certificateRateLimited is the sentinel a *CertificateRateLimitedError matches with errors.Is.
var ErrCertificateRateLimited = errors.New("the issuer is limiting this domain")

func (e *CertificateRateLimitedError) Is(target error) bool {
	return target == ErrCertificateRateLimited
}

// issuerOr is the issuer's name for a sentence, or a plain word when the installation doesn't say.
func issuerOr(name string) string {
	if name == "" {
		return "The certificate authority"
	}
	return name
}

// DomainOrder is what Caravana knows about a domain's certificate order: the newest failure read
// from Traefik's log and the order made since. It is shown only while the domain has no
// certificate of its own.
type DomainOrder struct {
	// LastError is the newest failed order; nil when none was read.
	LastError *store.ACMEError
	// OrderedAt is when a new order was last asked for, OrderedBy by whom ("owner" or
	// "caravana"); nil and "" for none.
	OrderedAt *time.Time
	OrderedBy string
}

// orderOf is the order facts of a stored check (nil: none).
func orderOf(c *store.DomainCheckRecord) DomainOrder {
	if c == nil {
		return DomainOrder{}
	}
	return DomainOrder{LastError: c.ACMEError, OrderedAt: c.OrderedAt, OrderedBy: c.OrderedBy}
}

// Refused says the issuer refused the last order and nothing was ordered since: the owner has a
// reason to read and something to try again.
func (o DomainOrder) Refused() bool {
	return o.LastError != nil && (o.OrderedAt == nil || !o.OrderedAt.After(o.LastError.At))
}

// Ordering says a new order was asked for and no refusal has come since (or none was ever read).
func (o DomainOrder) Ordering() bool {
	return o.OrderedAt != nil && (o.LastError == nil || o.OrderedAt.After(o.LastError.At))
}

// LimitedUntil is when the issuer's limit on failed orders ends, when the last error was a rate
// limit: the time the CA said, else an hour after the error. Zero for any other error.
func (o DomainOrder) LimitedUntil() time.Time {
	e := o.LastError
	if e == nil || e.Type != "rateLimited" {
		return time.Time{}
	}
	if e.RetryAfter != nil {
		return *e.RetryAfter
	}
	return e.At.Add(rateLimitSpan)
}

// Problem is the last error as package acmelog words it.
func (o DomainOrder) Problem() (acmelog.Problem, bool) {
	e := o.LastError
	if e == nil {
		return acmelog.Problem{}, false
	}
	p := acmelog.Problem{Type: e.Type, Status: e.Status}
	if a, err := netip.ParseAddr(e.Address); err == nil {
		p.Address = a
	}
	if e.RetryAfter != nil {
		p.RetryAfter = *e.RetryAfter
	}
	return p, true
}

// Refusal is the last error as a sentence: "Let's Encrypt refused: it couldn't connect to
// 203.0.113.7, the address DNS gave it." A rate limit says when to try again. "" when there is
// no error.
func (o DomainOrder) Refusal(issuer string) string {
	p, ok := o.Problem()
	if !ok {
		return ""
	}
	if until := o.LimitedUntil(); !until.IsZero() {
		p.RetryAfter = until // the CA's time, else an hour after the failure
	}
	return refusalOf(issuer, p)
}

// refusalOf is DomainOrder.Refusal for a problem alone (a needs-you item carries its fields, not the
// stored error): a rate limit says when to try again when its RetryAfter is set.
func refusalOf(issuer string, p acmelog.Problem) string {
	s := issuerOr(issuer) + " refused: " + acmelog.Explain(p)
	if p.Type == "rateLimited" && !p.RetryAfter.IsZero() {
		s += "; try again after " + p.RetryAfter.UTC().Format("15:04 UTC")
	}
	return s + "."
}

// refusedLine is the needs-you item's and the notification's words for a refusal, after "<host> has no
// certificate: ": the issuer's name joined to the reason's clause ("Let's Encrypt couldn't connect to
// 203.0.113.7, the address DNS gave it."), a rate limit with its end. The banner and the detail keep the
// two-part "<Issuer> refused: …" of Refusal.
func refusedLine(issuer string, p acmelog.Problem) string {
	if p.Type == "rateLimited" && !p.RetryAfter.IsZero() {
		return issuerOr(issuer) + " is limiting this domain until " + p.RetryAfter.UTC().Format("15:04 UTC") + ", after too many failed checks."
	}
	return issuerOr(issuer) + " " + acmelog.Clause(p) + "."
}

// certificatePresent says Traefik presents a certificate for the host that isn't its own: a
// trusted one, or one with an issuer that doesn't verify (a staging issuer, a self-signed one an
// upload made). Traefik has it in its store and doesn't order for a name it has one for.
func certificatePresent(c edge.Certificate) bool {
	return c.Valid() || (c.Issuer != "" && c.Issuer != edge.TraefikOwn)
}

// hereSince is when the host's DNS began to point here: the previous check's value while it did
// (a check from before this was kept is dated by its own time), now when it starts, nil when it
// doesn't point here.
func hereSince(prev *store.DomainCheckRecord, dns edge.DNS, now time.Time) *time.Time {
	if !dns.PointsHere() {
		return nil
	}
	if prev != nil && factsOf(*prev).DNS.PointsHere() {
		if prev.DNSHereSince != nil {
			return prev.DNSHereSince
		}
		return new(prev.CheckedAt)
	}
	return &now
}

// orderInput is what autoOrderDue judges for one host.
type orderInput struct {
	Now time.Time
	// Pending: the host is served and Traefik presents its own certificate while a resolver is set.
	Pending bool
	// Here: its DNS points here in this check. Transition: the previous probed check's didn't.
	Here, Transition bool
	// HereSince is DNSHereSince of this check.
	HereSince *time.Time
	Order     DomainOrder
}

// autoOrderDue says Caravana should order the host's certificate again by itself: it has none, DNS
// points here, nobody ordered in the last hour, the issuer isn't limiting it, and either DNS just
// began to point here, or the last refusal is older than that and nothing was ordered after it (the
// order that failed was made while DNS was still wrong).
func autoOrderDue(in orderInput) bool {
	if !in.Pending || !in.Here {
		return false
	}
	o := in.Order
	if o.OrderedAt != nil && in.Now.Sub(*o.OrderedAt) < autoOrderSpacing {
		return false
	}
	if o.LimitedUntil().After(in.Now) {
		return false
	}
	if in.Transition {
		return true
	}
	return o.LastError != nil && in.HereSince != nil && o.LastError.At.Before(*in.HereSince) &&
		(o.OrderedAt == nil || !o.OrderedAt.After(o.LastError.At))
}

// probedDomain is one host a pass probed, with what its row said before.
type probedDomain struct {
	t    domainTarget
	rec  store.DomainCheckRecord // what was saved
	f    edge.Facts
	prev *store.DomainCheckRecord
}

// acmeSeen is the newest failed order read for a host.
type acmeSeen struct {
	problem acmelog.Problem
	at      time.Time
}

// readACMEFailures reads Traefik's own log (its stderr) for failed orders and returns the newest
// per host. It takes a turn at the log readers (logSem) and has their deadline. Errors: Nomad's, or
// ErrNoProxy when no Traefik runs.
func (s *Service) readACMEFailures(ctx context.Context, now time.Time) (map[string]acmeSeen, error) {
	copies, err := s.deployer.ProxyCopies(ctx)
	if err != nil {
		return nil, err
	}
	select {
	case s.logSem <- struct{}{}:
		defer func() { <-s.logSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	readCtx, cancel := context.WithTimeout(deploy.WithoutReadLimit(ctx), s.logDeadline) // its own budget, not the request's Nomad clock (75bk)
	defer cancel()
	res, _, err := s.walkProxyOutput(readCtx, copies, logline.Stderr, walkLimits{budget: acmeLogBudget, from: now.Add(-acmeLogWindow)})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	out := map[string]acmeSeen{}
	for _, raw := range res.raws {
		f, ok := acmelog.Parse(raw.text)
		if !ok || f.At.IsZero() {
			continue
		}
		for _, d := range f.Domains {
			p, ok := f.For(d)
			if !ok {
				continue
			}
			if cur, have := out[d]; !have || f.At.After(cur.at) {
				out[d] = acmeSeen{problem: p, at: f.At}
			}
		}
	}
	return out, nil
}

// storedError is a problem as the store keeps it.
func storedError(p acmelog.Problem, at time.Time) *store.ACMEError {
	e := &store.ACMEError{Type: p.Type, Status: p.Status, At: at}
	if p.Address.IsValid() {
		e.Address = p.Address.String()
	}
	if !p.RetryAfter.IsZero() {
		e.RetryAfter = new(p.RetryAfter)
	}
	return e
}

// settleOrders does, for hosts a pass just probed, what the order facts need: forget them for a host
// that has a certificate now, read Traefik's log once when some host is waiting for one and keep the
// newest failure of each, and, with auto, order again by itself for each host that autoOrderDue
// names (one change of Traefik's configuration for all of them). It returns the apps whose domains
// changed. A log that can't be read is logged and skipped: it never fails the pass.
func (s *Service) settleOrders(ctx context.Context, es domainSettings, now time.Time, probed []probedDomain, auto bool) map[string]bool {
	changed := map[string]bool{}
	orders := make(map[string]DomainOrder, len(probed))
	var pending []probedDomain
	for _, p := range probed {
		if certificatePresent(p.f.Certificate) {
			if p.prev != nil && (p.prev.ACMEError != nil || p.prev.OrderedAt != nil) {
				if err := s.store.ClearDomainOrder(ctx, p.t.host); err != nil {
					s.log.Warn("forget a domain's certificate order", "domain", p.t.host, "error", err)
					continue
				}
				changed[p.rec.AppID] = true
			}
			continue
		}
		orders[p.t.host] = orderOf(p.prev)
		if p.f.Certificate.Status == edge.CertPending && es.certResolver != "" {
			pending = append(pending, p)
		}
	}
	if len(pending) == 0 {
		return changed
	}

	seen, err := s.readACMEFailures(ctx, now)
	switch {
	case err == nil:
		s.noteACMEReadOK()
		for _, p := range pending {
			got, ok := seen[p.t.host]
			o := orders[p.t.host]
			if !ok || (o.LastError != nil && !got.at.After(o.LastError.At)) {
				continue
			}
			e := storedError(got.problem, got.at)
			if err := s.store.SetDomainACMEError(ctx, p.t.host, e); err != nil {
				s.log.Warn("save why a domain has no certificate", "domain", p.t.host, "error", err)
				continue
			}
			o.LastError = e
			orders[p.t.host] = o
			changed[p.rec.AppID] = true
		}
	case errors.Is(err, ErrNoProxy):
		s.log.Debug("read Traefik's log for failed certificate orders", "error", err)
	default:
		s.noteACMEReadFailed(err)
	}
	if !auto {
		return changed
	}

	var due []probedDomain
	for _, p := range pending {
		if autoOrderDue(orderInput{
			Now: now, Pending: true, Here: p.f.DNS.PointsHere(),
			Transition: p.prev != nil && p.prev.State != string(edge.StateNotServed) && !factsOf(*p.prev).DNS.PointsHere(),
			HereSince:  p.rec.DNSHereSince, Order: orders[p.t.host],
		}) {
			due = append(due, p)
		}
	}
	if len(due) == 0 {
		return changed
	}
	hosts := make([]string, len(due))
	for i, p := range due {
		hosts[i] = p.t.host
	}
	apps, err := s.orderNow(ctx, hosts, store.OrderedByCaravana)
	switch {
	case errors.Is(err, ErrCertificateOrderTooSoon):
		// Another order was made a moment ago and Traefik is busy with it: a later pass decides again.
		return changed
	case err != nil:
		s.log.Warn("order certificates again", "domains", hosts, "error", err)
		return changed
	}
	// Clock-driven work leaves no audit entry; the log says what happened (057, D14).
	s.log.Info("ordered certificates again: DNS points here now", "domains", hosts)
	for appID := range apps {
		changed[appID] = true
	}
	return changed
}

// noteACMEReadFailed logs a failed read of Traefik's log once per distinct error, so a watched page's
// minute passes don't repeat it; noteACMEReadOK forgets it.
func (s *Service) noteACMEReadFailed(err error) {
	s.domainMu.Lock()
	same := s.acmeReadErr == err.Error()
	s.acmeReadErr = err.Error()
	s.domainMu.Unlock()
	if !same {
		s.log.Warn("read Traefik's log for failed certificate orders", "error", err)
	}
}

func (s *Service) noteACMEReadOK() {
	s.domainMu.Lock()
	s.acmeReadErr = ""
	s.domainMu.Unlock()
}

// CertificateOrderTooSoonError: an order was made less than nudgeGap ago, for this domain or another
// (every order asks for all of them). Since is when, Until when the next may be made, Now when it was
// refused.
type CertificateOrderTooSoonError struct {
	Since, Until, Now time.Time
}

func (e *CertificateOrderTooSoonError) Error() string {
	minutes := int(e.Now.Sub(e.Since) / time.Minute)
	if minutes < 2 {
		return fmt.Sprintf("Caravana ordered certificates a moment ago: try again after %s", e.Until.UTC().Format("15:04 UTC"))
	}
	return fmt.Sprintf("Caravana ordered certificates %d minutes ago: try again after %s", minutes, e.Until.UTC().Format("15:04 UTC"))
}

// ErrCertificateOrderTooSoon is the sentinel a *CertificateOrderTooSoonError matches with errors.Is.
var ErrCertificateOrderTooSoon = errors.New("certificates were ordered a moment ago")

func (e *CertificateOrderTooSoonError) Is(target error) bool {
	return target == ErrCertificateOrderTooSoon
}

// lastOrder is when certificates were last ordered: the newest ordered_at of the stored checks, or
// this process's own last order when that is newer (a domain that got its certificate since forgets
// its order).
func (s *Service) lastOrder(checks []store.DomainCheckRecord) time.Time {
	s.domainMu.Lock()
	last := s.lastNudge
	s.domainMu.Unlock()
	for _, c := range checks {
		if c.OrderedAt != nil && c.OrderedAt.After(last) {
			last = *c.OrderedAt
		}
	}
	return last
}

// orderNow changes Traefik's configuration so it orders again, unless an order was made less than
// nudgeGap ago (*CertificateOrderTooSoonError). Traefik then orders every certificate it lacks, so
// every host that is waiting for one (cert pending, served) is recorded as ordered with asked, by
// by, and each host's own hourly spacing and the automatic rule count what really happened. It
// returns the app IDs of the hosts it recorded.
//
// A host the issuer is limiting doesn't stop the order: the issuer refuses its new order before any
// validation (a rate limit is an answer to the order itself), so it adds no failure, and holding back
// every other host for it would leave them waiting for its limit to end.
func (s *Service) orderNow(ctx context.Context, asked []string, by string) (map[string]bool, error) {
	s.teamMu.Lock()
	defer s.teamMu.Unlock()
	checks, err := s.store.ListDomainChecks(ctx)
	if err != nil {
		return nil, fmt.Errorf("order certificates: %w", err)
	}
	now := s.clock.Now().UTC()
	if last := s.lastOrder(checks); !last.IsZero() && now.Sub(last) < nudgeGap {
		return nil, &CertificateOrderTooSoonError{Since: last, Until: last.Add(nudgeGap), Now: now}
	}
	hosts := slices.Clone(asked)
	apps := map[string]bool{}
	for _, c := range checks {
		if slices.Contains(asked, c.Host) {
			apps[c.AppID] = true
			continue
		}
		if c.CertStatus == edge.CertPending && c.State != string(edge.StateNotServed) {
			hosts = append(hosts, c.Host)
			apps[c.AppID] = true
		}
	}
	// A limit of its own too: the background pass has no clock, and a stalled Nomad would hold teamMu.
	order, cancel := context.WithTimeout(ctx, s.nomadReadLimit)
	err = s.deployer.OrderCertificates(order)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("order certificates: %w", err)
	}
	s.domainMu.Lock()
	s.lastNudge = now
	s.domainMu.Unlock()
	if err := s.store.SetDomainOrdered(ctx, hosts, now, by); err != nil {
		return nil, fmt.Errorf("order certificates: %w", err)
	}
	return apps, nil
}

// OrdersCertificates says Traefik has a certificate resolver here, so a domain's certificate is ordered
// (and ordered again by Caravana when its DNS starts pointing here). False in the lab and with --acme none.
func (s *Service) OrdersCertificates() bool {
	return s.edgeSettings().certResolver != ""
}

// OrderCertificate is the owner's Try again: it makes Traefik order the host's certificate again.
// It checks the host fresh first and answers the row as it then is. A host Traefik already has a
// certificate for (any but its own), whose DNS doesn't point here, whose issuer is limiting it, or
// whose app isn't served is refused in Caravana's words, since an order would change nothing or
// fail again. An order made less than a minute ago that nothing has refused since is not made
// twice: the row comes back as it is. After a refusal Try again orders at once. The hour between
// orders is for the automatic ones only.
//
// Errors: ErrDomainNotFound, ErrNoCertificateIssuer, ErrDomainNotServed, ErrCertificatePresent,
// ErrDNSNotHere, *CertificateRateLimitedError, and the person not being allowed (deploy on the app).
func (s *Service) OrderCertificate(ctx context.Context, host string) (DomainView, error) {
	host = normalizeHost(host)
	targets, err := s.domainTargets(ctx, DomainFilter{})
	if err != nil {
		return DomainView{}, fmt.Errorf("order a certificate for %q: %w", host, err)
	}
	var target *domainTarget
	for i := range targets {
		if targets[i].host == host {
			target = &targets[i]
			break
		}
	}
	if target == nil {
		return DomainView{}, fmt.Errorf("domain %q: %w", host, ErrDomainNotFound)
	}
	appID := target.rec.App.ID
	if err := s.Allow(ctx, NeedApp(LevelDeploy), Target{AppID: appID}); err != nil {
		return DomainView{}, err
	}
	es := s.edgeSettings()
	if es.certResolver == "" {
		return DomainView{}, ErrNoCertificateIssuer
	}
	if !target.served() {
		return DomainView{}, fmt.Errorf("domain %q: %w", host, ErrDomainNotServed)
	}

	warn, err := s.warnWindow(ctx)
	if err != nil {
		return DomainView{}, fmt.Errorf("order a certificate for %q: %w", host, err)
	}
	f := s.probe(ctx, es, host, true, s.hostAddresses(ctx), warn)
	prev, err := s.previousCheck(ctx, host)
	if err != nil {
		return DomainView{}, fmt.Errorf("order a certificate for %q: %w", host, err)
	}
	if _, err := s.saveCheck(ctx, *target, f); err != nil {
		return DomainView{}, fmt.Errorf("order a certificate for %q: %w", host, err)
	}
	now := s.clock.Now().UTC()
	rec := recordOf(*target, f, stateFor(*target, f))
	s.settleCheck(ctx, es, now, []probedDomain{{t: *target, rec: rec, f: f, prev: prev}})

	issuer, _ := s.IssuerName(ctx)
	if certificatePresent(f.Certificate) {
		return DomainView{}, fmt.Errorf("domain %q: %w (it is from %s)", host, ErrCertificatePresent, issuerOr(f.Certificate.Issuer))
	}
	if !f.DNS.PointsHere() {
		return DomainView{}, fmt.Errorf("domain %q: %w: the order would fail again, and Caravana orders it on its own once DNS points here", host, ErrDNSNotHere)
	}
	cur, err := s.store.GetDomainCheck(ctx, host)
	if err != nil {
		return DomainView{}, fmt.Errorf("order a certificate for %q: %w", host, err)
	}
	o := orderOf(&cur)
	if until := o.LimitedUntil(); until.After(now) {
		return DomainView{}, &CertificateRateLimitedError{Issuer: issuer, Until: until}
	}
	if o.Ordering() && now.Sub(*o.OrderedAt) < nudgeGap {
		s.noChange(ctx) // the order made a moment ago is the one this asks for
		return s.Domain(ctx, host)
	}

	apps, err := s.orderNow(ctx, []string{host}, store.OrderedByOwner)
	if err != nil {
		return DomainView{}, err
	}
	dom := appResource(appID)
	dom.Kind, dom.ID, dom.Name = audit.KindDomain, host, host
	s.audit(ctx, audit.Entry{Action: audit.ActionRequested, Resource: dom,
		Changes: []audit.Change{{Path: "certificate", Op: audit.OpAdded, To: "ordered again"}}})
	apps[appID] = true
	for id := range apps {
		s.domainsChanged(id)
	}
	s.publish(Change{What: ChangeAttention})
	return s.Domain(ctx, host)
}

// settleCheck is settleOrders for a check outside a pass: it tells the pages about what changed.
func (s *Service) settleCheck(ctx context.Context, es domainSettings, now time.Time, probed []probedDomain) {
	for appID := range s.settleOrders(ctx, es, now, probed, false) {
		s.domainsChanged(appID)
	}
}

// previousCheck is the stored check of host, or nil when there is none.
func (s *Service) previousCheck(ctx context.Context, host string) (*store.DomainCheckRecord, error) {
	c, err := s.store.GetDomainCheck(ctx, host)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &c, nil
}
