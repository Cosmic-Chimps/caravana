package ui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/hostos"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// The Operator server page (feature 027, page 2): /ops/servers/{name}, the one host with its
// numbers, the copies on it, its facts and what happened to it lately. It reads only
// internal/service. The numbers and the room sentence are 025's own functions (the meters, the
// room), so this page and Monitoring never disagree; what is new here is the head, the copies
// with their use against their reservation, the facts and the server's own history.
//
// Since feature 031 the page works for every server of the cluster: the numbers, the copies and the
// facts are the named server's, /ops/servers is the list (servers.go), and a server that is down has
// a banner and the link to remove it (contracts/page-servers.md). The server Caravana runs on keeps
// everything it had; another server has no operating-system block, because Caravana reads the
// operating system of the machine it runs on only.

// srvRecentLimit is how many entries "Recent on this server" lists.
const srvRecentLimit = 8

// ---- what the page draws ----------------------------------------------------------------------

// opsServerPage is the whole page. Missing is set for a name that isn't the server's: the page
// then draws the 404 sentence instead of the head and the body.
type opsServerPage struct {
	pageData
	Name string
	// PartHref is the body's refresh route; empty for a host not read yet, whose name isn't known.
	PartHref string
	Head     srvHead
	Body     srvBody
	Missing  *srvMissing
}

// srvMissing is the 404 page: what was asked for and the one server there is.
type srvMissing struct {
	Asked string
	Real  string
	Href  string
	// Several says the cluster has more than one server, so the page points at the list, not at one.
	Several bool
}

// srvPart is what /parts/ops/servers/{name} answers: the body (swapped into its own element) and
// the head, which sits outside it and is swapped by id.
type srvPart struct {
	Head srvHead
	Body srvBody
}

// srvHead is the head: the name, the state in plain words, "reboot needed" when the host's files
// ask for it, and the spec line. Its actions are Move work off and Accept work again (feature 042) and,
// for a server that is down, Remove; a shell on the host is not built (the contract says why).
type srvHead struct {
	Name   string
	State  *statusView // nil until the node is known
	Reboot bool
	// Spec is the spec line's items, each kept whole when the line wraps; the role marks follow the
	// hardware as words.
	Spec []srvItem
	// Remove is the address of the page that confirms the removal of a server that is down; empty for any
	// other server, since a running one can't be removed.
	Remove string
	// MoveHref is the confirmation page of moving work off a ready server that accepts work; AcceptAction
	// is the post that lets a ready server that doesn't accept work take it again (feature 042). Both are
	// empty during a move: its panel has the Cancel.
	MoveHref     string
	AcceptAction string
}

// srvItem is one item of a " · " list (the spec line, the agent, the os, the cpu). It is drawn in a
// span that doesn't break inside, so a narrow line wraps between items only, as page 1's stats line
// does. More is set on every item but the last: the separator goes with the item before it.
type srvItem struct {
	Text string
	More bool
}

// itemsOf makes the items of a list of texts.
func itemsOf(texts []string) []srvItem {
	out := make([]srvItem, len(texts))
	for i, t := range texts {
		out[i] = srvItem{Text: t, More: i < len(texts)-1}
	}
	return out
}

// srvNomadWords is the server page's notice when Nomad couldn't be read: the numbers and facts are the
// last ones the sampler read either way. stalled says the live read of the server's copies was cut short.
func srvNomadWords(stalled bool) string {
	lead := "Nomad can't be reached right now"
	if stalled {
		lead = service.NomadTimedOutWords
	}
	return lead + ". The numbers and facts here are the last ones Caravana read."
}

// srvBody is everything under the head, one live region: the notice, the banners, the numbers
// and the room line, and the two columns.
type srvBody struct {
	// Notice is a refusal of the post that drew the page (accept work, say): drawn first, gone at the next
	// refresh.
	Notice sentence
	// Move is the panel of the server's newest move of work off it (feature 042), the first panel of
	// the body while one goes and after it; nil draws none.
	Move *srvMove
	// NomadDown says Nomad couldn't be read: the notice is drawn, the numbers carry "as of", and
	// Running here says it can't read Nomad.
	NomadDown bool
	// NomadWords is the notice's sentence when NomadDown: Nomad unreachable, or reached and not answering in
	// time (75bk, srvNomadWords).
	NomadWords string
	// Waiting is set before the sampler's first reading of the node: the body is this one sentence.
	Waiting string
	Banners []srvBanner
	Numbers srvNumbers
	Room    *monRoom
	// IO is the Network and disk section (feature 055); nil for a server that isn't read (down, disconnected).
	IO *srvIO
	// Space is the Space section (feature 045); nil for a server that isn't read (down, disconnected, unknown).
	Space   *srvSpace
	Running srvRunning
	Facts   []srvFact
	// AgentNote says the server's agent is older than the console.
	AgentNote string
	Recent    []opsEvent
	// Remote says the server isn't the one Caravana runs on: its page has no Recent list, and says where
	// updates are read (ReadOn) unless the server is down, whose page has nothing to say about updates.
	Remote bool
	ReadOn *srvReadOn
	// Security is the line under the facts that says SSH and open ports are read (feature 069, R4).
	Security *srvSecurityLine
}

// srvSecurityLine is R4's line: a link to the server's SSH and open ports page, or, on a server Caravana doesn't
// manage, the sentence that says they aren't read (Href is empty).
type srvSecurityLine struct {
	Href string
}

// srvReadOn is the line that says where updates and restarts are read: on the server Caravana runs on.
type srvReadOn struct {
	Name string
}

// srvBanner is a problem of the host as the contract draws it: the mark, the sentence, its
// explanation when it has one and its one action (none for a node that is down).
type srvBanner struct {
	Mark string
	Line sentence
	// Clock, when set, is a time that follows Line (a space between) and After ends the line: "fsn-3 disconnected
	// since" 14:15 UTC · 16:15 local ", copies kept running there." A banner without a time leaves both empty.
	Clock   *clockTime
	After   sentence
	Explain sentence
	Action  string
	Href    string
}

// srvNumbers is the three numbers panel. Line is set instead of the cells when the host was never read.
type srvNumbers struct {
	Line  string
	Cells []srvCell
}

// srvCell is one cell: the label, the big value and its unit, what it is of, and the meter(s).
// Meters[0] reads the percentage; a second one (the other disk) reads its mount.
type srvCell struct {
	Label  string
	Value  string
	Unit   string
	Warn   bool
	Sub    monSentence
	Meters []monMeter
}

// srvRunning is the Running here panel. Message, when set, replaces the rows (Nomad can't be read).
// Count is the copies running, starting or stopping; Failed the failed ones listed as well.
type srvRunning struct {
	Count   int
	Failed  int
	Message string
	Rows    []srvCopy
}

// srvCopy is one row of Running here.
type srvCopy struct {
	// ID is the link's id, stable across a swap so that focus stays on it ("srv-copy-<copy id>").
	ID    string
	Href  string
	Label sentence
	Short string
	Title string
	Mark  string
	// State is "starting", "draining" (a copy being stopped) or "" for the chip's ground.
	State string
	Role  string
	CPU   srvMetric
	Mem   srvMetric
	Up    srvUp
}

// srvUp is the Up cell. Label is the fold's label, which follows the phase ("Up" for a copy that runs,
// "Starting", "Stopping", "Failed"), so the folded row never reads "Up: failed". Word is said before
// the text on a wide row only ("failed 3 min ago · exit 1"): the fold's label already says it. Crash is
// the needs-you item's signal for the copy's service, beside the phase and never in place of it.
type srvUp struct {
	Label string
	Word  string
	Text  string
	Crash *srvCrash
}

// srvCrash is the crash loop of a copy's service as the needs-you list says it: "restarted 4 times in
// 1 h" in the item's level (◆ warning for restarting, ■ failed for out of memory).
type srvCrash struct {
	Mark string
	Text string
}

// srvMetric is a LiveMetric: the value and its unit, and what it is of. Value is "—" when the
// copy has none (None is then set: it is drawn quiet, weight 400 in fg-3, never as a value). Warn
// puts the value in the warn hue (memory from 90 % of the limit).
type srvMetric struct {
	Value, Unit string
	Sub         string
	Warn        bool
	None        bool
	Title       string
}

// srvFact is one row of the facts panel. Value is the text; Clock replaces it for a time (up
// since), followed by After in the muted words. Note is a word after the value in fg-3 ("public").
// Second is the line under it, in fg-3, with its own SecondNote. Mark is drawn before the value (a
// host that is down).
type srvFact struct {
	Key   string
	Value string
	// Items replaces Value for a " · " list (agent, os, cpu): each item is kept whole.
	Items []srvItem
	Note  string
	Clock *clockTime
	// When is a relative time with the exact one in its title (joined, last seen).
	When       *when
	After      string
	Second     string
	SecondNote string
	Mark       string
	Strong     bool
	// Labels replaces the value with the labels row: the chips and the form (feature 042).
	Labels *srvLabels
}

// ---- handlers ---------------------------------------------------------------------------------

// showOpsServer answers GET /ops/servers/{name}. (/ops/servers itself is the list, servers.go.)
func (s *server) showOpsServer(w http.ResponseWriter, r *http.Request, session string) {
	s.drawOpsServer(w, r, r.PathValue("name"))
}

// srvExtras is what a refused post adds to the page it draws again: the labels typed with their
// error, or a notice (accepting work refused).
type srvExtras struct {
	LabelsText  *string
	LabelsError sentence
	// LabelsNoNote leaves out the Labels row's note that Nomad hasn't taken them yet.
	LabelsNoNote bool
	Notice       sentence
}

// drawOpsServer draws the page for name ("" for the page of a host not read yet).
func (s *server) drawOpsServer(w http.ResponseWriter, r *http.Request, name string) {
	s.drawOpsServerWith(w, r, name, http.StatusOK, srvExtras{})
}

// drawOpsServerWith is drawOpsServer with the status of a refused post and what it adds.
func (s *server) drawOpsServerWith(w http.ResponseWriter, r *http.Request, name string, status int, extra srvExtras) {
	data, err := s.loadOpsServer(r, name, extra)
	if err != nil {
		s.serverError(w, r, "draw the server page", err)
		return
	}
	if data.redirect != "" {
		http.Redirect(w, r, data.redirect, http.StatusFound)
		return
	}
	// The server's own name, which isn't name when the page was opened by its hostname.
	name = data.head.Name
	title := cmp.Or(name, "Server")
	crumbs := []crumb{{Label: "Servers", Href: "/ops/servers"}, {Label: title}}
	page, err := s.shellPage(r, title, navOpsServer, crumbs...)
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	page.LiveURL = "/live?watch=ops"
	out := opsServerPage{pageData: page, Name: name}
	if name != "" {
		out.PartHref = "/parts/ops/servers/" + url.PathEscape(name)
	}
	if data.missing != nil {
		out.Missing, status = data.missing, http.StatusNotFound
		out.Title, out.LiveURL = "Server not found", ""
		out.Shell.Crumbs = []crumb{{Label: "Servers", Href: "/ops/servers"}, {Label: "Server not found"}}
	} else {
		out.Head, out.Body = data.head, data.body
	}
	s.render(w, status, "opsserver", out)
}

// partOpsServerBody answers GET /parts/ops/servers/{name}: the body, and the head by id.
func (s *server) partOpsServerBody(w http.ResponseWriter, r *http.Request, session string) {
	data, err := s.loadOpsServer(r, r.PathValue("name"), srvExtras{})
	if err != nil {
		s.log.Error("draw the server page", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if data.missing != nil || data.redirect != "" {
		http.NotFound(w, r)
		return
	}
	s.renderPart(w, "opsserver", "srv-part", srvPart{Head: data.head, Body: data.body})
}

// ---- loaders ----------------------------------------------------------------------------------

// srvData is what one read gives the page and its part.
type srvData struct {
	missing *srvMissing
	// redirect is the join's page, for a server that hasn't finished joining.
	redirect string
	head     srvHead
	body     srvBody
}

// loadOpsServer reads the server, its copies, the needs-you items about it and, for the server Caravana
// runs on, its own history, and builds the head and the body. A name no server has is a missing page;
// before the node of the server Caravana runs on is known, that server's page is the sentence that says
// so. A server that is still joining is the join's page. The server Caravana runs on also answers to its
// Nomad node's name: that is the machine's hostname, which may be longer than the server's name
// ("web-1.example.internal" for web-1).
func (s *server) loadOpsServer(r *http.Request, name string, extra srvExtras) (srvData, error) {
	ctx := r.Context()
	local, err := s.svc.Host(ctx, "")
	if err != nil {
		return srvData{}, err
	}
	now := s.now().UTC()
	n := local.Node
	isLocal := n != nil && (name == n.Name || (local.Server != "" && name == local.Server))
	if isLocal {
		// From here on it is the server's name: every link and lookup goes by it.
		name = cmp.Or(local.Server, n.Name)
		n = withSampleCores(n, local)
	}
	view, err := s.svc.Server(ctx, name)
	found := err == nil
	if err != nil && !errors.Is(err, service.ErrServerNotFound) {
		return srvData{}, err
	}

	d := srvData{head: srvHead{Name: name}}
	d.body.NomadDown = nomadUnread(local)
	switch {
	case isLocal:
	case n == nil && (!found || (local.Server != "" && name == local.Server)):
		if !found && s.anyServer(ctx) {
			d.missing = s.missingServer(ctx, name)
			return d, nil
		}
		d.body.Waiting = "Waiting for the first reading of the server. It appears a minute after Caravana starts."
		return d, nil
	case found && (view.State == "waiting" || view.State == "joining"):
		d.redirect = "/ops/servers/joins/" + url.PathEscape(view.ID)
		return d, nil
	case found:
	default:
		d.missing = s.missingServer(ctx, name)
		return d, nil
	}
	managed := found && view.Managed

	host := local
	copiesOf := ""
	if !isLocal {
		host, err = s.svc.Host(ctx, name)
		if errors.Is(err, service.ErrServerNotFound) {
			d.missing = s.missingServer(ctx, name)
			return d, nil
		}
		if err != nil {
			return srvData{}, err
		}
		copiesOf = name
		d.body.NomadDown = nomadUnread(host)
	}
	copies, copiesErr := s.svc.HostCopies(ctx, copiesOf)
	if copiesErr != nil && !errors.Is(copiesErr, deploy.ErrNomadUnavailable) {
		s.log.Warn("can't read the copies for the server page", "error", copiesErr)
	}
	// "Didn't answer in time" only when the live read was cut short and the sampler didn't find Nomad
	// unread either: otherwise the unreachable words stand.
	d.body.NomadDown = d.body.NomadDown || copiesErr != nil
	d.body.NomadWords = srvNomadWords(copiesErr != nil && service.NomadTimedOut(copiesErr.Error()) && !nomadUnread(host))

	sums, err := s.svc.ListApps(ctx)
	if err != nil {
		return srvData{}, err
	}
	pl, err := s.loadPlaces(ctx)
	if err != nil {
		return srvData{}, err
	}
	att, err := s.svc.Attention(ctx)
	if err != nil {
		return srvData{}, err
	}

	var spec []string
	coreMHz := coreMHzOf(host.CPU)
	if isLocal {
		d.head = srvHead{Name: name, State: serverState(n.State), Reboot: host.Reboot != nil && host.Reboot.Required}
		if managed && moving(view) {
			d.head.State = &statusView{Kind: "rolling", Word: "moving work off"}
		}
		spec = nodeSpecItems(n)
		if coreMHz == 0 && n.Cores > 0 && n.TotalMHz > 0 {
			coreMHz = float64(n.TotalMHz) / float64(n.Cores)
		}
		d.body.Banners = s.nodeBanners(now, n)
	} else {
		st := serverRowState(view)
		d.head = srvHead{Name: view.Name, State: &st}
		spec = serverSpecItems(view, "")
		switch view.State {
		case "down":
			d.body.Banners = []srvBanner{downBanner(now, view)}
		case "disconnected":
			d.body.Banners = []srvBanner{disconnectedBanner(now, view)}
		}
	}
	if managed {
		spec = append(spec, serverRoleWords(view)...)
		if (view.State == "down" || view.State == "disconnected") && !view.First {
			d.head.Remove = "/ops/servers/" + url.PathEscape(view.Name) + "/remove"
		}
	}
	d.head.Spec = itemsOf(spec)
	d.body.Notice = extra.Notice
	if managed {
		d.head.MoveHref, d.head.AcceptAction = moveActions(view)
		d.body.Move = moveOf(now, view, pl)
	}

	d.body.Banners = append(d.body.Banners, s.hostItemsFor(now, att, d.head.Name, isLocal)...)
	d.body.Numbers = serverNumbers(now, host, d.body.NomadDown, coreMHz)
	if !isLocal && (view.State == "down" || view.State == "disconnected") {
		// A server that is down, or disconnected, has old numbers: one line says when they were last read, in place of the panel.
		d.body.Numbers = srvNumbers{Line: downNumbersLine(now, view.Name, host)}
	}
	if isLocal || (found && view.State != "down" && view.State != "disconnected") {
		d.body.IO = ioSectionOf(now, host.IO)
	}
	// The room sentence is the cluster's: with one server it is under the numbers, with several it stays on the
	// Overview and on Monitoring, where it isn't taken for this server's own room.
	if !s.multiServer(ctx) {
		d.body.Room = roomOf(host)
	}
	d.body.Running = s.serverCopies(pl, sums, copies, copiesErr, d.body.NomadDown, coreMHz, s.crashesOf(now, att))
	if !isLocal && view.State == "down" {
		d.body.Running = srvRunning{Message: "Nothing runs here while the server is down."}
	}
	if !isLocal && view.State == "disconnected" {
		d.body.Running = srvRunning{Message: "Nomad keeps " + copyCount(view.KeptCopies) + " for this server until it answers again. They probably still run, but nobody can say."}
	}
	gap := s.svc.MetricsSampleGap()
	switch {
	case isLocal:
		d.body.Facts = s.serverFacts(r, now, n, readAt(host, gap), gap)
		if managed {
			d.body.Facts = withManagedFacts(now, d.body.Facts, view)
		}
		recent, err := s.svc.Activity(ctx, service.ActivityQuery{Limit: srvRecentLimit, Server: true, ForServer: d.head.Name, Local: true})
		if err != nil {
			return srvData{}, err
		}
		for _, e := range recent {
			ev := opsEventOf(e)
			ev.Time = shortTime(now, e.Time)
			d.body.Recent = append(d.body.Recent, ev)
		}
	default:
		d.body.Facts = remoteFacts(now, view)
		d.body.Remote = true
		if view.State != "down" && view.State != "disconnected" {
			d.body.ReadOn = &srvReadOn{Name: cmp.Or(local.Server, "the server Caravana runs on")}
		}
		if a := view.Agent; a != nil && hostos.ReleaseNewer(s.version, a.Caravana) {
			d.body.AgentNote = "This server's agent is " + a.Caravana + "; the console is " + strings.TrimPrefix(s.version, "v") + ". Run the newer installer on it."
		}
	}
	d.body.Security = &srvSecurityLine{}
	if managed {
		d.body.Security.Href = sshPageHref(d.head.Name)
		labels := labelsFormOf(view, extra.LabelsText, extra.LabelsError)
		if extra.LabelsNoNote {
			labels.Note = nil
		}
		d.body.Facts = withLabelsFact(d.body.Facts, labels)
	}
	if found && view.State != "down" && view.State != "disconnected" {
		sp, err := s.spaceOf(r, view.Name, r.URL.Query())
		if err != nil && !errors.Is(err, service.ErrServerNotFound) {
			return srvData{}, err
		}
		d.body.Space = sp
	}
	return d, nil
}

// anyServer says some server is known: a row or a Nomad node.
func (s *server) anyServer(ctx context.Context) bool {
	v, err := s.svc.ListServers(ctx)
	return err == nil && len(v.Servers) > 0
}

// downNumbersLine is "fsn-1's numbers were last read at 17:54 UTC." (with the date when it isn't today's UTC
// date), or that none were read.
func downNumbersLine(now time.Time, name string, h service.HostView) string {
	if h.SampledAt == nil {
		return "No numbers were ever read from " + name + "."
	}
	at := h.SampledAt.UTC()
	stamp := at.Format("15:04") + " UTC"
	if at.Format("2006-01-02") != now.UTC().Format("2006-01-02") {
		stamp = shortDate(now, at) + ", " + stamp
	}
	return name + "'s numbers were last read at " + stamp + "."
}

// missingServer is the 404 page: with one server it names that one, with several it points at the list.
func (s *server) missingServer(ctx context.Context, asked string) *srvMissing {
	m := &srvMissing{Asked: asked, Several: true}
	v, err := s.svc.ListServers(ctx)
	if err != nil {
		return m
	}
	for _, sv := range v.Servers {
		if sv.State != "waiting" && sv.State != "joining" && sv.Name != "" {
			m.Real, m.Href = sv.Name, "/ops/servers/"+url.PathEscape(sv.Name)
			break
		}
	}
	m.Several = joinedServers(v) != 1 || m.Real == ""
	return m
}

// serverRoleWords are the roles of a managed server as words for the spec line.
func serverRoleWords(v service.ServerView) []string {
	var out []string
	if v.ControlPlane {
		out = append(out, "runs the console")
	}
	if v.Ingress {
		out = append(out, "public traffic enters here")
	}
	if v.NomadServer {
		out = append(out, "runs the scheduler")
	}
	return out
}

// downBanner is the banner of a server that is down: since when, and what became of its copies.
func downBanner(now time.Time, v service.ServerView) srvBanner {
	line := sentence{mono(v.Name), plain(" is down")}
	if !v.SeenAt.IsZero() {
		at := v.SeenAt.UTC()
		stamp := at.Format("15:04") + " UTC"
		if at.Format("2006-01-02") != now.UTC().Format("2006-01-02") {
			stamp = shortDate(now, at) + ", " + stamp
		}
		line = append(line, plain(" since "+stamp))
	}
	line = append(line, plain(". Its copies were replaced on other servers; what has a volume here waits for it."))
	return srvBanner{Mark: "failed", Line: line}
}

// disconnectedBanner is the banner of a server Nomad stopped hearing but keeps copies for: since when, and that
// the copies are kept. It isn't a failure: the cut may be a blip, and the server is down, and an item, only if
// the copies are lost (the services' lostAfterSeconds).
func disconnectedBanner(now time.Time, v service.ServerView) srvBanner {
	b := srvBanner{Mark: "warning", Line: sentence{mono(v.Name), plain(" disconnected")}}
	if !v.DisconnectedSince.IsZero() {
		b.Line = append(b.Line, plain(" since"))
		c := clockOf(now, v.DisconnectedSince)
		b.Clock = &c
	}
	b.After = sentence{plain(", " + copyCount(v.KeptCopies) + " kept running there.")}
	b.Explain = sentence{plain("Nomad hasn't heard from it, but keeps its copies for the time each service allows. If it answers again they carry on untouched; if not, they are replaced and the server is called down.")}
	return b
}

// hostItems are the banners of the open needs-you items about the server Caravana runs on: a disk
// nearly full, and the OS's security updates and reboot (page 3's kinds). The row is the needs-you
// list's own, so the page and the list say the same words and offer the same action.
func (s *server) hostItems(now time.Time, att service.Attention) []srvBanner {
	return s.hostItemsFor(now, att, "", true)
}

// hostItemsFor is hostItems for the server called name. A disk item belongs to the server it names (a
// cluster of one names none: it is the local server's); the OS kinds are the local server's; a
// certificate that is ending belongs to its server. A server that is down has its own banner, so its
// item is left out.
func (s *server) hostItemsFor(now time.Time, att service.Attention, name string, isLocal bool) []srvBanner {
	var out []srvBanner
	for _, it := range att.Items {
		if !isHostItem(it.Kind) {
			continue
		}
		switch it.Kind {
		case service.AttentionDiskNearlyFull, service.AttentionServerCPUHigh, service.AttentionServerMemoryHigh:
			if (it.Server == "" && !isLocal) || (it.Server != "" && it.Server != name) {
				continue
			}
		case service.AttentionOSRebootRequired, service.AttentionOSSecurityUpdates:
			if !isLocal {
				continue
			}
		case service.AttentionServerCertExpiring, service.AttentionSSHPasswordLogin, service.AttentionServerPortOpen:
			if it.Server != name {
				continue
			}
		}
		row := s.attentionRow(now, it, places{}, nil)
		b := srvBanner{Mark: row.Mark, Line: row.Text, Action: row.Action, Href: row.Href}
		if it.Kind == service.AttentionServerCertExpiring || it.Kind == service.AttentionServerCPUHigh || it.Kind == service.AttentionServerMemoryHigh {
			b.Action, b.Href = "", "" // the page is the server's own
		}
		if it.Kind == service.AttentionDiskNearlyFull {
			b.Explain = diskExplain(it.Holds)
		}
		out = append(out, b)
	}
	return out
}

// isHostItem says a needs-you kind is about a server itself. The OS kinds are page 3's; naming
// them here lets their banners appear as soon as the list has them.
func isHostItem(kind service.AttentionKind) bool {
	switch kind {
	case service.AttentionDiskNearlyFull, service.AttentionServerCPUHigh, service.AttentionServerMemoryHigh,
		"os_reboot_required", "os_security_updates", service.AttentionServerCertExpiring,
		service.AttentionSSHPasswordLogin, service.AttentionServerPortOpen:
		return true
	}
	return false
}

// diskExplain says what is on a disk that is nearly full, but only when the item says it holds both
// (one filesystem for Nomad's data and Docker's images): "It holds Nomad's data and Docker's images."
// For one that holds only one of them the clause would be a guess, so there is none: the banner's
// own sentence names its mount ("The disk at /var/lib/docker ...").
func diskExplain(holds []string) sentence {
	if slices.Contains(holds, "nomad") && slices.Contains(holds, "docker") {
		return plainS("It holds Nomad's data and Docker's images.")
	}
	return nil
}

// nodeBanners is the banner of a node Nomad has lost: it can do nothing about it, so no action.
func (s *server) nodeBanners(now time.Time, n *service.HostNode) []srvBanner {
	if n.State == "disconnected" {
		line := "Nomad stopped hearing this server"
		if lost := lostAt(n); !lost.IsZero() {
			line += " " + agoFull(now, lost)
		}
		return []srvBanner{{Mark: "warning", Line: plainS(line + ". It keeps this server's copies for now.")}}
	}
	if n.State != "down" {
		return nil
	}
	line := "Nomad lost this server's heartbeat"
	if lost := lostAt(n); !lost.IsZero() {
		line += " " + agoFull(now, lost)
	}
	return []srvBanner{{Mark: "failed", Line: plainS(line + ". Apps on it may be down.")}}
}

// lostAt is when Nomad marked the node down: its own status time. A node record without one falls back
// to the last time Caravana heard from it.
func lostAt(n *service.HostNode) time.Time {
	if !n.StatusAt.IsZero() {
		return n.StatusAt
	}
	return n.LastHeartbeat
}

// serverState is the node's state in the console's words: ready, draining, not taking new work
// (ineligible), down (Nomad lost its heartbeat), disconnected (Nomad lost it but keeps its copies for now) and
// starting (initializing).
func serverState(state string) *statusView {
	switch state {
	case "ready":
		return &statusView{Kind: "healthy", Word: "ready"}
	case "draining":
		return &statusView{Kind: "rolling", Word: "draining"}
	case "ineligible":
		return &statusView{Kind: "warning", Word: "not taking new work"}
	case "down":
		return &statusView{Kind: "failed", Word: "down"}
	case "disconnected":
		return &statusView{Kind: "warning", Word: "disconnected"}
	case "initializing":
		return &statusView{Kind: "rolling", Word: "starting"}
	}
	return &statusView{Kind: "idle", Word: state}
}

// ---- the numbers ------------------------------------------------------------------------------

// serverNumbers builds the three cells from the newest sample, the one 025's meters show (one
// window, never a mean of the last minutes). When Nomad can't be read, or the sample is stale,
// each sub says "as of 14:02 UTC": the numbers are the last ones stored. CPU is warn from 90 %,
// the meter's own rule; memory and disk from 85 %, failed from 95 % (025).
func serverNumbers(now time.Time, h service.HostView, down bool, coreMHz float64) srvNumbers {
	if h.SampledAt == nil {
		return srvNumbers{Line: "The host hasn't been read yet. Its numbers appear a minute after Caravana starts."}
	}
	var asOf monSentence
	if down || h.Stale {
		asOf = monSentence{mtext(" · as of "), mclock(clockOf(now, *h.SampledAt))}
	}
	cells := []srvCell{cpuCell(h, coreMHz, asOf), memoryCell(h, asOf), diskCell(h, asOf)}
	return srvNumbers{Cells: cells}
}

// sizeInUnitOf writes mb in the unit sizeText gives total, so that "of 1.9 GB" is followed by
// "0.7 GB reserved" and never "736 MB reserved".
func sizeInUnitOf(mb, total int64) string {
	if total >= 1024 {
		return trim1(float64(mb)/1024) + " GB"
	}
	return sizeText(mb)
}

// splitUnit cuts "1.7 GB" into "1.7" and "GB".
func splitUnit(s string) (value, unit string) {
	v, u, _ := strings.Cut(s, " ")
	return v, u
}

// percentOf is used over total in whole percent.
func percentOf(used, total float64) string {
	return strconv.Itoa(int(used/total*100+0.5)) + "%"
}

// readPercent gives a meter the percentage readout of the numbers panel and no label.
func readPercent(m *monMeter, used, total float64) monMeter {
	out := *m
	out.Label, out.Read, out.Split = "", percentOf(used, total), false
	return out
}

func cpuCell(h service.HostView, coreMHz float64, asOf monSentence) srvCell {
	c := srvCell{Label: "CPU", Value: "—"}
	r := h.CPU
	m := cpuMeter(h)
	if m == nil {
		c.Sub = monSentence{mtext("Not read.")}
		return c
	}
	used, total := float64(*r.Used), float64(*r.Total)
	amount, unit := func(mhz float64) string { return strconv.Itoa(int(mhz + 0.5)) }, "MHz"
	if coreMHz > 0 {
		amount, unit = func(mhz float64) string { return vcpuText(mhz / coreMHz) }, "vCPU"
	}
	c.Value, c.Unit, c.Warn = amount(used), unit, m.Warn
	totalText := amount(total)
	if coreMHz > 0 {
		totalText = vcpuTotalText(total / coreMHz)
	}
	sub := "of " + totalText + " " + unit
	if r.Reserved != nil {
		sub += " · " + amount(float64(*r.Reserved)) + " reserved"
	}
	c.Sub = append(monSentence{mtext(sub)}, asOf...)
	c.Meters = []monMeter{readPercent(m, used, total)}
	return c
}

func memoryCell(h service.HostView, asOf monSentence) srvCell {
	c := srvCell{Label: "Memory", Value: "—"}
	m := memoryMeter(h)
	if m == nil {
		c.Sub = monSentence{mtext("Not read.")}
		return c
	}
	r := h.Memory
	c.Value, c.Unit = splitUnit(sizeText(*r.Used))
	c.Warn = m.Warn
	sub := "of " + sizeText(*r.Total)
	if r.Reserved != nil {
		sub += " · " + sizeInUnitOf(*r.Reserved, *r.Total) + " reserved"
	}
	c.Sub = append(monSentence{mtext(sub)}, asOf...)
	c.Meters = []monMeter{readPercent(m, float64(*r.Used), float64(*r.Total))}
	return c
}

// diskCell shows the fuller of the watched filesystems big and, when there are two (Nomad's data
// and Docker's images on different disks), the other as a second meter that reads its mount.
func diskCell(h service.HostView, asOf monSentence) srvCell {
	c := srvCell{Label: "Disk", Value: "—"}
	if len(h.Disks) == 0 {
		c.Sub = monSentence{mtext("Not read.")}
		return c
	}
	meters := diskMeters(h)
	first := 0
	for i, d := range h.Disks {
		if d.UsedPercent > h.Disks[first].UsedPercent {
			first = i
		}
	}
	d := h.Disks[first]
	c.Value, c.Unit = splitUnit(sizeText(d.UsedMB))
	c.Warn = meters[first].Warn
	c.Sub = append(monSentence{mtext("of " + sizeText(d.TotalMB) + " on "), mname(d.Mount)}, asOf...)
	c.Meters = []monMeter{readPercent(&meters[first], float64(d.UsedMB), float64(d.TotalMB))}
	for i, m := range meters {
		if i != first {
			// "on /var/lib/docker 41/80G": the readout diskMeters writes when there is more than one
			// ("/var/lib/docker 41/80G"), with the "on" of the first disk's sub in front of the mount.
			m.Label, m.Split, m.Read = "", false, "on "+m.Read
			c.Meters = append(c.Meters, m)
		}
	}
	return c
}

// ---- Running here -----------------------------------------------------------------------------

// serverCopies builds the Running here panel from the service's copies, in its order (problems
// first, then by app and service). The app's name is followed by the service only when the app
// has several; the place leads outside Default › production, as on page 1.
func (s *server) serverCopies(pl places, sums []service.AppSummary, copies []service.HostCopy, copiesErr error, down bool, coreMHz float64, crashes map[string]srvCrashPair) srvRunning {
	if copiesErr != nil {
		return srvRunning{Message: "Can't read Nomad right now."}
	}
	services := map[string]int{}
	for _, sum := range sums {
		services[sum.App.ID] = len(sum.App.Services)
	}
	out := srvRunning{}
	var ranks []int
	for _, c := range copies {
		if c.Phase == service.CopyPhaseFailed {
			out.Failed++
		} else {
			out.Count++
		}
		suffix := ""
		if services[c.AppID] > 1 {
			suffix = "/" + c.Service
		}
		row := srvCopy{
			ID: "srv-copy-" + c.ID, Href: "/apps/" + url.PathEscape(c.AppID),
			Label: pl.label(c.Place, c.AppID, suffix), Short: shortID(c.ID), Mark: rowMark(c),
			CPU: copyCPU(c.Usage, coreMHz), Mem: copyMemory(c.Usage), Up: copyUp(s.now(), c),
		}
		row.Up.Crash = crashes[c.AppID+"/"+c.Service].of(c)
		switch c.Phase {
		case service.CopyPhaseStopping:
			row.State, row.Role = "draining", "stopping"
		case service.CopyPhaseStarting:
			row.State, row.Role = "starting", "starting"
		default:
			row.Role = copyStatusView(c.Status).Word
		}
		row.Title = "copy " + c.ID + ", " + c.Service + ", " + row.Role + ", v" + strconv.FormatUint(c.Version, 10)
		out.Rows = append(out.Rows, row)
		ranks = append(ranks, rowRank(c.Phase, row.Up.Crash != nil))
	}
	// Problems first, and a crash loop is one even between its restarts, so the row never moves with the
	// cycle: failed, crash signal, starting, stopping, then running. Within a rank the service's order
	// (by place, app and service) stays.
	order := make([]int, len(out.Rows))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return ranks[a] - ranks[b] })
	sorted := make([]srvCopy, len(order))
	for i, j := range order {
		sorted[i] = out.Rows[j]
	}
	out.Rows = sorted
	return out
}

// rowRank is a copy's place in Running here: failed 0, a crash signal 1, starting 2, disconnected 3,
// stopping 4, running 5.
func rowRank(phase string, crashing bool) int {
	switch {
	case phase == service.CopyPhaseFailed:
		return 0
	case crashing:
		return 1
	case phase == service.CopyPhaseStarting:
		return 2
	case phase == service.CopyPhaseDisconnected:
		return 3
	case phase == service.CopyPhaseStopping:
		return 4
	}
	return 5
}

// rowMark is the mark of a copy's chip: a failed copy is failed even though Nomad has told it to
// stop (copyMark would draw that one idle).
func rowMark(c service.HostCopy) string {
	if c.Phase == service.CopyPhaseFailed {
		return "failed"
	}
	return copyMark(c.Copy)
}

// copyCPU is the CPU of one copy: "0.19 vCPU" of "0.05 reserved", no sparkline (Caravana keeps a
// history per service, not per copy). A copy with no measurement shows "—".
func copyCPU(u *service.CopyUsage, coreMHz float64) srvMetric {
	amount, unit := func(mhz int) string { return strconv.Itoa(mhz) }, "MHz"
	if coreMHz > 0 {
		amount, unit = func(mhz int) string { return vcpuText(float64(mhz) / coreMHz) }, "vCPU"
	}
	m := srvMetric{Value: "—", None: true}
	if u == nil {
		return m
	}
	if u.CPUReservedMHz > 0 {
		m.Sub = "of " + amount(u.CPUReservedMHz) + " reserved"
	}
	switch {
	case u.Error != "":
		m.Title = u.Error
	case !u.None:
		m.Value, m.Unit, m.None = amount(u.CPUMHz), unit, false
	}
	return m
}

// copyMemory is "412 MB" of "512 MB limit", warn from 90 % of the limit.
func copyMemory(u *service.CopyUsage) srvMetric {
	m := srvMetric{Value: "—", None: true}
	if u == nil {
		return m
	}
	if u.MemoryCeilingMB > 0 {
		m.Sub = "of " + sizeText(int64(u.MemoryCeilingMB)) + " limit"
	}
	switch {
	case u.Error != "":
		m.Title = u.Error
	case !u.None:
		m.Value, m.Unit = splitUnit(sizeText(int64(u.MemoryMB)))
		m.Warn, m.None = u.NearCeiling, false
	}
	return m
}

// copyUp is the Up cell: how long a running copy has run ("3 d 4 h", "5 h 12 min", "12 min"), how long a
// starting one has been starting ("for 40 s"), how long a stopping one ran ("up 3 d 4 h"), and when a
// failed one failed and why ("failed 3 min ago · exit 1"). The words are short ("3 min"): this is a
// dense column. A copy that never started has "—".
func copyUp(now time.Time, c service.HostCopy) srvUp {
	switch c.Phase {
	case service.CopyPhaseFailed:
		up := srvUp{Label: "Failed", Word: "failed"}
		var parts []string
		if c.FinishedAt != nil {
			parts = append(parts, agoWords(now, *c.FinishedAt))
		}
		if why := failedWhy(c.Copy); why != "" {
			parts = append(parts, why)
		}
		up.Text = strings.Join(parts, " · ")
		return up
	case service.CopyPhaseStarting:
		up := srvUp{Label: "Starting", Text: "—"}
		if c.StartedAt != nil {
			up.Text = "for " + startingText(now.Sub(*c.StartedAt))
		}
		return up
	case service.CopyPhaseDisconnected:
		return srvUp{Label: "Disconnected", Word: "disconnected", Text: "—"}
	case service.CopyPhaseStopping:
		up := srvUp{Label: "Stopping", Text: "—"}
		if c.StartedAt != nil {
			up.Text = "up " + upText(now.Sub(*c.StartedAt))
		}
		return up
	}
	up := srvUp{Label: "Up", Text: "—"}
	if c.StartedAt != nil {
		up.Text = upText(now.Sub(*c.StartedAt))
	}
	return up
}

// failedWhy is why a copy failed, from the last event of its service's task, in the words the schedules'
// runs use: "out of memory", "exit 1", "couldn't start". Empty when Nomad says nothing (a lost node).
func failedWhy(c service.Copy) string {
	switch {
	case c.OutOfMemory:
		return "out of memory"
	case c.ExitCode != nil:
		return "exit " + strconv.Itoa(*c.ExitCode)
	case c.StartFailed:
		return "couldn't start"
	}
	return ""
}

// startingText is how long a copy has been starting, in seconds under a minute ("40 s"), else upText.
func startingText(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(max(int(d/time.Second), 0)) + " s"
	}
	return upText(d)
}

// srvCrashPair is the crash signals of one service: its restarting item and its out-of-memory item, each
// nil when it has none open.
type srvCrashPair struct {
	Restarting, OOM *srvCrash
}

// of is the signal for a copy: the out-of-memory item's when the copy was killed for memory, else the
// restarting item's, and the other when the copy has no reason of its own. Nil for none.
func (p srvCrashPair) of(c service.HostCopy) *srvCrash {
	switch {
	case c.OutOfMemory && p.OOM != nil:
		return p.OOM
	case p.Restarting != nil:
		return p.Restarting
	}
	return p.OOM
}

// crashesOf reads the crash loops of the needs-you list by "app/service". The count is the item's own
// (service.AttentionItem.Crashes, 025's crashesInHour), so the page never disagrees with the list or
// the notification; the level is the one the list draws the item in.
func (s *server) crashesOf(now time.Time, att service.Attention) map[string]srvCrashPair {
	out := map[string]srvCrashPair{}
	for _, it := range att.Items {
		var text string
		switch it.Kind {
		case service.AttentionRestarting:
			text = "restarted " + plural(it.Crashes, "time") + " in 1 h"
		case service.AttentionOutOfMemory:
			text = "out of memory " + plural(it.Crashes, "time") + " in 1 h"
		default:
			continue
		}
		// The item's own row says its level (the list's mark), so it is drawn the same here.
		sig := &srvCrash{Mark: s.attentionRow(now, it, places{}, nil).Mark, Text: text}
		key := it.AppID + "/" + it.Service
		pair := out[key]
		if it.Kind == service.AttentionRestarting {
			pair.Restarting = sig
		} else {
			pair.OOM = sig
		}
		out[key] = pair
	}
	return out
}

// upText writes a span of running time: days and hours from a day, hours and minutes from an
// hour, else minutes; under a minute it says so.
func upText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "under 1 min"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min"
	case d < 24*time.Hour:
		h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
		if m == 0 {
			return strconv.Itoa(h) + " h"
		}
		return strconv.Itoa(h) + " h " + strconv.Itoa(m) + " min"
	}
	days, h := int(d/(24*time.Hour)), int(d%(24*time.Hour)/time.Hour)
	if h == 0 {
		return strconv.Itoa(days) + " d"
	}
	return strconv.Itoa(days) + " d " + strconv.Itoa(h) + " h"
}

// agoWords is how long ago t was, short: "just now", "2 s ago", "3 min ago", "5 h ago", "8 d ago".
func agoWords(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Second:
		return "just now"
	case d < time.Minute:
		return strconv.Itoa(int(d/time.Second)) + " s ago"
	case d < time.Hour:
		return strconv.Itoa(int(d/time.Minute)) + " min ago"
	case d < 24*time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + " h ago"
	}
	return strconv.Itoa(int(d/(24*time.Hour))) + " d ago"
}

// agoFull is how long ago t was in full words, as the needs-you sentences say it: "3 minutes ago",
// "1 minute ago", "under a minute ago". Sentences use it; the dense columns use agoWords.
func agoFull(now, t time.Time) string {
	if now.Sub(t) < time.Minute {
		return "under a minute ago"
	}
	text := relative(now, t)
	if !strings.HasSuffix(text, " ago") { // relative gives a date past two months
		return "over 60 days ago"
	}
	return text
}

// shortTime is the time column of Recent: "14:02" for today (UTC), else the date as shortDate says it.
// The whole time, UTC, is in the title, with the local one added by the page's script.
func shortTime(now, t time.Time) string {
	t = t.UTC()
	if t.Format("2006-01-02") == now.UTC().Format("2006-01-02") {
		return t.Format("15:04")
	}
	return shortDate(now, t)
}

// shortDate is the console's one date format in dense places (UTC): "Oct 22", and "Oct 22, 2025" when
// the date is from another year than now.
func shortDate(now, t time.Time) string {
	t = t.UTC()
	if t.Year() != now.UTC().Year() {
		return t.Format("Jan 2, 2006")
	}
	return t.Format("Jan 2")
}

// ---- the facts --------------------------------------------------------------------------------

// serverFacts are the facts panel's rows: only what is known. The public address is the console's
// own host (Nomad doesn't know it), the private one is the node's caravana0 interface, left out
// when the node has none. Each address says which it is.
func (s *server) serverFacts(r *http.Request, now time.Time, n *service.HostNode, read time.Time, gap time.Duration) []srvFact {
	var out []srvFact
	if n.Pool != "" {
		out = append(out, srvFact{Key: "pool", Value: n.Pool})
	}
	if public := s.consoleHostOf(r); public != "" || n.Address != "" {
		f := srvFact{Key: "address", Value: public, Note: "public", Second: n.Address, SecondNote: "private"}
		if public == "" {
			f.Value, f.Note, f.Second, f.SecondNote = n.Address, "private", "", ""
		}
		out = append(out, f)
	}
	if !n.BootTime.IsZero() {
		boot := n.BootTime.UTC()
		// Non-breaking spaces: the time is one word to the line breaker, which may only break after it.
		c := clockAt(boot, strings.ReplaceAll(shortDate(now, boot)+" "+boot.Format("15:04")+" UTC", " ", "\u00a0"), localDate)
		// The relative words are one word to the line breaker (non-breaking spaces), so "(8 d ago)" is never split.
		out = append(out, srvFact{Key: "up since", Clock: &c, After: strings.ReplaceAll(agoWords(now, boot), " ", "\u00a0")})
	}
	if agent := agentItems(n, s.version); len(agent) > 0 {
		out = append(out, srvFact{Key: "agent", Items: itemsOf(agent)})
	}
	if os := osItems(n); len(os) > 0 {
		out = append(out, srvFact{Key: "os", Items: itemsOf(os)})
	}
	if cpu := cpuItems(n); len(cpu) > 0 {
		out = append(out, srvFact{Key: "cpu", Items: itemsOf(cpu)})
	}
	if f, ok := lastSeenFact(now, n, read, gap); ok {
		out = append(out, f)
	}
	return out
}

// withManagedFacts adds what Caravana knows of a managed server to the facts of the server it runs on:
// its addresses are the cluster's (public, and on the private network), then when it joined, and
// until when its Nomad certificate lasts.
func withManagedFacts(now time.Time, facts []srvFact, v service.ServerView) []srvFact {
	out := make([]srvFact, 0, len(facts)+4)
	for _, f := range facts {
		if f.Key != "address" {
			out = append(out, f)
		}
	}
	own := append(addressFacts(v), joinedFact(now, v)...)
	at := 0
	if len(out) > 0 && out[0].Key == "pool" {
		at = 1
	}
	out = slices.Insert(out, at, own...)
	out = append(out, mapCountFact(v)...)
	return append(out, certificateFact(now, v)...)
}

// mapCountFact is the "vm.max_map_count" row, only when the agent said it: the number, and in the warning
// colour, with two plain sentences saying what is needed and what to do, when it is under what OpenSearch needs.
func mapCountFact(v service.ServerView) []srvFact {
	if v.VMMaxMapCount <= 0 {
		return nil
	}
	f := srvFact{Key: "vm.max_map_count", Value: strconv.FormatInt(v.VMMaxMapCount, 10)}
	if v.VMMaxMapCount < app.MinMapCount {
		f.Mark, f.Strong = "warning", true
		f.Note = strconv.Itoa(app.MinMapCount) + " is the least OpenSearch and Elasticsearch need. Run the installer on this server again."
	}
	return []srvFact{f}
}

// remoteFacts are the facts of a server Caravana doesn't run on: only what its agent and the cluster told.
func remoteFacts(now time.Time, v service.ServerView) []srvFact {
	var out []srvFact
	if v.Pool != "" {
		out = append(out, srvFact{Key: "pool", Value: v.Pool})
	}
	out = append(out, addressFacts(v)...)
	out = append(out, joinedFact(now, v)...)
	if a := v.Agent; a != nil {
		var items []string
		for _, p := range []struct{ name, version string }{{"caravana", a.Caravana}, {"nomad", a.Nomad}, {"docker", a.Docker}} {
			if p.version != "" {
				items = append(items, p.name+" "+p.version)
			}
		}
		if len(items) > 0 {
			out = append(out, srvFact{Key: "agent", Items: itemsOf(items)})
		}
	}
	out = append(out, mapCountFact(v)...)
	if !v.SeenAt.IsZero() {
		f := srvFact{Key: "last seen"}
		if v.State == "down" || v.State == "disconnected" {
			// A server that is down was last seen at a time, never "just now" beside "down since 18:12 UTC": the
			// clock time, with the exact one in its title.
			c := clockOf(now, v.SeenAt)
			f.Clock, f.Mark, f.Strong = &c, "failed", true
			if v.State == "disconnected" {
				f.Mark = "warning"
			}
		} else {
			w := whenOf(now, &v.SeenAt, "")
			f.When = &w
		}
		out = append(out, f)
	}
	return append(out, certificateFact(now, v)...)
}

// addressFacts are the public address and the one on the private network.
func addressFacts(v service.ServerView) []srvFact {
	var out []srvFact
	if v.Address != "" {
		out = append(out, srvFact{Key: "address", Value: v.Address})
	}
	if v.PrivateAddress != "" {
		out = append(out, srvFact{Key: "private address", Value: v.PrivateAddress})
	}
	return out
}

// joinedFact is when the server joined, relative with the exact time in its title.
func joinedFact(now time.Time, v service.ServerView) []srvFact {
	if v.JoinedAt.IsZero() {
		return nil
	}
	w := whenOf(now, &v.JoinedAt, "")
	return []srvFact{{Key: "joined", When: &w}}
}

// certificateFact is the day by which the server's Nomad certificate must be renewed.
func certificateFact(now time.Time, v service.ServerView) []srvFact {
	if v.CertificateExpiresAt.IsZero() {
		return nil
	}
	return []srvFact{{Key: "certificate", Value: "renews by " + shortDate(now, v.CertificateExpiresAt)}}
}

// readAt is when the newest sample was taken: the end of its window (a sample's time is the start of
// the gap it covers). Zero when the host was never sampled.
func readAt(h service.HostView, gap time.Duration) time.Time {
	if h.SampledAt == nil {
		return time.Time{}
	}
	return h.SampledAt.Add(gap)
}

// lastSeenFact is the "last seen" row, only when it has something to say:
//   - a node Nomad lost: "lost 3 minutes ago" in fg-1 with the failed mark, at the time Nomad marked it
//     down (its own status time, not the sampler's);
//   - a ready node whose newest reading is older than two sampler ticks: "last reading 5 minutes ago";
//   - a ready node read lately: no row, since "2 s ago" on every page load says nothing.
func lastSeenFact(now time.Time, n *service.HostNode, read time.Time, gap time.Duration) (srvFact, bool) {
	if n.State == "down" || n.State == "disconnected" {
		lost := lostAt(n)
		if lost.IsZero() {
			return srvFact{}, false
		}
		if n.State == "disconnected" {
			return srvFact{Key: "last seen", Value: "disconnected " + agoFull(now, lost), Mark: "warning", Strong: true}, true
		}
		return srvFact{Key: "last seen", Value: "lost " + agoFull(now, lost), Mark: "failed", Strong: true}, true
	}
	if read.IsZero() || now.Sub(read) <= 2*gap {
		return srvFact{}, false
	}
	return srvFact{Key: "last reading", Value: agoFull(now, read)}, true
}

// consoleHostOf is the console's own host name, without a port: the one the owner set as the public
// address, else the host the console is served for, else the one this request came to.
func (s *server) consoleHostOf(r *http.Request) string {
	if u, err := url.Parse(s.svc.PublicURL()); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	host := s.host
	if host == "" {
		host = r.Host
	}
	if u, err := url.Parse("//" + host); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return host
}

// agentLine is "nomad 1.9.4 · docker 27.3 · traefik 3.7.1 · caravana 0.13.0": the programs
// Nomad and the Traefik job report, then the one running. Only the versions known are named.
func agentLine(n *service.HostNode, caravana string) string {
	return strings.Join(agentItems(n, caravana), " · ")
}

func agentItems(n *service.HostNode, caravana string) []string {
	var parts []string
	for _, p := range []struct{ name, version string }{
		{"nomad", n.NomadVersion}, {"docker", n.DockerVersion},
		{"traefik", strings.TrimPrefix(n.TraefikVersion, "v")}, {"caravana", caravana},
	} {
		if p.version != "" {
			parts = append(parts, p.name+" "+p.version)
		}
	}
	return parts
}

// osLine is "Ubuntu 24.04 · kernel 6.8.0-147-generic".
func osLine(n *service.HostNode) string { return strings.Join(osItems(n), " · ") }

func osItems(n *service.HostNode) []string {
	var parts []string
	if n.OS != "" {
		r, size := utf8.DecodeRuneInString(n.OS)
		parts = append(parts, strings.TrimSpace(string(unicode.ToUpper(r))+n.OS[size:]+" "+n.OSVersion))
	}
	if n.Kernel != "" {
		parts = append(parts, "kernel "+n.Kernel)
	}
	return parts
}

// cpuLine is "AMD EPYC-Rome · 2 cores · 2,445 MHz" or, where Nomad gives no model or per-core
// speed (a virtual machine on arm), "2 cores · 4,890 MHz in total".
func cpuLine(n *service.HostNode) string { return strings.Join(cpuItems(n), " · ") }

func cpuItems(n *service.HostNode) []string {
	var parts []string
	if n.CPUModel != "" {
		parts = append(parts, n.CPUModel)
	}
	if n.Cores > 0 {
		parts = append(parts, plural(n.Cores, "core"))
	}
	switch {
	case n.CoreMHz > 0:
		parts = append(parts, thousands(n.CoreMHz)+" MHz")
	case n.TotalMHz > 0:
		parts = append(parts, thousands(n.TotalMHz)+" MHz in total")
	}
	return parts
}

// thousands writes n with a comma between each group of three digits: 4890 is "4,890".
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// withLabelsFact puts the Labels row after the address and joined facts (before the agent and the
// operating system), or first when there are none.
func withLabelsFact(facts []srvFact, l *srvLabels) []srvFact {
	at := 0
	for i, f := range facts {
		if f.Key == "pool" || f.Key == "address" || f.Key == "private address" || f.Key == "joined" {
			at = i + 1
		}
	}
	return slices.Insert(facts, at, srvFact{Key: "labels", Labels: l})
}
