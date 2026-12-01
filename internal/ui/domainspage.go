package ui

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Domains (feature 023): the workspace page /domains lists every address the
// apps answer on, each a row that opens, with the state Caravana's own checks
// last found (service.Domains: DNS against this host's addresses, and the
// certificate Traefik presents). The app's Domains page (domains.go) draws the
// same rows, filtered to the app. Both draw the Add panel (domainsadd.go).
// Nothing here dials out: the list reads the stored checks; "Check again" and
// the Add panel's "Check now" ask service.CheckDomain for a fresh one. No row,
// banner or notice holds a password or a hash: a Team-only domain shows a lock
// and nothing else.

const (
	// maxDomainBanners is how many problem banners stand above the table; the
	// rest are "and N more".
	maxDomainBanners = 3
	// checksEvery says how often a domain is checked: every minute while a domains page's stream is
	// open (service.MarkDomainsWatched), else every 15 minutes, so the clause says "while this page is open".
	checksEvery = "checks every minute while this page is open"
)

// domainsPage is the template set "domains": the list with its Add panel.
type domainsPage struct {
	pageData
	List *domainsListView
}

// domainsListView is /domains: the head, the filter, a notice or a refusal,
// the live region and the Add panel.
type domainsListView struct {
	Filter schedFilterView
	Notice sentence
	Alert  sentence
	// Once is a Team-only password just made, drawn above everything else.
	Once   *teamPasswordPanel
	Region domainsRegion
	Add    *domainAddView
}

// domainsRegion is the live region of both pages: the count line, the
// banners, the table (or the empty state) and the footer. /parts/domains draws
// it alone.
type domainsRegion struct {
	Count       string
	Banners     []domainBanner
	More        *domainMore
	Rows        []domainRowView
	Empty       *emptyView
	NoMatch     bool
	ClearHref   string
	RefreshHref string
	// Known says which hosts the page was drawn with (hostsKey). The refresh carries it back, and
	// answers out-of-band fragments while it still names the hosts there are, a whole region when
	// it doesn't.
	Known string
	// Footer is the line under the table: how often domains are checked and who issues certificates.
	Footer string
}

// hostsKey is a short name for a set of hosts, whatever their order: what a page was drawn with.
func hostsKey(rows []service.DomainView) string {
	hosts := make([]string, len(rows))
	for i, v := range rows {
		hosts[i] = v.Host
	}
	slices.Sort(hosts)
	sum := sha256.Sum256([]byte(strings.Join(hosts, "\n")))
	return hex.EncodeToString(sum[:6])
}

// domainBanner is one problem above the table: a DNS record that points
// elsewhere, or a certificate that is expiring.
type domainBanner struct {
	Host    string
	Mark    string
	Line    sentence // "`a.example.com` points at `185.199.108.153`, which isn't this host."
	Explain sentence // the fixed explanation
	Check   domainCheckForm
	// NoCheck says the person may not check the domain again (maintain on its app).
	NoCheck bool
	// Order is Try again, which stands where Check again does for a domain its issuer refused (task
	// 42f9); nil for any other banner, for a person who may not deploy the app, and while the issuer's
	// limit holds.
	Order *domainCheckForm
	// Link is where the owner goes to fix it, when it isn't Check again: an uploaded certificate's replacement.
	Link *actionLink
}

// domainMore is "and N more", linking to the first row without a banner.
type domainMore struct {
	N    int
	Href string
}

// domainCheckForm is a "Check again" post: the host, and the page to come back to.
type domainCheckForm struct {
	Action string // "/domains/<host>/check"
	App    string // the app's ID when the post comes from its page
}

// domainRowView is one domain: the summary row and its detail.
type domainRowView struct {
	Host   string
	Anchor string // "domain-<host>", the <details>'s stable id
	URL    string
	Open   bool
	// State is what a screen reader hears first: "a.example.com, live · HTTPS".
	State    string
	TeamOnly bool
	Path     string
	Pill     statusView
	// The Goes to cell: the app, then the service when the app has several, the
	// port and the environment; or, for a redirect row, the host it redirects to.
	Project, App, AppID, Service string
	Port                         string // ":8080", "" when the service has no such port
	Environment                  string
	RedirectTo                   string
	Cert                         domainCertCell
	// ShowOpen is whether the row has its open link: a DNS-elsewhere row doesn't, since the link
	// would open whatever the domain points at today.
	ShowOpen bool
	Detail   domainDetail
}

// domainCertCell is the Certificate column: "renews in 61 d", "expires in 6 d"
// (Warn), "Traefik's own" or "—". Title is the expiry date, for the hover.
type domainCertCell struct {
	Text  string
	Warn  bool
	Title string
	// Clock is a time drawn after Text ("Let's Encrypt refused: couldn't connect, " 14:20 UTC).
	Clock *clockTime
}

// domainFact is one line of the detail's facts grid. Expires and Checked are
// drawn after the value as a clock time and as a relative time; After follows them.
type domainFact struct {
	Key     string
	Value   sentence
	Failed  bool
	Expires *clockTime
	Checked *when
	After   string
}

// domainDetail is what opens under a row: the state's sentence and facts at
// the left, the Options column at the right.
type domainDetail struct {
	Host     string // the row's, for the id of its left column
	Sentence sentence
	Quiet    bool
	Facts    []domainFact
	Wide     bool // the facts' keys are 110px (live, redirect), else 90px
	// Records is the record box of a domain with no DNS record.
	Records *recordBox
	// Note is a line under the records: what Caravana does once DNS is right.
	Note  sentence
	Check *domainCheckForm
	// Order is Try again: a post that makes Traefik order the certificate again (task 42f9).
	Order   *domainCheckForm
	Link    *actionLink
	Options domainOptions
}

// domainOptions is the detail's right column: the Options form (Force HTTPS
// locked on, Team only, the www redirect, Path, Save and deploy), Remove… and,
// for a Team-only domain, New password; or, when the page can't change the
// domain, the Note that says why.
type domainOptions struct {
	Note   sentence
	Form   *domainOptionsForm
	Remove *domainRemove
	Rotate *domainRotate
}

// domainOptionsForm is the Options form of one row. It posts the row's app,
// service and the revision the page was drawn from, and Page says where to come
// back to ("app" on the app's own page).
type domainOptionsForm struct {
	Action                       string
	Host, App, Service, Revision string
	Page                         string
	TeamOnly                     bool
	// Redirect is the www switch: nil for a host that has no pair.
	Redirect *domainSwitch
	Path     formField
}

// domainSwitch is a checkbox drawn as a switch, with its words.
type domainSwitch struct {
	Label sentence
	On    bool
}

// domainRemove is the Remove… confirmation of a row: a deploy of the app
// without the host, on the revision the page was drawn from.
type domainRemove struct {
	Action, Revision, App, Service, Host, Page string
}

// domainRotate is the New password confirmation of a Team-only row.
type domainRotate struct {
	Action, App, Service, Host, Page string
}

// domainDraft is a refused Options post, drawn back in its row: what was
// typed and what is wrong with the path.
type domainDraft struct {
	Host                  string
	Path                  string
	TeamOnly, WWWRedirect bool
	PathErr               sentence
}

// teamPasswordPanel is a Team-only password just made, shown once in the
// answer of the post that made it: never in an address or a later page.
type teamPasswordPanel struct {
	Host, Password string
	// New says it replaced an older one (New password).
	New bool
	// ID is the element ID the Copy button reads, so several panels on one page each copy their
	// own; "" is team-password-value, the Domains page's one panel.
	ID string
	// DomainsHref, set where the panel isn't on the Domains page (after a template's Create),
	// links that page for New password.
	DomainsHref string
}

// CopyID is the element ID of the password's value.
func (p teamPasswordPanel) CopyID() string {
	if p.ID == "" {
		return "team-password-value"
	}
	return p.ID
}

// recordBox is the DNS records that point a host here: one group of Type, Name
// and Value per address of this host, or one A record with the words for the
// address when none is known.
type recordBox struct {
	Records []dnsRecord
}

// ---- Building the rows (pure) --------------------------------------------------------

// domainAppInfo is what a row needs of its app beyond the view: how many
// services it has, and what its Options need.
type domainAppInfo struct {
	// project is the project's display name when the app is outside Default › production, else "":
	// Goes to names it then, since two projects may each have a "web".
	project  string
	services int
	revision string
	defined  bool
	stopped  bool
}

// domainPill is the row's status: the state's mark and words. A redirect row
// names its target, and a row that isn't served says why.
func domainPill(v service.DomainView) statusView {
	info := stateInfo(v.State)
	pill := statusView{Kind: info.Mark, Word: info.Words}
	switch {
	case v.State == edge.StateNotServed && v.Stopped:
		pill.Word = "app stopped"
	case v.State == edge.StateNotServed:
		pill.Word = "not deployed"
	case v.State == edge.StateRedirect && v.RedirectOf != "":
		pill.Word = "redirects to " + v.RedirectOf
	case v.State == edge.StateUnknown && v.CheckedAt == nil:
		pill.Word = "not checked yet"
	case behindCloudflare(v):
		pill.Kind, pill.Word = "warning", "proxied, no certificate"
	case certRefused(v):
		pill.Kind, pill.Word = "failed", "certificate refused"
	}
	return pill
}

// behindCloudflare says a domain points elsewhere only because it is behind Cloudflare's proxy,
// and has no certificate of its own yet (task 3xmk): every address DNS gave that isn't this host's
// is Cloudflare's. A valid certificate would make it live (edge.StateOf), so this is the time before
// the first one, or after one ran out. Visitors reach the app through Cloudflare in its Full mode, so
// it is a warning that says how to get a certificate, never "change the record".
func behindCloudflare(v service.DomainView) bool {
	return v.State == edge.StateDNSElsewhere && v.DNS.Proxy == edge.ProxyCloudflare
}

// certRefused says the row waits for a certificate its issuer refused (task 42f9) and nothing has been
// ordered since: it needs the owner, so it counts, opens and banners like the other problems.
func certRefused(v service.DomainView) bool {
	return v.State == edge.StateCertPending && v.Order.Refused()
}

// dayCount is a duration as whole days, "6 d"; under a day is "0 d".
func dayCount(d time.Duration) string {
	return strconv.Itoa(int(d/(24*time.Hour))) + " d"
}

// certCellOf is the Certificate column of a row.
func certCellOf(now time.Time, issuerName string, v service.DomainView) domainCertCell {
	if v.State == edge.StateNotServed {
		return domainCertCell{Text: "—"}
	}
	if v.State == edge.StateCertPending {
		if cell, ok := orderCellOf(now, issuerName, v.Order); ok {
			return cell
		}
	}
	cell := certCellFor(now, v.Certificate)
	cell.Text = withIssuer(cell.Text, issuerName)
	return cell
}

// certCellFor is the Certificate column's words for a certificate: the state table's when the
// certificate has no date to give (Traefik's own, pending, unknown), else its dates.
func certCellFor(now time.Time, c edge.Certificate) domainCertCell {
	if words := stateInfo(certState(c.Status)).Cert; words != "" {
		return domainCertCell{Text: words}
	}
	title := ""
	if !c.NotAfter.IsZero() {
		title = "expires " + c.NotAfter.UTC().Format("2006-01-02 15:04 UTC")
	}
	switch c.Status {
	case edge.CertExpiring:
		left := c.NotAfter.Sub(now)
		if left <= 0 {
			return domainCertCell{Text: "expired", Warn: true, Title: title}
		}
		return domainCertCell{Text: "expires in " + dayCount(left), Warn: true, Title: title}
	case edge.CertIssued:
		if c.RenewsAt.After(now) {
			return domainCertCell{Text: "renews in " + dayCount(c.RenewsAt.Sub(now)), Title: title}
		}
		return domainCertCell{Text: "expires in " + dayCount(c.NotAfter.Sub(now)), Title: title}
	}
	return domainCertCell{Text: "—"}
}

// domainAppText is the app as a row names it: its name, which is its ID in
// Default › production.
func domainAppText(v service.DomainView) string {
	if v.AppName != "" {
		return v.AppName
	}
	return v.App
}

// seenElsewhere are the addresses DNS answered that aren't this host's (all of
// them when every one is), as "A · 185.199.108.153" parts.
func seenElsewhere(d edge.DNS) []string {
	var out, all []string
	for _, a := range d.Seen {
		typ := "A"
		if a.Is6() {
			typ = "AAAA"
		}
		all = append(all, typ+" · "+a.String())
		if !slices.Contains(d.Expected, a) {
			out = append(out, typ+" · "+a.String())
		}
	}
	if len(out) == 0 {
		return all
	}
	return out
}

// addressesOf are the bare addresses seenElsewhere names, for a sentence.
func addressesOf(typed []string) string {
	out := make([]string, len(typed))
	for i, s := range typed {
		_, addr, _ := strings.Cut(s, " · ")
		out[i] = addr
	}
	return strings.Join(out, ", ")
}

// expectedText is "A · 203.0.113.1" for each of this host's addresses, or the
// words for one when none is known.
func expectedText(d edge.DNS) string {
	var out []string
	for _, a := range d.Expected {
		typ := "A"
		if a.Is6() {
			typ = "AAAA"
		}
		out = append(out, typ+" · "+a.String())
	}
	if len(out) == 0 {
		return "A · " + hostIPWords
	}
	return strings.Join(out, ", ")
}

// checkedWhen is when a check ran, as a relative time: "40 s ago" under a
// minute, then whenOf's words.
func checkedWhen(now time.Time, t *time.Time) when {
	w := whenOf(now, t, "not yet")
	if t != nil {
		if d := now.Sub(*t); d >= 0 && d < time.Minute {
			w.Text = strconv.Itoa(int(d/time.Second)) + " s ago"
		}
	}
	return w
}

// dnsFactText is the DNS fact of a live row: "A → 203.0.113.1", or the status
// in words when nothing was seen.
func dnsFactText(d edge.DNS) string {
	var out []string
	for _, a := range d.Seen {
		typ := "A"
		if a.Is6() {
			typ = "AAAA"
		}
		out = append(out, typ+" → "+a.String())
	}
	if len(out) > 0 {
		return strings.Join(out, ", ") + proxyNote(d)
	}
	switch d.Status {
	case edge.DNSNone:
		return "no record"
	case edge.DNSOK:
		return "points here"
	}
	return "couldn't check"
}

// proxyNote is what a live row's DNS fact adds when the addresses aren't this host's (the
// certificate says they are in front of it): information, not a failure. "" for DNS that
// isn't elsewhere.
func proxyNote(d edge.DNS) string {
	if d.Status != edge.DNSElsewhere || !d.Fronted() {
		return ""
	}
	if d.Proxy == edge.ProxyCloudflare {
		return " · Cloudflare's proxy"
	}
	return " · a proxy or CDN in front of this host"
}

// alsoHere says DNS answers this host's own address beside one that is neither this host's nor a
// proxy's: some visitors reach another host, so the record to that host is the one to remove.
func alsoHere(d edge.DNS) bool {
	return d.Status == edge.DNSElsewhere && !d.Fronted()
}

// foreignAddrs are the addresses DNS answered that aren't this host's.
func foreignAddrs(d edge.DNS) []netip.Addr {
	var out []netip.Addr
	for _, a := range d.Seen {
		if !slices.ContainsFunc(d.Expected, func(e netip.Addr) bool { return e.Unmap() == a.Unmap() }) {
			out = append(out, a)
		}
	}
	return out
}

// recordWord is "record", or "records" when more than one foreign address is to be removed.
func recordWord(d edge.DNS) string {
	if len(foreignAddrs(d)) > 1 {
		return "records"
	}
	return "record"
}

// removeBoxFor is the record box of a half-pointed host: one record per address that isn't this
// host's, the ones to remove where the owner manages DNS.
func removeBoxFor(host string, d edge.DNS) recordBox {
	name := service.DNSRecordName(host)
	var box recordBox
	for _, a := range foreignAddrs(d) {
		typ := "A"
		if a.Is6() {
			typ = "AAAA"
		}
		box.Records = append(box.Records, dnsRecord{Type: typ, Name: name, Value: a.String(), Known: true})
	}
	return box
}

// expectedTexts are this host's own addresses as the "A · 203.0.113.1" parts addressesOf reads.
func expectedTexts(d edge.DNS) []string {
	out := make([]string, len(d.Expected))
	for i, a := range d.Expected {
		typ := "A"
		if a.Is6() {
			typ = "AAAA"
		}
		out[i] = typ + " · " + a.String()
	}
	return out
}

// certFact is the certificate fact of a live row: "Let's Encrypt · renews in
// 61 d" and the expiry as a clock time. An uploaded certificate says "uploaded: <subject>"
// instead (nothing renews it); issuerName is the installation's issuer for the pending words.
func certFact(now time.Time, issuerName string, c edge.Certificate, uploaded *service.UploadedRef) domainFact {
	f := domainFact{Key: "certificate"}
	issuer := c.Issuer
	if issuer == "" {
		issuer = "unknown issuer"
	}
	switch c.Status {
	case edge.CertIssued, edge.CertExpiring:
		words, sep := issuer, " · expires "
		if uploaded != nil {
			words, sep = "uploaded: "+uploaded.Subject, ", expires "
		} else if c.RenewsAt.After(now) {
			words += " · renews in " + dayCount(c.RenewsAt.Sub(now))
		}
		f.Value = plainS(words + sep)
		f.Expires = new(clockOf(now, c.NotAfter))
	case edge.CertSelf:
		f.Value = plainS(edge.TraefikOwn)
	case edge.CertPending:
		f.Value = plainS(withIssuer("waiting for Let's Encrypt", issuerName))
	case edge.CertError:
		f.Value = plainS("the handshake failed")
	default:
		f.Value = plainS("—")
	}
	return f
}

// domainDetailOf builds what opens under a row, by its state. box is the
// record box for this host (used when DNS has no record); opts its Options column.
//
// banner says the row's problem banner is on the page, which already says what is wrong and holds
// Check again: the detail then says it once, with the fix. A DNS-elsewhere row leads with the record
// to change it to, and keeps what DNS says now and the last check; an expiring one keeps its facts.
func domainDetailOf(now time.Time, issuerName string, v service.DomainView, box recordBox, check domainCheckForm, opts domainOptions, banner bool) domainDetail {
	d := domainStateDetail(now, issuerName, v, box, check, opts, banner)
	if v.Record != nil {
		// Caravana made this domain's record (feature 048): the fact comes with every state.
		how := "direct"
		if v.Record.Proxied {
			how = "proxied"
		}
		d.Facts = append(d.Facts, domainFact{Key: "DNS record", Value: sentence{plain("made by Caravana in "), mono(v.Record.Zone), plain(" (Cloudflare, " + how + ")")}})
		d.Wide = true
	}
	return d
}

// domainStateDetail is domainDetailOf's part that depends on the state alone.
func domainStateDetail(now time.Time, issuerName string, v service.DomainView, box recordBox, check domainCheckForm, opts domainOptions, banner bool) domainDetail {
	d := domainDetail{Host: v.Host, Options: opts}
	appName := domainAppText(v)
	checked := checkedWhen(now, v.CheckedAt)
	switch {
	case behindCloudflare(v):
		return cloudflareDetail(d, now, issuerName, v, check, checked, banner)
	case v.State == edge.StateDNSElsewhere && banner:
		seen := seenElsewhere(v.DNS)
		if alsoHere(v.DNS) {
			remove := removeBoxFor(v.Host, v.DNS)
			d.Sentence = plainS("Remove this record:")
			if len(remove.Records) > 1 {
				d.Sentence = plainS("Remove these records:")
			}
			d.Records = &remove
			d.Facts = []domainFact{
				{Key: "now", Value: plainS(strings.Join(seen, ", ")), Failed: true},
				{Key: "keep", Value: plainS(expectedText(v.DNS))},
				{Key: "last check", Checked: &checked, After: " · " + checksEvery},
			}
			return d
		}
		d.Sentence = plainS("Change the record to:")
		d.Records = &box
		d.Note = dnsOrderNote(issuerName)
		d.Facts = []domainFact{
			{Key: "now", Value: plainS(strings.Join(seen, ", ")), Failed: true},
			{Key: "last check", Checked: &checked, After: " · " + checksEvery},
		}
		return d
	case v.State == edge.StateCertExpiring && banner:
		d.Wide = true
		d.Facts = []domainFact{
			certFact(now, issuerName, v.Certificate, v.Uploaded),
			{Key: "DNS", Value: plainS(dnsFactText(v.DNS))},
			{Key: "checked", Checked: &checked},
		}
		return d
	}
	switch v.State {
	case edge.StateDNSElsewhere:
		seen := seenElsewhere(v.DNS)
		if alsoHere(v.DNS) {
			word := recordWord(v.DNS)
			d.Sentence = sentence{plain("The domain points here and at "), mono(addressesOf(seen)), plain(", which isn't this host: some visitors reach that host instead of "), mono(appName), plain(". Remove the " + word + " where you manage DNS.")}
			d.Facts = []domainFact{
				{Key: "now", Value: plainS(strings.Join(seen, ", ")), Failed: true},
				{Key: "keep", Value: plainS(expectedText(v.DNS))},
				{Key: "last check", Checked: &checked, After: " · " + checksEvery},
			}
			d.Check = &check
			break
		}
		d.Sentence = sentence{plain("The domain points at "), mono(addressesOf(seen)), plain(", which isn't this host. Until it changes, caravana can't get a certificate and visitors won't reach "), mono(appName), plain(".")}
		d.Facts = []domainFact{
			{Key: "now", Value: plainS(strings.Join(seen, ", ")), Failed: true},
			{Key: "should be", Value: plainS(expectedText(v.DNS))},
			{Key: "last check", Checked: &checked, After: " · " + checksEvery},
		}
		d.Note = dnsOrderNote(issuerName)
		d.Check = &check
	case edge.StateCertExpiring:
		d.Sentence = plainS(expiringSentence(now, v.Certificate, v.Uploaded != nil) + " " + expiringExplain(issuerName, v.Uploaded != nil))
		d.Check = &check
		if v.Uploaded != nil {
			d.Link = &actionLink{Label: "Upload a replacement", Href: "/settings/certificates"}
		}
	case edge.StateCertPending:
		return certPendingDetail(d, now, issuerName, v, check, checked, banner)
	case edge.StateSelfSigned:
		d.Sentence, d.Quiet = plainS(withIssuer(stateInfo(v.State).Sentence, issuerName)), true
	case edge.StateDNSNone:
		d.Sentence = plainS("No DNS record yet. Add this record where you manage DNS:")
		d.Records = &box
		d.Note = dnsOrderNote(issuerName)
		d.Check = &check
	case edge.StateLive, edge.StateRedirect:
		router := sentence{mono(v.Router)}
		if v.Router != v.App+"-"+v.Service {
			router = append(router, plain(" (its own, for its options)"))
		}
		d.Wide = true
		d.Facts = []domainFact{
			certFact(now, issuerName, v.Certificate, v.Uploaded),
			{Key: "DNS", Value: plainS(dnsFactText(v.DNS))},
			{Key: "router", Value: router},
			{Key: "checked", Checked: &checked},
		}
	case edge.StateNotServed:
		href := "/apps/" + url.PathEscape(v.App)
		if v.Stopped {
			d.Sentence = plainS("The app is stopped: start it to serve this domain.")
			d.Link = &actionLink{Label: "Open " + appName, Href: href}
		} else {
			d.Sentence = plainS("Nothing is deployed yet.")
			d.Link = &actionLink{Label: "Deploy " + appName, Href: href + "/deployments"}
		}
		d.Quiet = true
	default: // unknown
		if v.CheckedAt == nil {
			d.Sentence = plainS("Not checked yet. Checks run every minute while this page is open.")
		} else {
			d.Sentence = plainS("The last check couldn't tell: the resolvers didn't answer, or Traefik's edge didn't present a certificate.")
			d.Wide = true
			d.Facts = []domainFact{{Key: "checked", Checked: &checked, After: " · " + checksEvery}}
		}
		d.Quiet = true
		d.Check = &check
	}
	return d
}

// cloudflareDetail is the detail of a domain behind Cloudflare's proxy with no certificate of its
// own (behindCloudflare): what that means, and the two ways to give it one. The issuer's way says
// what to check, not what is wrong: Caravana can't see Cloudflare's settings. Under a banner the
// banner says the first part, so the detail starts at the two ways.
func cloudflareDetail(d domainDetail, now time.Time, issuerName string, v service.DomainView, check domainCheckForm, checked when, banner bool) domainDetail {
	intro := sentence{plain("Two ways to give it a certificate:")}
	if !banner {
		intro = sentence{mono(v.Host), plain(" is behind Cloudflare's proxy and has no certificate of its own yet. Visitors reach "),
			mono(domainAppText(v)), plain(" through Cloudflare while its SSL/TLS mode is Full, but Cloudflare can't verify the connection to this host. Two ways to give it a certificate:")}
	}
	d.Sentence = intro
	d.Wide = true
	// What the issuer said, when it said no, or the way to ask it again; both end at Try again.
	alreadySet := domainFact{Key: "already set", Value: plainS(withIssuer("if both already are, Let's Encrypt's first try may have failed before DNS pointed here, and Traefik doesn't try again on its own: press Try again.", issuerName))}
	switch {
	case v.Order.Refused():
		alreadySet = domainFact{Key: "refused", Value: join(refusalSentence(now, issuerName, v.Order), plainS(" Once both are set, press Try again."))}
	case v.Order.Ordering():
		alreadySet = domainFact{Key: "ordering", Value: orderingSentence(now, v.Order)}
	}
	d.Facts = []domainFact{
		// The key names the issuer; the value starts at what to do.
		{Key: strings.ToLower(withIssuer("Let's Encrypt", issuerName)), Value: sentence{
			plain("set Cloudflare's SSL/TLS mode to Full, and check that nothing redirects "),
			mono("http://" + v.Host + "/.well-known/acme-challenge/"),
			plain(" to https (Always Use HTTPS, a redirect rule). Renewals take the same path."),
		}},
		{Key: "upload", Value: sentence{
			plain("a Cloudflare origin certificate that covers "), mono(v.Host),
			plain(" in Settings › Certificates, then set the SSL/TLS mode to Full (strict). It lasts for years, and the proxy stays on."),
		}},
		alreadySet,
		{Key: "now", Value: plainS(strings.Join(seenElsewhere(v.DNS), ", ") + " · Cloudflare's proxy")},
		{Key: "last check", Checked: &checked, After: " · " + checksEvery},
	}
	d.Check = &check
	d.Order = orderFormFor(now, v, check)
	d.Link = &actionLink{Label: "Upload a certificate", Href: "/settings/certificates"}
	return d
}

// expiringSentence is "The certificate expires in 6 days and hasn't been
// renewed." (or "expired … ago"). An uploaded certificate is never renewed, so it says only when.
func expiringSentence(now time.Time, c edge.Certificate, uploaded bool) string {
	left := c.NotAfter.Sub(now)
	if left <= 0 {
		if uploaded {
			return "The uploaded certificate expired " + relative(now, c.NotAfter) + "."
		}
		return "The certificate expired " + relative(now, c.NotAfter) + " and hasn't been renewed."
	}
	if uploaded {
		return "The uploaded certificate expires in " + plural(int(left/(24*time.Hour)), "day") + "."
	}
	return "The certificate expires in " + plural(int(left/(24*time.Hour)), "day") + " and hasn't been renewed."
}

// expiringExplain says why an expiring certificate needs the owner: the issuer renews 30 days
// before the end, so a renewal has been failing; nothing renews an uploaded certificate.
func expiringExplain(issuerName string, uploaded bool) string {
	if uploaded {
		return "Nothing renews an uploaded certificate: upload its replacement in Settings › Certificates."
	}
	return withIssuer("Let's Encrypt renews 30 days before expiry, so renewal has been failing: check that DNS points here and that port 80 reaches this host.", issuerName)
}

// bannerOf is the banner of a problem row; ok is false for a row that has none.
func bannerOf(now time.Time, issuerName string, v service.DomainView, check domainCheckForm) (domainBanner, bool) {
	b := domainBanner{Host: v.Host, Mark: stateInfo(v.State).Mark, Check: check}
	switch {
	case behindCloudflare(v):
		b.Mark = "warning"
		b.Line = sentence{mono(v.Host), plain(" is behind Cloudflare's proxy and has no certificate of its own yet.")}
		ways := withIssuer(" through Cloudflare while its SSL/TLS mode is Full, but Cloudflare can't verify the connection to this host. Let Let's Encrypt reach it, or upload a Cloudflare origin certificate.", issuerName)
		b.Explain = sentence{plain("Visitors reach "), mono(domainAppText(v)), plain(ways)}
		b.Link = &actionLink{Label: "Upload a certificate", Href: "/settings/certificates"}
	case v.State == edge.StateDNSElsewhere:
		if alsoHere(v.DNS) {
			addrs := addressesOf(seenElsewhere(v.DNS))
			word := recordWord(v.DNS)
			b.Line = sentence{mono(v.Host), plain(" points here and at "), mono(addrs), plain(": remove the " + word + " to "), mono(addrs), plain(".")}
			b.Explain = sentence{plain("Some visitors reach that host instead of "), mono(domainAppText(v)), plain(", and the certificate may fail to renew. Remove the " + word + " where you manage DNS.")}
			break
		}
		b.Line = sentence{mono(v.Host), plain(" points at "), mono(addressesOf(seenElsewhere(v.DNS))), plain(", which isn't this host.")}
		b.Explain = sentence{plain("Until it changes, caravana can't get a certificate and visitors won't reach "), mono(domainAppText(v)), plain(". Change the record where you manage DNS.")}
	case certRefused(v):
		b.Mark = "failed"
		b.Line = sentence{mono(v.Host), plain(" has no certificate: " + orderIssuer(issuerName) + " refused it at "), clockPart(clockOf(now, v.Order.LastError.At)), plain(".")}
		b.Explain = refusalAdvice(now, v.Order)
		b.Order = orderFormFor(now, v, check)
	case v.State == edge.StateCertExpiring:
		left := v.Certificate.NotAfter.Sub(now)
		tail := " and hasn't been renewed."
		if v.Uploaded != nil {
			tail = "."
		}
		if left <= 0 {
			b.Line = sentence{mono(v.Host), plain(" expired " + relative(now, v.Certificate.NotAfter) + tail)}
		} else {
			b.Line = sentence{mono(v.Host), plain(" expires in " + plural(int(left/(24*time.Hour)), "day") + tail)}
		}
		b.Explain = plainS(expiringExplain(issuerName, v.Uploaded != nil))
		if v.Uploaded != nil {
			b.Link = &actionLink{Label: "Upload a replacement", Href: "/settings/certificates"}
		}
	default:
		return domainBanner{}, false
	}
	return b, true
}

// domainsCount is the count line: "12 domains · 2 need you · 1 getting a
// certificate", or "· all healthy" when every row is live or redirects.
func domainsCount(rows []service.DomainView) string {
	needs, pending, fine := 0, 0, 0
	for _, v := range rows {
		switch {
		case certRefused(v):
			needs++
		case stateInfo(v.State).Mark == "failed", stateInfo(v.State).Mark == "warning":
			needs++
		case stateInfo(v.State).Mark == "rolling":
			pending++
		}
		if v.State == edge.StateLive || v.State == edge.StateRedirect {
			fine++
		}
	}
	parts := []string{plural(len(rows), "domain")}
	switch {
	case needs == 1:
		parts = append(parts, "1 needs you")
	case needs > 1:
		parts = append(parts, strconv.Itoa(needs)+" need you")
	}
	if pending > 0 {
		parts = append(parts, strconv.Itoa(pending)+" getting a certificate")
	}
	if len(rows) > 0 && fine == len(rows) {
		parts = append(parts, "all healthy")
	}
	return strings.Join(parts, " · ")
}

// domainProblem says a row's state needs the owner: it opens by itself.
func domainProblem(v service.DomainView) bool {
	m := stateInfo(v.State).Mark
	return m == "failed" || m == "warning" || certRefused(v)
}

// domainAnchor is a row's element id.
func domainAnchor(host string) string { return "domain-" + host }

// domainHref is the page a domain's row is on, opened.
func domainHref(host string) string {
	return "/domains?open=" + url.QueryEscape(host) + "#" + domainAnchor(host)
}

// redirectSwitchOf is the www switch of a host: "Redirect `example.com` here" on
// a www host, "Redirect `www.example.com` here" on an apex, the pair always
// being what redirects. nil for a host that has no pair.
func redirectSwitchOf(host string, on bool) *domainSwitch {
	pair := app.Domain{Host: host}.RedirectPair()
	if pair == "" {
		return nil
	}
	return &domainSwitch{Label: sentence{plain("Redirect "), mono(pair), plain(" here")}, On: on}
}

// domainOptionsOf is the Options column of a row: the form, Remove… and New
// password for a domain of an app the page can change, or why it can't. appPage
// says the row is drawn on the app's own page, so a post comes back to it. draft
// is a refused post to draw back in its row (nil for none).
func domainOptionsOf(v service.DomainView, info domainAppInfo, appPage bool, draft *domainDraft) domainOptions {
	switch {
	case v.RedirectOf != "":
		return domainOptions{Note: sentence{plain("Redirects to "), mono(v.RedirectOf), plain(". Change it on that domain's row.")}}
	case info.stopped:
		return domainOptions{Note: plainS(appStoppedText)}
	case !info.defined || info.revision == "":
		return domainOptions{}
	}
	base := "/domains/" + url.PathEscape(v.Host)
	page := ""
	if appPage {
		page = "app"
	}
	form := &domainOptionsForm{Action: base + "/options", Host: v.Host, App: v.App, Service: v.Service, Revision: info.revision,
		Page: page, TeamOnly: v.TeamOnly, Redirect: redirectSwitchOf(v.Host, v.WWWRedirect),
		Path: formField{ID: "domain-path-" + v.Host, Value: v.Path}}
	if draft != nil && draft.Host == v.Host {
		form.TeamOnly, form.Path.Value, form.Path.Error = draft.TeamOnly, draft.Path, draft.PathErr
		if form.Redirect != nil {
			form.Redirect.On = draft.WWWRedirect
		}
	}
	opts := domainOptions{Form: form,
		Remove: &domainRemove{Action: base + "/remove", Revision: info.revision, App: v.App, Service: v.Service, Host: v.Host, Page: page}}
	if v.TeamOnly {
		opts.Rotate = &domainRotate{Action: base + "/team-password", App: v.App, Service: v.Service, Host: v.Host, Page: page}
	}
	return opts
}

// redirectsUnderTargets moves each redirect row (the other half of a www pair)
// to directly under the row of the host it redirects to, so a pair reads
// together; the rest keep the service's order (problems first, then by host).
// A redirect whose target isn't in the list stays where it was.
func redirectsUnderTargets(list []service.DomainView) []service.DomainView {
	// A target that is itself a redirect keeps its place, so nothing hangs under a moved row.
	moves := func(v service.DomainView) bool { return v.RedirectOf != "" && v.RedirectOf != v.Host }
	targets := make(map[string]bool, len(list))
	for _, v := range list {
		if !moves(v) {
			targets[v.Host] = true
		}
	}
	under := map[string][]service.DomainView{}
	out := make([]service.DomainView, 0, len(list))
	for _, v := range list {
		if moves(v) && targets[v.RedirectOf] {
			under[v.RedirectOf] = append(under[v.RedirectOf], v)
			continue
		}
		out = append(out, v)
	}
	if len(under) == 0 {
		return list
	}
	sorted := make([]service.DomainView, 0, len(list))
	for _, v := range out {
		sorted = append(sorted, v)
		if !moves(v) {
			sorted = append(sorted, under[v.Host]...)
		}
	}
	return sorted
}

// domainViewsOf builds the rows and banners from the service's list (already
// sorted). open is the host the address asks to open ("" for none): without
// it, the first row whose state needs the owner opens by itself. appPage says
// the rows are drawn on the app's own page, so Check again comes back there.
// draft is a refused Options post, drawn back in its row.
func domainViewsOf(now time.Time, issuerName string, list []service.DomainView, apps map[string]domainAppInfo, box func(host string) recordBox, open string, appPage bool, draft *domainDraft) ([]domainRowView, []domainBanner, *domainMore) {
	explicit := open != "" && slices.ContainsFunc(list, func(v service.DomainView) bool { return v.Host == open })
	var rows []domainRowView
	var banners []domainBanner
	var more *domainMore
	opened := false
	for _, v := range list {
		info := apps[v.App]
		check := domainCheckForm{Action: "/domains/" + url.PathEscape(v.Host) + "/check"}
		if appPage {
			check.App = v.App
		}
		pill := domainPill(v)
		row := domainRowView{Host: v.Host, Anchor: domainAnchor(v.Host), URL: "https://" + v.Host + v.Path,
			State: v.Host + ", " + pill.Word, TeamOnly: v.TeamOnly, Path: v.Path, Pill: pill,
			Project: info.project, App: domainAppText(v), AppID: v.App, Environment: v.Environment, RedirectTo: v.RedirectOf,
			Cert: certCellOf(now, issuerName, v), ShowOpen: v.State != edge.StateDNSElsewhere || behindCloudflare(v)}
		if row.Environment == "" {
			row.Environment = app.DefaultEnvironment
		}
		if info.services > 1 {
			row.Service = v.Service
		}
		if v.ContainerPort > 0 {
			row.Port = ":" + strconv.Itoa(v.ContainerPort)
		}
		switch {
		case explicit:
			row.Open = v.Host == open
		case !opened && domainProblem(v):
			row.Open, opened = true, true
		}
		b, hasBanner := bannerOf(now, issuerName, v, check)
		row.Detail = domainDetailOf(now, issuerName, v, box(v.Host), check, domainOptionsOf(v, info, appPage, draft), hasBanner && len(banners) < maxDomainBanners)
		if hasBanner {
			if len(banners) < maxDomainBanners {
				banners = append(banners, b)
			} else if more == nil {
				more = &domainMore{N: 1, Href: "#" + row.Anchor}
			} else {
				more.N++
			}
		}
		rows = append(rows, row)
	}
	return rows, banners, more
}

// ---- Loading --------------------------------------------------------------------------

// domainsQuery is what ?project=, ?app= and ?open= ask for.
type domainsQuery struct {
	Project, App, Open string
	// Once and Draft are never read from the address: a post's answer sets them, to draw a
	// password once and a refused Options form back in its row.
	Once  *teamPasswordPanel
	Draft *domainDraft
}

func domainsQueryOf(q url.Values) domainsQuery {
	return domainsQuery{Project: strings.TrimSpace(q.Get("project")), App: strings.TrimSpace(q.Get("app")), Open: strings.TrimSpace(q.Get("open"))}
}

// filterQuery is the query string of the filter alone ("" for none).
func (q domainsQuery) filterQuery() string {
	return schedulesQuery{Project: q.Project, App: q.App}.filterQuery()
}

// recordBoxFor is the record box of a host with this host's addresses: an A
// record per IPv4 and an AAAA per IPv6 address, or one A record with the
// words for the address when none is known.
func recordBoxFor(host string, addrs []string) recordBox {
	name := service.DNSRecordName(host)
	var box recordBox
	for _, a := range addrs {
		typ := "A"
		if strings.Contains(a, ":") {
			typ = "AAAA"
		}
		box.Records = append(box.Records, dnsRecord{Type: typ, Name: name, Value: a, Known: true})
	}
	if len(box.Records) == 0 {
		box.Records = []dnsRecord{{Type: "A", Name: name, Value: hostIPWords}}
	}
	return box
}

// hostAddressTexts are this host's public addresses as text.
func (s *server) hostAddressTexts(ctx context.Context) []string {
	var out []string
	for _, a := range s.svc.HostAddresses(ctx) {
		out = append(out, a.String())
	}
	return out
}

// loadDomains reads the domains the filter keeps and builds the region. empty
// is the empty state to draw when there are none and no filter is set;
// appPage is domainViewsOf's. A filter that names no project or app is "No
// domain matches".
func (s *server) loadDomains(ctx context.Context, q domainsQuery, empty emptyView, appPage bool) (domainsRegion, error) {
	refresh := url.Values{}
	if q.Project != "" {
		refresh.Set("project", q.Project)
	}
	if q.App != "" {
		refresh.Set("app", q.App)
	}
	if appPage {
		refresh.Set("page", "app")
	}
	region := domainsRegion{RefreshHref: "/parts/domains"}
	if len(refresh) > 0 {
		region.RefreshHref += "?" + refresh.Encode()
	}
	list, err := s.svc.Domains(ctx, service.DomainFilter{App: q.App, Project: q.Project})
	switch {
	case errors.Is(err, service.ErrProjectNotFound), errors.Is(err, store.ErrNotFound):
		region.Count, region.NoMatch, region.ClearHref = plural(0, "domain"), true, "/domains"
		return region, nil
	case err != nil:
		return domainsRegion{}, err
	}
	list = redirectsUnderTargets(list)
	sums, err := s.svc.ListApps(ctx)
	if err != nil {
		return domainsRegion{}, err
	}
	pl, err := s.loadPlaces(ctx)
	if err != nil {
		return domainsRegion{}, err
	}
	apps := make(map[string]domainAppInfo, len(sums))
	for _, sum := range sums {
		info := domainAppInfo{services: len(sum.App.Services), revision: sum.Revision, defined: sum.App.Defined(),
			stopped: sum.StoppedAt != nil}
		if p := sum.Place; p.Project != "" && (p.Project != app.DefaultProject || p.Environment != app.DefaultEnvironment) {
			info.project = pl.display(p.Project)
		}
		apps[sum.App.ID] = info
	}
	// This host's addresses are read only when a row draws the record box.
	var addrs []string
	if slices.ContainsFunc(list, func(v service.DomainView) bool {
		return v.State == edge.StateDNSNone || v.State == edge.StateDNSElsewhere
	}) {
		addrs = s.hostAddressTexts(ctx)
	}
	box := func(host string) recordBox { return recordBoxFor(host, addrs) }

	region.Known = hostsKey(list)
	region.Count = domainsCount(list)
	issuer, err := s.svc.IssuerName(ctx)
	if err != nil {
		return domainsRegion{}, err
	}
	region.Rows, region.Banners, region.More = domainViewsOf(s.now(), issuer, list, apps, box, q.Open, appPage, q.Draft)
	if !s.svc.OrdersCertificates() {
		// Without a certificate resolver nothing orders a certificate (the lab, --acme none): no row
		// may promise one once DNS is right.
		for i := range region.Rows {
			region.Rows[i].Detail.Note = nil
		}
	}
	region.Footer = domainsFooter(issuer, list)
	s.gateDomainRows(ctx, &region)
	if len(list) == 0 {
		if q.filterQuery() != "" && !appPage {
			region.NoMatch, region.ClearHref = true, "/domains"
		} else {
			region.Empty = &empty
		}
	}
	return region, nil
}

// domainsFooter is the line under the table. Uploaded certificates are known from the rows that
// present one (a member may see Domains but not the uploads themselves).
func domainsFooter(issuerName string, list []service.DomainView) string {
	line := "Checks run every minute while this page is open, and every 15 minutes otherwise. Certificates come from " + withIssuerOrDefault(issuerName) + " and renew by themselves"
	if slices.ContainsFunc(list, func(v service.DomainView) bool { return v.Uploaded != nil }) {
		line += ", or from the certificates uploaded in Settings"
	}
	return line + "."
}

// withIssuerOrDefault is the issuer's name, Let's Encrypt when the installation names none.
func withIssuerOrDefault(issuerName string) string {
	return withIssuer(letsEncrypt, issuerName)
}

// domainsEmpty is /domains' empty state.
var domainsEmpty = emptyView{Title: "No domains yet.", Text: "Give an app a domain and HTTPS is set up for it.",
	ActionLabel: "Add domain", ActionHref: "#add"}

// ---- Handlers -------------------------------------------------------------------------

// showDomains answers GET /domains.
func (s *server) showDomainsPage(w http.ResponseWriter, r *http.Request, session string) {
	q := domainsQueryOf(r.URL.Query())
	add, err := s.addPanelFor(r.Context(), r, q.App, "")
	if err != nil {
		s.serverError(w, r, "draw the add form", err)
		return
	}
	s.renderDomains(w, r, http.StatusOK, q, nil, add)
}

// renderDomains draws /domains with a refusal (nil for none) and the Add panel
// (nil draws a fresh one).
func (s *server) renderDomains(w http.ResponseWriter, r *http.Request, status int, q domainsQuery, alert sentence, add *domainAddView) {
	ctx := r.Context()
	if add == nil {
		var err error
		if add, err = s.domainAddFor(ctx, domainAddInput{App: q.App}, ""); err != nil {
			s.serverError(w, r, "draw the add form", err)
			return
		}
	}
	region, err := s.loadDomains(ctx, q, domainsEmpty, false)
	if err != nil {
		s.serverError(w, r, "list domains", err)
		return
	}
	filter, err := s.schedulesFilterOf(ctx, schedulesQuery{Project: q.Project, App: q.App})
	if err != nil {
		s.serverError(w, r, "list apps", err)
		return
	}
	head, err := s.shellPage(r, "Domains", navDomains, crumb{Label: "Domains"})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	head.LiveURL = "/live?watch=domains"
	if !s.mayCreateApps(r.Context(), head.Who) { // adding a domain changes an app: the configure level somewhere (feature 053)
		add = nil
	}
	s.render(w, status, "domains", domainsPage{pageData: head, List: &domainsListView{Filter: filter, Alert: alert, Once: q.Once, Region: region, Add: add}})
}

// partDomains answers GET /parts/domains: the count line, the banners, the
// table and the footer, with the filter of the page (?page=app: the app's own
// page, whose empty state and Check again differ).
func (s *server) partDomains(w http.ResponseWriter, r *http.Request, session string) {
	q := domainsQueryOf(r.URL.Query())
	q.Open = ""
	appPage := r.URL.Query().Get("page") == "app" && q.App != ""
	empty := domainsEmpty
	if appPage {
		empty = appDomainsEmpty(false)
	}
	region, err := s.loadDomains(r.Context(), q, empty, appPage)
	if err != nil {
		s.log.Error("list domains", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	// The refresh swaps by id, so the Options form, Remove…, New password and the Add panel are
	// never replaced under the owner's hands. Only when the hosts on the page are no longer the
	// hosts there are does it answer the whole region, which htmx swaps in (HX-Reswap) over the
	// page's own "none"; console.js keeps the rows that were open, open.
	if r.URL.Query().Get("known") == region.Known {
		s.renderPart(w, "domains", "domains-oob", region)
		return
	}
	w.Header().Set("HX-Reswap", "innerHTML")
	s.renderPart(w, "domains", "domains-region", region)
}

// checkDomainAgain answers POST /domains/{host}/check: the host is checked
// now, and the page it came from is drawn again with its row open.
func (s *server) checkDomainAgain(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	host := r.PathValue("host")
	if !s.readForm(w, r) {
		return
	}
	_, err := s.svc.CheckDomain(ctx, host, "")
	var fieldErr *app.FieldError
	switch {
	case errors.As(err, &fieldErr):
		s.message(w, r, http.StatusUnprocessableEntity, "Not a domain", fmt.Sprintf("%q is not a domain caravana can check.", host), "Go back to Domains and try again.")
		return
	case err != nil:
		s.serverError(w, r, "check a domain", err)
		return
	}
	back := domainHref(host)
	if id := strings.TrimSpace(r.PostForm.Get("app")); id != "" {
		if _, err := s.svc.GetApp(ctx, id); err == nil {
			back = "/apps/" + url.PathEscape(id) + "/domains?open=" + url.QueryEscape(host) + "#" + domainAnchor(host)
		}
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// gateDomainRows takes from the rows what the person may not do (feature 053): a row of an app they
// may not maintain keeps its state and loses Options, Remove, New password and Check again, and says
// why where the Options were.
func (s *server) gateDomainRows(ctx context.Context, region *domainsRegion) {
	maintains, deploys := map[string]bool{}, map[string]bool{}
	for i := range region.Rows {
		row := &region.Rows[i]
		// Try again orders a certificate: the level that deploys the app (task 42f9).
		if deploys[row.Host] = s.can(ctx, "deploy", row.AppID); !deploys[row.Host] {
			row.Detail.Order = nil
		}
		ok := s.can(ctx, "maintain", row.AppID)
		maintains[row.Host] = ok
		if ok {
			continue
		}
		row.Detail.Options = domainOptions{Note: plainS("Your role here is to look: changing a domain is for people who maintain this app.")}
		row.Detail.Check = nil
	}
	for i := range region.Banners {
		if ok, known := maintains[region.Banners[i].Host]; known && !ok {
			region.Banners[i].NoCheck = true
		}
		if ok, known := deploys[region.Banners[i].Host]; known && !ok {
			region.Banners[i].Order = nil
		}
	}
}
