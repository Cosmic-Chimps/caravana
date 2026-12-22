package ui

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/acmelog"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// A domain's certificate order (task 42f9). Traefik orders a certificate when a router appears and
// not again by itself, so a first order that failed while DNS was still wrong left the domain on
// Traefik's own certificate for good, with nothing said. The service now reads why from Traefik's log
// (service.DomainView.Order: the problem type, the address the issuer reached, the times; never the
// issuer's text) and orders again, by itself when DNS starts pointing here and when the owner presses
// Try again (POST /domains/{host}/order). This file words all of that: the Certificate column, the
// detail's sentences, the banner and the post. Every sentence is built here from the facts, never from
// anything the issuer wrote.

// orderIssuer is the issuer in a sentence: Let's Encrypt unless the installation names another.
func orderIssuer(issuerName string) string { return withIssuerOrDefault(issuerName) }

// limitedUntil is when the issuer's limit on failed orders ends, when it still holds at now.
func limitedUntil(now time.Time, o service.DomainOrder) (time.Time, bool) {
	until := o.LimitedUntil()
	return until, !until.IsZero() && until.After(now)
}

// orderCellOf is the Certificate column of a domain waiting for its certificate, when the order has
// something to say: the issuer's refusal, the limit, or the new order. ok is false for a domain with
// no order facts, whose cell is the state's. The cell is short and plain, like "waiting for Let's
// Encrypt": the row's pill carries the status and the detail the reason. The clock has no local time
// beside it (the cell is narrow) and its title has the exact time.
func orderCellOf(now time.Time, issuerName string, o service.DomainOrder) (domainCertCell, bool) {
	switch {
	case o.Refused():
		if until, limited := limitedUntil(now, o); limited {
			c := clockTitleOf(now, until)
			return domainCertCell{Text: "rate limited until ", Clock: &c}, true
		}
		c := clockTitleOf(now, o.LastError.At)
		return domainCertCell{Text: "refused ", Clock: &c}, true
	case o.Ordering():
		c := clockTitleOf(now, *o.OrderedAt)
		return domainCertCell{Text: "ordering again since ", Clock: &c}, true
	}
	return domainCertCell{}, false
}

// refusalSentence is the issuer's last refusal as a sentence: "Let's Encrypt refused: it couldn't
// connect to 203.0.113.7, the address DNS gave it." While its limit holds it says when to try again.
func refusalSentence(now time.Time, issuerName string, o service.DomainOrder) sentence {
	p, ok := o.Problem()
	if !ok {
		return nil
	}
	text := orderIssuer(issuerName) + " refused: " + acmelog.Explain(p)
	if until, limited := limitedUntil(now, o); limited {
		return sentence{plain(text + "; try again after "), clockPart(clockOf(now, until)), plain(".")}
	}
	return plainS(text + ".")
}

// refusalAdvice is a banner's explanation of a refusal: the reason as a sentence of its own, and what
// to check before Try again, which depends on the reason.
func refusalAdvice(now time.Time, o service.DomainOrder) sentence {
	p, ok := o.Problem()
	if !ok {
		return nil
	}
	reason := capital(acmelog.Explain(p))
	if until, limited := limitedUntil(now, o); limited {
		return sentence{plain(reason + ". Try again after "), clockPart(clockOf(now, until)), plain(".")}
	}
	return join(plainS(reason+"."), refusalNext(p))
}

// refusalNext is what to check, by what the issuer refused, ending at Try again. A name the issuer
// won't certify has nothing to check.
func refusalNext(p acmelog.Problem) sentence {
	switch p.Type {
	case "caa":
		return plainS(" Change the CAA record to allow it, then Try again.")
	case "rejectedIdentifier":
		return nil
	case "serverInternal":
		return plainS(" Try again in a few minutes.")
	}
	return sentence{plain(" Check that DNS points here and that nothing in front of the host redirects "),
		mono("/.well-known/acme-challenge/"), plain(", then Try again.")}
}

// orderingSentence says a new order was asked for, when and by what.
func orderingSentence(now time.Time, o service.DomainOrder) sentence {
	s := sentence{plain("Ordering it again since "), clockPart(clockOf(now, *o.OrderedAt))}
	switch o.OrderedBy {
	case store.OrderedByOwner:
		s = append(s, plain(", after Try again"))
	case store.OrderedByCaravana:
		s = append(s, plain(", since DNS began to point here"))
	}
	return append(s, plain(". The row changes when the certificate arrives."))
}

// dnsOrderNote is the line a DNS problem's detail ends with: nothing to press once DNS is right.
func dnsOrderNote(issuerName string) sentence {
	return plainS(withIssuer("Once DNS points here, Caravana asks Let's Encrypt for the certificate again.", issuerName))
}

// orderFormFor is Try again for a row, or nil when pressing it is no use: the issuer's limit holds, or
// an order is already on its way.
func orderFormFor(now time.Time, v service.DomainView, check domainCheckForm) *domainCheckForm {
	if _, limited := limitedUntil(now, v.Order); limited || v.Order.Ordering() {
		return nil
	}
	return &domainCheckForm{Action: "/domains/" + url.PathEscape(v.Host) + "/order", App: check.App}
}

// certPendingDetail is the detail of a domain waiting for its certificate: what the issuer said, or
// that a new order is on its way, or the plain wait, and Try again. Under a banner the banner has the
// reason, so the detail keeps the facts.
func certPendingDetail(d domainDetail, now time.Time, issuerName string, v service.DomainView, check domainCheckForm, checked when, banner bool) domainDetail {
	d.Order = orderFormFor(now, v, check)
	switch {
	case v.Order.Refused():
		d.Wide = true
		if !banner {
			p, _ := v.Order.Problem()
			d.Sentence = join(refusalSentence(now, issuerName, v.Order), refusalNext(p))
		}
		d.Facts = []domainFact{
			{Key: "refused", Value: sentence{clockPart(clockOf(now, v.Order.LastError.At))}},
			{Key: "DNS", Value: plainS(dnsFactText(v.DNS))},
			{Key: "checked", Checked: &checked},
		}
		d.Check = &check
	case v.Order.Ordering():
		d.Sentence, d.Quiet = orderingSentence(now, v.Order), true
	default:
		d.Sentence, d.Quiet = plainS(withIssuer(stateInfo(v.State).Sentence, issuerName)), true
	}
	return d
}

// ---- Try again ------------------------------------------------------------------------------------

// orderDomain answers POST /domains/{host}/order: Try again. The certificate is ordered again, and
// the page it came from is drawn with the row open ("ordering again since ..."); a refusal is
// drawn at the row, with the status the API gives it. The form's hidden "app" says the post came from
// the app's own page; it is believed only when the host is that app's.
func (s *server) orderDomain(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	host := r.PathValue("host")
	if !s.readForm(w, r) {
		return
	}
	row, err := s.svc.Domain(ctx, host)
	if errors.Is(err, service.ErrDomainNotFound) {
		s.message(w, r, http.StatusNotFound, "Not a domain", "No app has that domain.", "It may have been removed. Go back to Domains.")
		return
	}
	if err != nil {
		s.serverError(w, r, "read a domain", err)
		return
	}
	p := domainPost{host: row.Host, appID: row.App}
	if strings.TrimSpace(r.PostForm.Get("app")) == row.App {
		p.page = "app"
	}

	_, err = s.svc.OrderCertificate(ctx, host)
	var limited *service.CertificateRateLimitedError
	var soon *service.CertificateOrderTooSoonError
	switch {
	case err == nil:
		http.Redirect(w, r, p.back(), http.StatusSeeOther)
	case errors.Is(err, service.ErrNotAllowed):
		s.refuse(w, r, err)
	case errors.Is(err, service.ErrDomainNotFound):
		s.message(w, r, http.StatusNotFound, "Not a domain", "No app has that domain.", "It may have been removed. Go back to Domains.")
	case errors.Is(err, service.ErrNoCertificateIssuer):
		s.drawDomainPost(w, r, p, http.StatusConflict, plainS("This installation has no certificate issuer, so there is nothing to ask. It was installed without one."), domainsQuery{})
	case errors.Is(err, service.ErrDomainNotServed):
		s.drawDomainPost(w, r, p, http.StatusConflict, sentence{mono(host), plain(" isn't served: deploy or start its app first.")}, domainsQuery{})
	case errors.Is(err, service.ErrCertificatePresent):
		s.drawDomainPost(w, r, p, http.StatusConflict, sentence{mono(host), plain(" already has a certificate, so there is nothing to order. Check it again to see it.")}, domainsQuery{})
	case errors.Is(err, service.ErrDNSNotHere):
		s.drawDomainPost(w, r, p, http.StatusConflict, sentence{mono(host), plain("'s DNS doesn't point here yet, so an order would fail again. Caravana orders the certificate on its own once it does.")}, domainsQuery{})
	case errors.As(err, &limited):
		s.drawDomainPost(w, r, p, http.StatusConflict, sentence{plain(orderIssuer(limited.Issuer) + " allows 5 failed checks per domain an hour. Try again after "), clockPart(clockOf(s.now(), limited.Until)), plain(".")}, domainsQuery{})
	case errors.As(err, &soon):
		// Every order makes Traefik retry each certificate it lacks, and each failure counts at the issuer.
		s.drawDomainPost(w, r, p, http.StatusConflict, sentence{plain("Certificates were ordered a moment ago, and each order retries every domain still waiting. Try again after "), clockPart(clockOf(s.now(), soon.Until)), plain(".")}, domainsQuery{})
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		s.log.Warn("can't order a certificate", "domain", host, "error", err)
		words := nomadRefusal(err, ", so the certificate may not have been ordered. Try again in a moment.",
			"Nomad couldn't be reached, so nothing was ordered. Try again in a moment.", "nothing was ordered")
		s.drawDomainPost(w, r, p, http.StatusBadGateway, plainS(words), domainsQuery{})
	default:
		s.serverError(w, r, "order a certificate", err)
	}
}
