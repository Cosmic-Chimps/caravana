package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/dns"
	"github.com/cosmic-chimps/caravana/internal/httpx"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// tabSpec is one tab of the app page. Path is appended to /apps/{id}; the
// Running tab's is "".
type tabSpec struct {
	Key   string // running, deployments, configure, logs, requests, backups or security
	Label string
	Path  string
}

// builtTabs are the tabs whose pages exist, in the order they show. Each
// story that builds a tab adds it here (Running, Deployments, Configure,
// Logs); the Running tab is the app's own page, so it comes first.
var builtTabs = []tabSpec{
	{Key: "running", Label: "Running", Path: ""},
	{Key: "deployments", Label: "Deployments", Path: "/deployments"},
	{Key: "configure", Label: "Configure", Path: "/configure"},
	{Key: "logs", Label: "Logs", Path: "/logs"},
	{Key: "requests", Label: "Requests", Path: "/requests"},
	{Key: "backups", Label: "Backups", Path: "/backups"},
	// Security is drawn only while the image scanner is installed (see header).
	{Key: "security", Label: "Security", Path: "/security"},
}

// tabLink is a tab as the header draws it.
type tabLink struct {
	Label string
	Href  string
	Count string // a number or version after the label; "" for none
	Mark  string // a status mark before the label (rolling, warning or failed); "" for none
	// MarkText is the mark's meaning in the status pill's words, for screen readers.
	MarkText string
	Key      string // the tab's key, for its stable element ID
	Current  bool
}

// appHeader is what the "app" region draws: the app's name, status,
// addresses and summary and its tabs. Gone and Missing replace all that with
// one sentence and a way back.
type appHeader struct {
	ID string
	// Heading is the app's name in its environment, which the header's headline
	// shows (the ID at home).
	Heading string
	// BackProject, BackEnvironment and BackHref are the back arrow's words and
	// target: one level up, the app's project on its environment, as the top bar's
	// crumbs name it ("← Shop / staging", "← Default / production" at home).
	BackProject, BackEnvironment, BackHref string
	// Envs are the project's other environments with what the app can do there
	// (feature 019); empty while the project has only this one.
	Envs   []envLink
	Status statusView
	// Actions are the Restart, Stop and Start buttons (feature 020.5); nil
	// while nothing is deployed.
	Buttons *headerActions
	// DeployHref is the Deploy button's link, to the deploy form of the
	// Deployments tab; "" for a stopped app, which offers Start instead.
	DeployHref string
	Domains    []domainLink
	Summary    sentence
	NomadError string // why the status is unknown, as Nomad said it; mono detail
	Tabs       []tabLink
	HeaderHref string   // where the header region refreshes from; it keeps the tab, so the right one stays marked
	Gone       sentence // "blog was deleted." / "There's no app called x."
}

// appPage is the whole app page: the header, and the body of the current tab
// (each tab's data is a pointer that is nil on the other tabs).
type appPage struct {
	pageData
	appHeader
	// Created is the notice after New app's "Create without deploying" (feature
	// 020): the app exists and nothing is deployed yet. Empty otherwise.
	Created sentence
	// Installed is the notice after New app › From a template (feature 035): where the
	// app came from, and the template's notes. nil otherwise.
	Installed *installedNotice
	// Notice is what an action that just succeeded says (?did=), Refusal why one
	// was refused (feature 020.5). Both show above the header.
	Notice  sentence
	Refusal sentence
	Running *copiesRegion
	// Next is the Next steps panel of an app that builds from Git and has nothing deployed yet
	// (feature 050); BuildLog is a build's page.
	Next     *nextSteps
	BuildLog *buildLogView
	// Run and Actions are the Running tab's "Run a command" part and its list
	// of recent actions.
	Run         *runSection
	Actions     *actionsRegion
	Deployments *deploymentsTab
	Configure   *configureTab
	// Cfg is the nav of Configure's sections, drawn beside the pages of Configure (feature 059); nil elsewhere.
	Cfg     *configNav
	Compose *composeView // Deploy from Compose, under the Configure tab
	// LogsTab is the Logs page filtered to the app (feature 024), drawn with logs.html's template.
	LogsTab *logsView
	// RequestsTab is the Requests page filtered to the app (feature 047), drawn with requests.html's template.
	RequestsTab *requestsView
	Backups     *backupsTab
	// Variables and Domains are Configure's own pages (feature 021); the Configure tab is current on both.
	VariablesTab *variablesTab
	DomainsTab   *domainsTab
	// SecurityTab is the Security tab: the image findings of the live version (feature 044).
	SecurityTab *securityTab
}

// HasComposeEditor says whether the page draws the Compose file editor (Deploy from Compose, or
// Configure › Source of an app edited through its file), so its head loads static/js/indent.js (task 9v8b).
func (p appPage) HasComposeEditor() bool {
	return p.Compose != nil || (p.Configure != nil && p.Configure.Section == sectionSource && p.Configure.ComposeForm != nil)
}

// hasTab says whether the named tab's page exists yet.
func (s *server) hasTab(key string) bool {
	return slices.ContainsFunc(s.tabs, func(t tabSpec) bool { return t.Key == key })
}

// deploymentsHref is where an entry about a deployment of the app leads: the
// Deployments tab, or the app's page while that tab isn't built.
func (s *server) deploymentsHref(appID string) string {
	if s.hasTab("deployments") {
		return "/apps/" + appID + "/deployments"
	}
	return "/apps/" + appID
}

// tabCount is the number or version a tab carries after its label.
func tabCount(key string, sum service.AppSummary) string {
	switch key {
	case "running":
		return strconv.Itoa(sum.Status.HealthyCopies)
	case "deployments":
		return versionLabel(sum.Status.LiveVersion)
	}
	return ""
}

// promotable says whether the app could be promoted, as far as what a page
// already holds says: it is defined and running by its owner's wish, and its
// newest deployment is healthy with the definition recorded. The preview itself
// (which asks the registry) is never run to draw a header.
func promotable(sum service.AppSummary) bool {
	d := sum.LastDeployment
	return sum.App.Defined() && sum.StoppedAt == nil && d != nil && d.Status == store.StatusHealthy && d.Definition != nil
}

// headerActionsOf is what the header offers: Start for a stopped app, Restart
// and Stop… only while some version is live (without one, both would be refused
// or lead to a refusal), nothing for an app with nothing deployed.
func headerActionsOf(sum service.AppSummary) *headerActions {
	a := actionsOf(sum)
	if a != nil && !a.Stopped && sum.Status.LiveVersion == nil {
		return nil
	}
	return a
}

// envLink is another environment of the app's project. Where the app exists,
// Href leads to it and PromoteHref to the promotion's preview; where it doesn't,
// CopyAction is what the Copy button posts to.
type envLink struct {
	Name        string
	Exists      bool
	Href        string
	PromoteHref string
	CopyAction  string
}

// tabMark is the status mark the Running tab carries when the app isn't well:
// rolling out, short of copies or not running. A healthy app has none, and an
// idle one (stopped, never deployed) is not a problem to point at.
func tabMark(st statusView) string {
	switch st.Kind {
	case "rolling", "warning", "failed":
		return st.Kind
	}
	return ""
}

// placeParts fills the header's back arrow, its name in its environment and its
// "Other environments" line (feature 019) from the projects. The back arrow is the
// top bar's project crumb (appShell): an app with no place stored is in Default ›
// production, and unread projects name the project by its ID. A failure to read them
// is logged and leaves the name and the line out: the rest of the header doesn't
// depend on them.
func (s *server) placeParts(ctx context.Context, h *appHeader, sum service.AppSummary) {
	pl, err := s.loadPlaces(ctx)
	if err != nil {
		s.log.Error("read projects for the app header", "app", sum.App.ID, "error", err)
	}
	place := sum.Place
	project, environment := place.Project, place.Environment
	if project == "" {
		project, environment = app.DefaultProject, app.DefaultEnvironment
	}
	h.BackProject, h.BackEnvironment, h.BackHref = pl.display(project), environment, projectEnvHref(project, environment)
	if err != nil || place.Project == "" {
		return
	}
	h.Heading = cmp.Or(place.Name, sum.App.ID)
	if atHome(place) && pl.single() {
		return
	}
	for _, pr := range pl.Projects {
		if pr.ID != place.Project || len(pr.Environments) < 2 {
			continue
		}
		for _, env := range pr.Environments {
			if env.Name == place.Environment {
				continue
			}
			there := app.Place{Project: place.Project, Environment: env.Name, Name: place.Name}
			if _, err := app.PlaceOf(there.ID()); err != nil {
				continue // an app from before projects whose name holds "--" has no counterpart
			}
			link := envLink{Name: env.Name}
			if s.can(ctx, "maintain", there.ID()) {
				link.CopyAction = "/apps/" + url.PathEscape(sum.App.ID) + "/copy"
			}
			if rec, err := s.svc.GetApp(ctx, there.ID()); err == nil && rec.Place == there {
				link.Exists = true
				link.Href = "/apps/" + url.PathEscape(there.ID())
				if promotable(sum) && s.can(ctx, "deploy", there.ID()) {
					link.PromoteHref = "/apps/" + url.PathEscape(sum.App.ID) + "/promote?to=" + url.QueryEscape(env.Name)
				}
			}
			h.Envs = append(h.Envs, link)
		}
	}
}

// repeatedFor is the deployment of the owner's that a reverted deployment's
// rollback put back (repeatedVersion), read from the app's history; nil for any
// other deployment, and when the history can't be read.
func (s *server) repeatedFor(ctx context.Context, rec *store.DeploymentRecord) *uint64 {
	if rec == nil || rec.Status != store.StatusReverted {
		return nil
	}
	recs, err := s.svc.ListDeployments(ctx, rec.AppID, deployPageSize)
	if err != nil {
		s.log.Warn("can't read the history to say which version a rollback put back", "app", rec.AppID, "deployment", rec.Deployment.ID, "error", err)
		return nil
	}
	for i, r := range recs {
		if r.Deployment.ID == rec.Deployment.ID {
			return repeatedVersion(r, recs[i+1:])
		}
	}
	return nil
}

// header builds the app's header from its summary. current is the key of the
// tab being shown.
func (s *server) header(ctx context.Context, sum service.AppSummary, current string) appHeader {
	h := appHeader{
		ID:         sum.App.ID,
		Heading:    sum.App.ID,
		Status:     appStatusView(sum),
		Buttons:    headerActionsOf(sum),
		Domains:    domainLinks(sum.App),
		Summary:    summaryOfAgain(s.mineSummary(ctx, sum), s.now(), s.repeatedFor(ctx, sum.LastDeployment)),
		NomadError: sum.Status.NomadError,
	}
	if service.NomadTimedOut(h.NomadError) {
		h.NomadError = "" // the summary says it in words; the unreachable case keeps Nomad's own text as detail
	}
	// An app with no definition can't be deployed, so it gets no Deploy: the
	// Running tab's "define it in Configure" is its next step.
	if sum.StoppedAt == nil && sum.App.Defined() && s.hasTab("deployments") {
		h.DeployHref = "/apps/" + sum.App.ID + "/deployments#deploy"
	}
	// What the person may do about the app (feature 053): the buttons are drawn only for what they may
	// do, and the server refuses the rest anyway.
	if c := s.capsFor(ctx, sum.App.ID); !c.Deploy {
		h.Buttons, h.DeployHref = nil, ""
	} else if h.Buttons != nil {
		h.Buttons.CanStop = c.Maintain
	}
	for _, t := range s.tabs {
		tab := tabLink{
			Key: t.Key, Label: t.Label, Href: "/apps/" + sum.App.ID + t.Path,
			Count: tabCount(t.Key, sum), Current: t.Key == current,
		}
		if t.Key == "running" {
			tab.Mark = tabMark(h.Status)
			if tab.Mark != "" {
				tab.MarkText = h.Status.Word
			}
		}
		if t.Key == "security" {
			// The tab exists only while the image scanner is installed; its mark and count are the
			// findings tag's (feature 2npj), so the two never disagree: the count always, the mark only
			// when there is something to act on (task w9vf).
			installed, tag := s.securityTagOf(ctx, sum.App.ID)
			if !installed {
				continue
			}
			if tag != nil {
				tab.Mark, tab.Count = tag.Mark, strconv.Itoa(tag.Count)
				if tag.Mark != "" {
					tab.MarkText = tag.Words
				}
			}
		}
		h.Tabs = append(h.Tabs, tab)
	}
	h.HeaderHref = "/parts/apps/" + sum.App.ID + "/header"
	if current != "running" {
		h.HeaderHref += "?tab=" + url.QueryEscape(current)
	}
	s.placeParts(ctx, &h, sum)
	return h
}

// showApp answers GET /apps/{id}: the app's page. An unknown app is a 404
// page inside the shell.
func (s *server) showApp(w http.ResponseWriter, r *http.Request, session string) {
	s.runningPage(w, r, http.StatusOK, r.PathValue("id"), runningExtras{})
}

// runningExtras is what an answer adds to the Running tab: why an action was
// refused, the result of a command, or the line a refused post typed.
type runningExtras struct {
	Refusal sentence
	Result  *runResult
	Typed   *typedCommand
	// Git is what a refused Git access post of Next steps typed (feature 050).
	Git *gitPost
}

// runningPage draws the Running tab (the app's own page) with the given status.
func (s *server) runningPage(w http.ResponseWriter, r *http.Request, status int, id string, extra runningExtras) {
	sum, err := s.svc.AppSummary(r.Context(), id)
	missing := errors.Is(err, store.ErrNotFound)
	if err != nil && !missing {
		s.serverError(w, r, "read app", err)
		return
	}
	if missing {
		s.appNotFound(w, r, id)
		return
	}
	head, err := s.appShell(r, id, "Running")
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	// ?tab=running is what makes the stream send "usage" events: nothing reads
	// CPU and memory from Nomad unless this tab is open (FR-015).
	head.LiveURL = "/live/apps/" + id + "?tab=running"
	copies, err := s.loadCopies(r, id)
	if err != nil {
		s.serverError(w, r, "list copies", err)
		return
	}
	actions, err := s.loadActions(r, id)
	if err != nil {
		s.serverError(w, r, "list actions", err)
		return
	}
	page := appPage{pageData: head, appHeader: s.header(r.Context(), sum, "running"), Running: &copies, Actions: &actions,
		Run: runSectionOf(id, copies, extra), Refusal: extra.Refusal}
	if !s.can(r.Context(), "maintain", id) {
		page.Run = nil // a command and a terminal are maintain (feature 053)
	}
	if page.Next, err = s.nextStepsOf(r, sum, extra.Git); err != nil {
		s.serverError(w, r, "read the Git access", err)
		return
	}
	if r.URL.Query().Get("created") == "1" && sum.LastDeployment == nil {
		// Only said while it is still true: a reload after the first deploy says nothing.
		page.Created = sentence{plain("Created "), mono(cmp.Or(sum.Place.Name, sum.App.ID)), plain(". Nothing is deployed yet.")}
	}
	page.Notice = didNotice(r.URL.Query().Get("did"), sum)
	s.render(w, status, "app", page)
}

// runSectionOf builds the "Run a command" part from the copies the tab shows:
// a form for each copy that hasn't ended. A refused post's line goes back in
// its copy's form, and a refusal that isn't about one form shows above them.
func runSectionOf(id string, copies copiesRegion, extra runningExtras) *runSection {
	sec := &runSection{Result: extra.Result}
	for _, c := range copies.Rows {
		if !c.Live {
			continue
		}
		f := runForm{Action: "/apps/" + url.PathEscape(id) + "/copies/" + url.PathEscape(c.ID) + "/run",
			ID: "run-" + c.Short, CopyID: c.ID, Short: c.Short, Service: c.Service}
		if !c.Stopping {
			f.Terminal = terminalHref(id, c.ID)
			f.Files = filesHref(id, c.ID, "")
		}
		if extra.Typed != nil && extra.Typed.CopyID == c.ID {
			f.Value, f.Error = extra.Typed.Line, extra.Typed.Error
		}
		sec.Forms = append(sec.Forms, f)
	}
	if extra.Typed != nil {
		// The error is on its form; a copy that is gone has none, so the
		// sentence goes on top.
		shown := false
		for _, f := range sec.Forms {
			shown = shown || f.CopyID == extra.Typed.CopyID
		}
		if !shown {
			sec.Refusal = extra.Typed.Error
		}
	}
	return sec
}

// partAppHeader answers GET /parts/apps/{id}/header. A page only asks for it
// while it is open, so an app that isn't there any more was deleted.
func (s *server) partAppHeader(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	sum, err := s.svc.AppSummary(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.renderPart(w, "app", "app-header", appHeader{ID: id, Gone: sentence{mono(id), plain(" was deleted.")}})
	case err != nil:
		s.log.Error("read app", "app", id, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	default:
		s.renderPart(w, "app", "app-header", s.header(r.Context(), sum, s.tabKey(r.URL.Query().Get("tab"))))
	}
}

// tabKey is the tab a header part is drawn for: the ?tab= value if it names a
// tab, else the Running tab, which is the app's own page.
func (s *server) tabKey(key string) string {
	if s.hasTab(key) {
		return key
	}
	return "running"
}

// liveApp answers GET /live/apps/{id}: the stream of one app's page.
// With ?watch=logs (the Logs tab) it also carries the app's logs notice (never
// a line), and with live=1 besides, the app's place is followed while it is
// open (feature 024); ?watch=requests does the same for the Requests tab's
// requests notice (feature 047); with ?tab=running (the Running tab) a "usage" event every
// few seconds, which is what makes the copies region read CPU and memory again;
// with ?tab=domains (the Domains page) the domains notice, and the domains are
// checked every minute while it is open.
func (s *server) liveApp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	route := liveRoute{AppID: id, Allow: s.allowViewApp(id),
		Kinds: []service.ChangeKind{service.ChangeApp, service.ChangeDeployments, service.ChangeCopies, service.ChangeActions, service.ChangeDeleted,
			service.ChangeScans}}
	switch {
	case r.URL.Query().Get("watch") == "requests":
		route.Kinds = append(route.Kinds, service.ChangeRequests)
		if r.URL.Query().Get("live") == "1" {
			route.WatchRequests = s.appRequestsWatch(id)
		}
	case r.URL.Query().Get("watch") == "logs":
		route.Kinds = append(route.Kinds, service.ChangeLogs)
		if r.URL.Query().Get("live") == "1" {
			route.WatchLogs = s.appLogsWatch(id)
		}
	case r.URL.Query().Get("tab") == "running":
		route.Start = s.usageStart()
	case r.URL.Query().Get("tab") == "domains":
		route.Kinds, route.WatchDomains = append(route.Kinds, service.ChangeDomains), true
	}
	s.stream(w, r, route)
}

// usageStart is the Start of the Running tab's stream: a "usage" event every
// usageEvery until the stream ends. The event carries nothing; the page
// fetches the copies region again, and that is what asks Nomad.
func (s *server) usageStart() func(ctx context.Context, ev *httpx.EventWriter) {
	return func(ctx context.Context, ev *httpx.EventWriter) {
		tick := time.NewTicker(s.live.usageInterval())
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				if ev.Event("usage", nil) != nil {
					return // the client is gone
				}
			case <-ctx.Done():
				return
			}
		}
	}
}

// ---- Running tab (/apps/{id}) --------------------------------------------------------

// copyEntry is one copy in the Running table.
type copyEntry struct {
	ID       string // the whole Nomad allocation ID, for the title attribute
	Short    string // its first 8 characters, which the row shows
	Service  string
	Status   statusView
	Version  string // "v7"
	Restarts int
	UpFor    string // "1 min 30 s", "not started", or "not running" for a copy that ended
	// OutOfMemory marks a copy whose last stop was the kernel killing it for
	// passing its memory ceiling; the status column says so.
	OutOfMemory bool
	// Refused marks an unhealthy copy whose health check got a refused connection; the status column
	// says so, and Hints under the table say why.
	Refused bool
	Usage   usageView
	// Live says the copy hasn't ended and its server answers, so a command can be run in it.
	Live bool
	// Stopping says Nomad has told the copy to stop: a terminal can't be opened into it.
	Stopping bool
	// Server is the server the copy runs on, set only when the cluster has more than one; ServerHref is
	// its page (feature 031).
	Server, ServerHref string
}

// usageView is a copy's CPU and memory cells. A copy that isn't running has
// neither (the cells show a dash); one Nomad didn't answer for has Error.
type usageView struct {
	Has      bool   // there are numbers
	None     bool   // Nomad has no measurement for the copy: a dash, and no sentence
	Error    string // the sentence, when Nomad didn't answer for this copy
	CPU      string // "42 MHz"
	CPUOf    string // "of 100 MHz reserved"
	Memory   string // "120 MB"
	MemoryOf string // "of 256 MB ceiling, 64 reserved"
	MeterPct int    // memory in use against the ceiling, 0 to 100
	NearCeil bool   // 90 % of the ceiling or more: the warning mark and words
}

// copiesRegion is what the "copies" region draws: the copies, or one sentence
// on why there are none. Notice replaces everything when Nomad can't be read;
// Gone when the app was deleted. Failure, with the Deployments link, explains
// an empty list after a deploy that didn't work.
type copiesRegion struct {
	Rows []copyEntry
	// First is set when there are no copies because the app was never deployed
	// (feature 019.5): what to do next instead of "No copies are running".
	First   *firstDeploy
	Failure sentence // "v8 failed: see "; the template adds the link and the full stop
	// StoppedNote says why an app with no copies has none: the owner stopped it.
	StoppedNote     sentence
	DeploymentsHref string
	Notice          sentence
	RefreshHref     string
	Gone            sentence
	// Scaling is one line per scaled service, above the table: "web 2 copies · scales 1–3" (feature 043).
	Scaling []scaleLine
	// Addresses are the names each service answers to (task 2xg2), above the table.
	Addresses []addrRow
	// Hints say why a service's copies refused their health check (service.RefusedHintParts), under the table.
	Hints []sentence
}

// scaleLine is the Running tab's line for a service that scales on its own.
type scaleLine struct {
	Service string
	Words   string
}

// firstDeploy is the guidance of an app that was created and never deployed:
// how to give it its first deploy (or, with no definition yet, a definition).
type firstDeploy struct {
	Defined       bool   // it has services: it deploys as stored
	DeployAction  string // where "Deploy now" posts
	ConfigureHref string // the Configure tab, where a definition is made
	WebhookHref   string // Configure's webhook section
	ComposeHref   string // Deploy from Compose
	Call          string // the API call, as a curl line
	CallNote      string // what goes in the call's body, for an app with no definition
	// Built says the app builds from Git (feature 050): its Next steps panel has the actions, so the
	// guidance only says what the first deploy will do. Branch is the branch it builds.
	Built  bool
	Branch string
	// Caps is what the person may do about the app: Deploy now needs deploy, the webhook token maintain,
	// and a definition the configure level (feature 053).
	Caps caps
}

// firstDeployOf builds the guidance for appID, which has no deployment.
func (s *server) firstDeployOf(r *http.Request, rec store.AppRecord) *firstDeploy {
	id := rec.App.ID
	f := &firstDeploy{
		Defined:       rec.App.Defined(),
		DeployAction:  "/apps/" + id + "/deploy",
		ConfigureHref: sectionHref(id, sectionSource),
		WebhookHref:   sectionHref(id, sectionIntegrations) + "#webhook",
		ComposeHref:   "/apps/" + id + "/compose",
		Caps:          s.capsFor(r.Context(), id),
	}
	if i, built := rec.App.BuiltService(); built {
		f.Built, f.Branch = true, rec.App.Services[i].Build.Defaults().Branch
	}
	call := `curl -X POST -H "Authorization: Bearer $CARAVANA_TOKEN" `
	if f.Defined {
		f.Call = call + s.origin(r) + "/v1/apps/" + id + "/deployments"
	} else {
		f.Call = call + `-H "Content-Type: application/json" -d @app.json ` + s.origin(r) + "/v1/apps/" + id + "/deployments"
		f.CallNote = "app.json holds the app: its source and its services."
	}
	return f
}

// loadCopies reads an app's copies and the newest deployment, which says why
// there may be none. An unknown app is Gone, and a Nomad that can't be read is
// a Notice: both are what the region shows, not errors of the page.
func (s *server) loadCopies(r *http.Request, appID string) (copiesRegion, error) {
	ctx := r.Context()
	region := copiesRegion{RefreshHref: "/parts/apps/" + appID + "/copies", DeploymentsHref: s.deploymentsHref(appID)}

	copies, usage, err := s.svc.CopiesWithUsage(ctx, appID)
	switch {
	case errors.Is(err, store.ErrNotFound):
		region.Gone = sentence{mono(appID), plain(" was deleted.")}
		return region, nil
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		s.log.Warn("can't read copies from Nomad", "app", appID, "error", err)
		region.Notice = sentence{plain(nomadSo(err.Error(), "copies can't be shown."))}
		return region, nil
	case err != nil:
		return copiesRegion{}, err
	}

	rec, recErr := s.svc.GetApp(ctx, appID)
	if recErr != nil && !errors.Is(recErr, store.ErrNotFound) {
		return copiesRegion{}, recErr
	}
	if recErr == nil {
		region.Addresses = s.addrRowsOf(ctx, rec)
		counts, err := s.svc.ServiceCounts(ctx, appID)
		if err != nil {
			return copiesRegion{}, err
		}
		for _, svc := range rec.App.Services {
			if sc := svc.Scale; sc != nil {
				n, ok := counts[svc.Name]
				if !ok {
					n = svc.CountFor(nil)
				}
				region.Scaling = append(region.Scaling, scaleLine{Service: svc.Name, Words: fmt.Sprintf("%s · scales %d–%d", copyCount(n), sc.Min, sc.Max)})
			}
		}
	}

	now := s.now()
	several := len(copies) > 0 && s.multiServer(ctx)
	refused := map[string]bool{}
	for _, c := range copies {
		e := copyEntryOf(now, c)
		if u, ok := usage[c.ID]; ok {
			e.Usage = usageViewOf(u)
		}
		if several && c.Node != "" {
			e.Server, e.ServerHref = c.Node, "/ops/servers/"+url.PathEscape(c.Node)
		}
		region.Rows = append(region.Rows, e)
		if c.Refused {
			refused[c.Service] = true
		}
	}
	if recErr == nil {
		for _, svc := range rec.App.Services {
			if refused[svc.Name] {
				region.Hints = append(region.Hints, sentenceOfParts(service.RefusedHintParts(rec.App, svc.Name)))
			}
		}
	}
	if len(copies) == 0 {
		recs, err := s.svc.ListDeployments(ctx, appID, 1)
		if err != nil {
			return copiesRegion{}, err
		}
		switch {
		case recErr == nil && rec.StoppedAt != nil:
			region.StoppedNote = sentence{plain("The app is stopped. Start it to run its copies again.")}
		case len(recs) > 0:
			region.Failure = failedDeploySentence(recs[0])
		case recErr == nil:
			region.First = s.firstDeployOf(r, rec)
		}
	}
	return region, nil
}

func copyEntryOf(now time.Time, c service.Copy) copyEntry {
	e := copyEntry{ID: c.ID, Short: shortID(c.ID), Service: c.Service, Status: copyStatusView(c.Status),
		Version: versionLabel(&c.Version), Restarts: c.Restarts, OutOfMemory: c.OutOfMemory, Refused: c.Refused, Live: !c.Terminal && c.Status != deploy.CopyDisconnected, Stopping: c.Stopping}
	switch {
	case c.Terminal:
		e.UpFor = "not running"
	case c.StartedAt == nil:
		e.UpFor = "not started"
	default:
		e.UpFor = durationText(now.Sub(*c.StartedAt))
	}
	return e
}

func usageViewOf(u service.CopyUsage) usageView {
	if u.Error != "" {
		return usageView{Error: u.Error}
	}
	if u.None {
		return usageView{None: true} // no measurement: a dash in both cells, no error line
	}
	v := usageView{Has: true, NearCeil: u.NearCeiling,
		CPU: fmt.Sprintf("%d MHz", u.CPUMHz), CPUOf: fmt.Sprintf("of %d MHz reserved", u.CPUReservedMHz),
		Memory: fmt.Sprintf("%d MB", u.MemoryMB), MemoryOf: fmt.Sprintf("of %d MB ceiling, %d reserved", u.MemoryCeilingMB, u.MemoryReservedMB)}
	if u.MemoryCeilingMB > 0 {
		v.MeterPct = min(u.MemoryMB*100/u.MemoryCeilingMB, 100)
	}
	return v
}

// partCopies answers GET /parts/apps/{id}/copies: the region alone. An app
// that isn't there any more was deleted.
func (s *server) partCopies(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	region, err := s.loadCopies(r, id)
	if err != nil {
		s.log.Error("list copies", "app", id, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderPart(w, "app", "copies-region", region)
}

// ---- Deployments tab (/apps/{id}/deployments) ----------------------------------------

// deployPageSize is how many deployments the tab shows before "Show older".
const deployPageSize = 50

// deployField is one service's image field in the deploy form.
type deployField struct {
	Service string // "web"
	Label   string // "Image" for a one-service app, "web image" otherwise
	Name    string // the form field: image.web
	ID      string // the element ID: image-web
	Value   string // the stored image, or what was typed when the post was refused
	Error   string // what is wrong with it; "" when nothing is
	// Built says what a deploy of a built service does, in place of an image to type (feature 050):
	// its image is the repository builds push to, and a deploy builds the branch's newest commit.
	Built sentence
}

// deployForm is the deploy form: one image field per service. Notice is an
// error that isn't about one field (Nomad is down, say).
type deployForm struct {
	// ConfigureHref and ComposeHref say where an app with no definition (so no
	// image field to deploy) is given one.
	ConfigureHref, ComposeHref string
	Action                     string
	Fields                     []deployField
	Notice                     sentence
	// Builds says one of the services builds from Git: the button says so.
	Builds bool
	// ReadOnly says the person may only look at this app: no form is drawn (feature 053).
	ReadOnly bool
	// Site is the upload form of a static site app (feature 064), drawn in place of the image fields; nil
	// for any other app.
	Site *siteDeploy
}

// digestView is one service's pinned image in an entry: the short digest, and
// the whole reference for the title attribute. Service is set only when the
// deployment has several.
type digestView struct {
	Service string
	Short   string
	Full    string
}

// historyEntry is one deployment in the history.
type historyEntry struct {
	ID      string
	Version string // "v7"; "" until Nomad registered the job
	Status  statusView
	// Who is who deployed, in the words the rail and the lede use: "from the console",
	// "pushed to main by ana · 4e0a77a". Run is the CI run's address (https only,
	// checked when it was recorded), drawn as a "run" link after it; "" for none.
	Who     sentence
	Run     string
	Started when
	// Timing is "took 42 s" or "running for 40 s" for an entry with a full strip; the
	// one-line strip of an older entry carries the times, so it is "".
	Timing   string
	Sentence sentence
	// Stages are Queued, Roll out and Live. FullStrip draws them as the panel under the
	// head line; otherwise as one line in its place (older healthy and superseded entries).
	Stages    []stageView
	FullStrip bool
	Progress  string // a running deployment's progress line; "" for the others
	// Replaced says which services' copies the deployment replaced when that is worth a
	// line (task sg56); nil otherwise.
	Replaced sentence
	// ImageUpdate says which images an update of images moved and what it fixed (feature 066, the designer's R5).
	ImageUpdate sentence
	// Note is, for a site Caravana redeployed itself after an update, which image the site moved to (feature
	// 065). It is drawn as a note, not as a warning.
	Note  sentence
	Error string // the raw error, shown in mono under the sentence
	// ErrorLead is what the raw error is, said before it ("Nomad said: ") for a reverted
	// deployment, whose error is Nomad's own message; "" for the others.
	ErrorLead string
	// Hints are Caravana's advice the stored error ends with (a refused health check), drawn
	// on lines of their own after the error so they don't read as Nomad's words.
	Hints    []sentence
	Action   *actionLink // the one fix a failed newest deployment offers; nil for the rest
	Warnings []app.Warning
	Digests  []digestView
	// Site is the site a deployment served (feature 064), drawn in place of the image digests; nil for
	// any other.
	Site *siteLine
	// Build is the commit line of a deployment that built (feature 050); nil for the others.
	Build *buildLine
	// Source is the deployment this one redeployed; nil for the others.
	Source *sourceLink
	// Promoted is the deployment of another environment's app this one
	// promoted (feature 019); nil for the others.
	Promoted *promotedLink
	// Redeploy offers this version again: healthy deployments with a
	// recorded definition only. ExportHref downloads its jobspec.
	Redeploy   *redeployView
	ExportHref string
	// ComposeHref downloads the Compose file this deployment was made from
	// (feature 015); "" when it wasn't made from one.
	ComposeHref string
	// Vulns is the one line of the image scanner's counts for the images it ran (feature 044): "1 critical ·
	// 9 high"; "" when the scanner isn't installed or none of the images has a scan. VulnsHref is the
	// Security tab it links to.
	Vulns, VulnsHref string
}

// historyRegion is what the "deployments" region draws: the history, newest
// first. OlderHref leads to the next page; RefreshHref is where the region
// reloads itself from, which keeps its page. Gone replaces everything when
// the app was deleted.
type historyRegion struct {
	Entries     []historyEntry
	OlderHref   string
	RefreshHref string
	Empty       emptyView // shown when there are no entries
	Gone        sentence
}

// deploymentsTab is the body of the Deployments tab.
type deploymentsTab struct {
	Form    deployForm
	History historyRegion
}

// errBadCursor is a ?before= that isn't a time.
var errBadCursor = errors.New("bad cursor")

// loadHistory reads one page of an app's deployments: the first when the
// request has no ?before=, else the one after that time. It reads one more
// than it shows, to know whether there is an older page and to give the last
// entry its neighbour.
func (s *server) loadHistory(r *http.Request, appID string) (historyRegion, error) {
	ctx := r.Context()
	canDeploy := s.can(ctx, "deploy", appID)
	limit := s.deployPage
	first := true
	var before time.Time
	if v := r.URL.Query().Get("before"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil {
			return historyRegion{}, errBadCursor
		}
		first, before = false, t
	}

	var recs []store.DeploymentRecord
	var err error
	if first {
		recs, err = s.svc.ListDeployments(ctx, appID, limit+1)
	} else {
		recs, err = s.svc.ListDeploymentsBefore(ctx, appID, before, limit+1)
	}
	if err != nil {
		return historyRegion{}, err
	}
	// The stored app says which secrets a redeploy of a past version removes.
	current, err := s.svc.GetApp(ctx, appID)
	if err != nil {
		return historyRegion{}, err
	}
	facts := deployFactsOf(recs, first)
	if first && len(recs) > 0 && recs[0].Status == store.StatusReverted {
		// The rollback registered the version that runs now; the entry says it.
		if sum, err := s.svc.AppSummary(ctx, appID); err == nil {
			facts[0].Live = sum.Status.LiveVersion
		}
	}
	more := len(recs) > limit
	if more {
		recs = recs[:limit]
	}

	region := historyRegion{RefreshHref: "/parts/apps/" + appID + "/deployments",
		Empty: emptyView{Title: "No deployments yet.", Text: "Deploy the app above to start the first one."}}
	if !first {
		region.RefreshHref += "?before=" + url.QueryEscape(before.UTC().Format(time.RFC3339Nano))
	}
	now := s.now()
	// The scans of every image the listed deployments ran, read once for the page (feature 044).
	var refs []string
	for _, rec := range recs {
		for _, ref := range rec.Deployment.Digests {
			refs = append(refs, ref)
		}
	}
	scans, err := s.svc.ScansOf(ctx, appID, refs)
	if err != nil {
		return historyRegion{}, err
	}
	for i, rec := range recs {
		e := s.historyEntry(ctx, now, rec, facts[i])
		e.Vulns = vulnLine(rec.Deployment.Digests, scans)
		if e.Vulns != "" {
			e.VulnsHref = "/apps/" + url.PathEscape(appID) + "/security"
		}
		addVersionActions(&e, rec, current.App)
		if e.Source != nil && e.Source.Refresh {
			// "Refreshed secrets (v2's version)": the version that was live is the source's.
			e.Source.Version = s.sourceVersion(ctx, recs, appID, rec.Source)
		}
		if !canDeploy {
			e.Redeploy = nil // a redeploy is deploy-level (feature 053)
		}
		region.Entries = append(region.Entries, e)
	}
	if more {
		region.OlderHref = "/apps/" + appID + "/deployments?before=" +
			url.QueryEscape(recs[len(recs)-1].CreatedAt.UTC().Format(time.RFC3339Nano))
	}
	return region, nil
}

// deployErrorLead is what a deployment's raw error is, said before it: a reverted
// deployment's error is Nomad's own message ("Nomad said: "), the others' is
// Caravana's, so it needs no lead. The history entry and the Previews page's failure
// line draw the error the same way.
func deployErrorLead(rec store.DeploymentRecord) string {
	if rec.Status == store.StatusReverted && rec.Error != "" {
		return "Nomad said: "
	}
	return ""
}

// deployErrorHints splits a deployment's stored error into the raw error and the hints Caravana
// added after it (service.CutRefusedHints), each a sentence of its own. A deployment without a
// recorded definition keeps its error whole.
func deployErrorHints(rec store.DeploymentRecord) (string, []sentence) {
	if rec.Definition == nil || rec.Error == "" {
		return rec.Error, nil
	}
	rest, services := service.CutRefusedHints(*rec.Definition, rec.Error)
	hints := make([]sentence, 0, len(services))
	for _, name := range services {
		hints = append(hints, sentenceOfParts(service.RefusedHintParts(*rec.Definition, name)))
	}
	return rest, hints
}

func (s *server) historyEntry(ctx context.Context, now time.Time, rec store.DeploymentRecord, f deployFacts) historyEntry {
	e := historyEntry{
		ID:        rec.Deployment.ID,
		Version:   versionLabel(rec.JobVersion),
		Status:    deploymentStatusView(rec.Status),
		Who:       deployWho(s.mine(ctx, rec), true),
		Started:   whenOf(now, &rec.CreatedAt, ""),
		Sentence:  deploymentSentence(rec, f),
		Error:     rec.Error,
		Action:    failedAction(rec, f),
		Warnings:  rec.Warnings,
		FullStrip: fullStrip(rec, f.Current),
	}
	if o := rec.Deployment.Origin; o != nil {
		e.Run = o.Run
	}
	if e.FullStrip {
		e.Timing = deploymentTiming(rec, now)
	}
	e.ErrorLead = deployErrorLead(rec)
	e.Error, e.Hints = deployErrorHints(rec)
	if rec.Status == store.StatusPending && service.NomadTimedOut(rec.Error) {
		// Its register ran out of time and Caravana keeps checking whether Nomad took the job (tasks tsc2
		// and 63x3): one line says so, whether Nomad answered nothing or said it has no such version yet,
		// and the raw error is drawn only if the deploy ends failed with it.
		e.Progress = service.NomadTimedOutWords + ". Caravana keeps checking whether it took this deploy."
		e.Error, e.Hints = "", nil
	}
	multi := len(rec.Deployment.Digests) > 1
	for service, ref := range rec.Deployment.Digests {
		d := digestView{Short: shortDigest(ref), Full: ref}
		if multi {
			d.Service = service
		}
		e.Digests = append(e.Digests, d)
	}
	sort.Slice(e.Digests, func(i, j int) bool { return e.Digests[i].Service < e.Digests[j].Service })
	if e.Site = siteLineOf(rec); e.Site != nil {
		e.Digests = nil // the Caddy image is plumbing: the export and the API carry it
	}

	e.Replaced = replacedSentence(rec)
	e.ImageUpdate = imageUpdateSentence(rec)
	e.Note, e.Warnings = siteImageNote(rec)
	var progress *service.Progress
	// A deployment that replaced nothing has no rollout of its own to report.
	if rec.Status == store.StatusRunning && !replacedNothing(rec) {
		switch p, err := s.svc.Progress(ctx, rec); {
		case err != nil:
			s.log.Warn("can't read rollout progress", "deployment", rec.Deployment.ID, "error", err)
			e.Progress = nomadSo(err.Error(), "the rollout's progress isn't shown.")
		case p == nil:
			e.Progress = "Nomad hasn't started this rollout yet."
		default:
			progress = p
			e.Progress = progressLine(*p)
		}
	}
	e.Stages = withBuildStage(stagesOf(rec, progress), rec, now)
	if e.Build = buildLineOf(rec); e.Build != nil {
		if rec.Status == store.StatusPending && (rec.Build.Status == store.BuildQueued || rec.Build.Status == store.BuildRunning) {
			e.Status = buildStatusView(rec.Build) // until the build is done, building is all that is happening
		}
		if rec.Build.Status == store.BuildFailed {
			e.Error = firstLine(rec.Error) // the log page has the lines after it
		}
	}
	return e
}

// deployFormOf builds the form from the stored app: one field per service,
// holding its image.
func deployFormOf(a app.App) deployForm {
	f := deployForm{Action: "/apps/" + a.ID + "/deploy",
		ConfigureHref: sectionHref(a.ID, sectionSource), ComposeHref: "/apps/" + a.ID + "/compose",
		Site: siteDeployOf(a)}
	for _, svc := range a.Services {
		label := "Image"
		if len(a.Services) > 1 {
			label = svc.Name + " image"
		}
		field := deployField{Service: svc.Name, Label: label,
			Name: "image." + svc.Name, ID: "image-" + svc.Name, Value: svc.Image}
		if svc.Build != nil {
			f.Builds = true
			field.Built = sentence{plain("Build and deploy the newest commit of "), mono(svc.Build.Defaults().Branch), plain(" from "),
				mono(svc.Build.Repository), plain(", and push it to "), mono(svc.Image), plain(".")}
		}
		f.Fields = append(f.Fields, field)
	}
	return f
}

// appNotFound is the shell with "There's no app called x." (404), the page
// every app route answers for an unknown app.
func (s *server) appNotFound(w http.ResponseWriter, r *http.Request, id string) {
	head, err := s.shellPage(r, id, navProjects, crumb{Label: "Projects", Href: "/projects"}, crumb{Label: id})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	page := appPage{pageData: head, appHeader: appHeader{ID: id,
		Gone: sentence{plain("There's no app called "), mono(id), plain(".")}}}
	s.render(w, http.StatusNotFound, "app", page)
}

// deploymentsPage draws the Deployments tab with the given status and form
// (a refused post draws it again with the typed values and the errors).
// refused, when set, is a refused redeploy of a past version, shown in its
// entry.
func (s *server) deploymentsPage(w http.ResponseWriter, r *http.Request, status int, sum service.AppSummary, form deployForm, refused *refusedRedeploy) {
	s.deploymentsPageWith(w, r, status, sum, form, refused, s.installedNoticeOf(r, sum.AppRecord))
}

// deploymentsPageWith draws the Deployments tab. installed is the notice of a template install, nil
// for none.
func (s *server) deploymentsPageWith(w http.ResponseWriter, r *http.Request, status int, sum service.AppSummary, form deployForm, refused *refusedRedeploy, installed *installedNotice) {
	id := sum.App.ID
	form.ReadOnly = !s.can(r.Context(), "deploy", id)
	if form.Site != nil {
		form.Site.Revision = sum.Revision
		form.Site.setLive(sum.App, sum.Status.LiveVersion != nil)
	}
	if sum.StoppedAt != nil && len(form.Notice) == 0 {
		// Said before anyone tries: a stopped app refuses every deploy, and the
		// header has the Start button.
		form.Notice = sentence{plain(appStoppedText)}
	}
	history, err := s.loadHistory(r, id)
	if err == nil && refused != nil {
		shown := false
		for i, e := range history.Entries {
			if e.ID == refused.ID && e.Redeploy != nil {
				history.Entries[i].Redeploy.Error, shown = refused.Why, true
			}
		}
		if !shown { // that entry offers no redeploy, or is on another page
			form.Notice = refused.Why
		}
	}
	switch {
	case errors.Is(err, errBadCursor):
		s.message(w, r, http.StatusBadRequest, "Bad request", "That address isn't one caravana made.",
			"The \"before\" value must be a time. Go back to the Deployments tab and use Show older.")
		return
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
		return
	case err != nil:
		s.serverError(w, r, "list deployments", err)
		return
	}
	head, err := s.appShell(r, id, "Deployments")
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	head.LiveURL = "/live/apps/" + id
	s.render(w, status, "app", appPage{pageData: head, appHeader: s.header(r.Context(), sum, "deployments"),
		Deployments: &deploymentsTab{Form: form, History: history},
		Installed:   installed})
}

// showDeployments answers GET /apps/{id}/deployments.
func (s *server) showDeployments(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	sum, err := s.svc.AppSummary(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case err != nil:
		s.serverError(w, r, "read app", err)
	default:
		s.deploymentsPage(w, r, http.StatusOK, sum, deployFormOf(sum.App), nil)
	}
}

// partDeployments answers GET /parts/apps/{id}/deployments: the history
// region alone. An app that isn't there any more was deleted.
func (s *server) partDeployments(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	region, err := s.loadHistory(r, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		region = historyRegion{Gone: sentence{mono(id), plain(" was deleted.")}}
	case errors.Is(err, errBadCursor):
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	case err != nil:
		s.log.Error("list deployments", "app", id, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderPart(w, "app", "deployments-region", region)
}

// imageField matches the path of a service's image in a validation error.
var imageField = regexp.MustCompile(`^services\[(\d+)\]\.image$`)

// deployApp answers POST /apps/{id}/deploy (research R15). The form carries
// one image.<service> field per service. The handler reads the stored app,
// copies the posted images onto it, and deploys: the stored app again when
// no image changed, else the stored app with those images replaced. Nothing
// else of the app can change here, whatever else the form says.
func (s *server) deployApp(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	sum, err := s.svc.AppSummary(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	if err := r.ParseForm(); err != nil {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form couldn't be read.", "Go back and try again.")
		return
	}

	a := sum.App
	a.Services = slices.Clone(a.Services) // the posted images go on a copy
	form := deployFormOf(a)
	changed := false
	for i := range a.Services {
		v, posted := r.PostForm["image."+a.Services[i].Name]
		if !posted || len(v) == 0 {
			continue
		}
		typed := strings.TrimSpace(v[0])
		form.Fields[i].Value = typed
		if typed != a.Services[i].Image {
			a.Services[i].Image = typed
			changed = true
		}
	}

	if changed {
		_, err = s.svc.Deploy(ctx, a, app.TriggerConsole)
	} else {
		_, err = s.svc.Redeploy(ctx, id, app.TriggerConsole)
	}
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments", http.StatusSeeOther)
		return
	}

	status, notice, ok := refuseDeploy(&form, err)
	if !ok {
		if errors.Is(err, store.ErrNotFound) {
			s.appNotFound(w, r, id)
			return
		}
		s.serverError(w, r, "deploy from the console", err)
		return
	}
	form.Notice = notice
	// The failed attempt, if one was recorded, is part of the history now.
	if fresh, err := s.svc.AppSummary(ctx, id); err == nil {
		sum = fresh
	}
	s.deploymentsPage(w, r, status, sum, form, nil)
}

// refuseDeploy says what a failed deploy looks like on the page: an error on
// the image field it is about, or a sentence for the form, and the HTTP
// status. ok is false for errors the page has no words for.
func refuseDeploy(form *deployForm, err error) (status int, notice sentence, ok bool) {
	var fieldErr *app.FieldError
	var imageErr *deploy.ImageError
	// onField puts the message on a service's image field when the path names one.
	onField := func(path, message string) bool {
		m := imageField.FindStringSubmatch(path)
		if m == nil {
			return false
		}
		i, convErr := strconv.Atoi(m[1])
		if convErr != nil || i >= len(form.Fields) {
			return false
		}
		form.Fields[i].Error = message
		return true
	}

	var refErr *service.ReferenceError
	var vulnErr *service.ImageVulnerableError
	var existsErr *service.DNSRecordExistsError
	var dnsErr *service.DNSProviderError
	var deployErr *service.DeployError
	switch {
	case buildRefused(err):
		status, words, _, _ := buildRefusal(err)
		return status, words, true
	case errors.As(err, &refErr):
		return referenceRefusal(refErr)
	case errors.Is(err, service.ErrAppStopped):
		return http.StatusConflict, sentence{plain(appStoppedText)}, true
	case errors.As(err, &vulnErr):
		// The deploy check (044) refused an image with a fixable critical finding: said at the image's field when
		// the form has one, else as the form's notice, never the error page.
		words := vulnErr.Error() + ". The deploy check refuses an image with a fixable critical vulnerability; nothing was deployed."
		if onField(vulnErr.Field, words) {
			return http.StatusUnprocessableEntity, nil, true
		}
		return http.StatusUnprocessableEntity, sentence{plain(words)}, true
	case errors.As(err, &existsErr):
		return http.StatusConflict, sentence{mono(existsErr.Host), plain(" already has a record at Cloudflare pointing at "), mono(existsErr.Content), plain(". Remove it there, or point it here by hand. Nothing was deployed.")}, true
	case errors.As(err, &dnsErr):
		status = http.StatusUnprocessableEntity
		if errors.Is(dnsErr, dns.ErrUnavailable) {
			status = http.StatusBadGateway
		}
		return status, sentence{plain(dnsErr.Words + ". Nothing was deployed.")}, true
	case errors.Is(err, service.ErrHostAddressUnknown):
		return http.StatusConflict, sentence{plain("Caravana can't tell this installation's public address, so it can't make the DNS record for the domain. Set CARAVANA_PUBLIC_URL to an address that resolves. Nothing was deployed.")}, true
	case errors.Is(err, service.ErrAppNotDefined):
		return http.StatusConflict, sentence{plain("This app has no definition yet, so there is nothing to deploy. Define it in Configure › Source, or deploy a Compose file.")}, true
	case errors.As(err, &fieldErr):
		if onField(fieldErr.Field, fieldErr.Message) {
			return http.StatusUnprocessableEntity, nil, true
		}
		return http.StatusUnprocessableEntity, sentence{plain("caravana can't deploy this app: "), mono(fieldErr.Field), plain(" " + fieldErr.Message)}, true
	case errors.As(err, &imageErr):
		status := http.StatusUnprocessableEntity
		if !errors.Is(err, deploy.ErrImageNotFound) && !errors.Is(err, deploy.ErrRegistryAuth) {
			status = http.StatusBadGateway // the registry couldn't answer: not the typed value's fault
		}
		if onField(imageErr.Field, imageErr.Error()) {
			return status, nil, true
		}
		return status, sentence{plain(imageErr.Error())}, true
	case errors.Is(err, deploy.ErrJobConflict):
		if foreignJob(err.Error()) {
			return http.StatusConflict, sentence{plain("A job with this name already exists in Nomad and caravana didn't create it, so nothing was deployed. The running version, if any, was left alone. Stop that job in Nomad, then deploy again.")}, true
		}
		return http.StatusConflict, sentence{plain("The Nomad job changed while deploying. Nothing was lost; try again.")}, true
	case errors.Is(err, deploy.ErrNomadRejected):
		return http.StatusBadGateway, sentence{plain("Nomad rejected the job: " + strings.TrimPrefix(err.Error(), "nomad rejected the job: "))}, true
	case errors.Is(err, deploy.ErrNomadUnavailable):
		if service.NomadTimedOut(err.Error()) {
			words := service.NomadTimedOutWords + ", so the deploy didn't start."
			if errors.As(err, &deployErr) { // a refusal before the deploy was recorded leaves no attempt
				words += " The attempt is in the history below."
			}
			return http.StatusBadGateway, sentence{plain(words)}, true
		}
		return http.StatusBadGateway, sentence{plain("Nomad couldn't be reached right now, so nothing was deployed. The attempt is in the history below.")}, true
	}
	return 0, nil, false
}

// ---- Configure tab (/apps/{id}/configure) --------------------------------------------

// configureExtras is what a Configure response adds to the stored facts: the
// webhook URL just made (shown once), the refusals of a delete, and the form
// when a refused save draws it again.
type configureExtras struct {
	// Section is the section to draw: sectionOverview (the default), sectionSource, sectionServices or
	// sectionIntegrations. A refused post draws the section that holds its form.
	Section    string
	WebhookURL string
	// DeployToken is the deploy token just made (shown once); nil otherwise.
	DeployToken  *deployTokenView
	DeleteError  sentence
	DeleteNotice sentence
	// Form, when set, is the edit form to draw (what was typed, with its
	// errors) instead of one made from the stored app. Stale is the panel of
	// a save refused because the app changed.
	Form  *editForm
	Stale *staleView
	// Notice is a refusal of the tab as a whole (a per-field save on an app
	// edited through its Compose file).
	Notice sentence
	// Define, when set, is the "Define the app" form to draw (what was typed,
	// with its errors) for an app that has no definition yet.
	Define *newAppForm
	// Placement, when set, is what a refused placement post typed, with its
	// messages (feature 042): the panel of that service is drawn from it.
	Placement *placementPost
	// Scale, when set, is what a refused scaling post typed, with its messages
	// (feature 043): the panel of that service is drawn from it.
	Scale *scalePost
	// Build and Git are what a refused Build or Git access post typed (feature 050).
	Build *buildPost
	Git   *gitPost
}

// configurePage draws one section of the Configure tab with the given status
// (extra.Section; Overview when it is empty). An unknown app is the not-found
// page. Everything on it comes from the service: the stored app, its webhook
// status and its deployments; nothing the Nomad job holds.
func (s *server) configurePage(w http.ResponseWriter, r *http.Request, status int, id string, extra configureExtras) {
	ctx := r.Context()
	section := cmp.Or(extra.Section, sectionOverview)
	sum, err := s.svc.AppSummary(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	hook, err := s.svc.WebhookStatus(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.serverError(w, r, "read webhook", err)
		return
	}
	deployments, err := s.svc.ListDeployments(ctx, id, 0)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.serverError(w, r, "list deployments", err)
		return
	}
	head, err := s.appShell(r, id, sectionTitle(section))
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	head.LiveURL = "/live/apps/" + id

	form := formOf(sum.App, sum.Revision)
	if extra.Form != nil {
		form = *extra.Form
		form.moveHiddenErrors(section)
	}
	tab := &configureTab{
		ID:      id,
		Section: section,
		Defined: sum.App.Defined(),
		Compose: sum.App.Source.Kind == app.SourceCompose,
		Notice:  extra.Notice,
		Copied:  copiedNotice(r, sum),
		Stopped: sum.StoppedAt != nil,
		Edit:    editViewOf(sum.App, form, extra.Stale, s.publishHost(ctx, sum.App)),
		Domains: domainsPanel{Rows: domainRowsOf(sum.App), Many: len(sum.App.Services) > 1, CanAdd: sum.StoppedAt == nil,
			ManageHref: "/apps/" + id + "/domains", AddHref: "/apps/" + id + "/domains#add"},
		Secrets: secretsPanelOf(sum.App),
		Webhook: webhookView{Enabled: hook.Enabled, URL: extra.WebhookURL, Never: len(deployments) == 0},
		Deploy:  deployTokenSection{Token: extra.DeployToken, Scope: sum.Place, URL: s.consoleURL(r), ProjectToken: section == sectionIntegrations && s.mayMakeProjectToken(ctx, sum.Place.Project)},
		Export:  exportOf(id, deployments),
		Delete: deleteView{ID: id, Goes: whatGoes(sum.App, sum, len(deployments), hook.Enabled),
			Error: extra.DeleteError, Notice: extra.DeleteNotice},
	}
	tab.Secrets.Href = "/apps/" + id + "/variables"
	tab.Site = s.siteConfigOf(ctx, sum.App)
	if hook.Enabled {
		tab.Webhook.Created = whenOf(s.now(), &hook.CreatedAt, "")
		tab.Webhook.Call = "curl -X POST " + s.consoleURL(r) + "/v1/webhooks/" + id + ` -H "Authorization: Bearer $CARAVANA_WEBHOOK_TOKEN"`
	}
	s.addRegistryPrereqs(ctx, tab, sum)
	if sum.Compose != nil {
		// The file is the app's source of truth: its form comes first, and the
		// definition it makes is shown, not edited (feature 015, research R6).
		v := keptComposeView(sum.AppRecord)
		if len(deployments) > 0 && deployments[0].Deployment.Origin != nil {
			// ListDeployments is newest first: say so when CI made the last one.
			v.FromCI = deployments[0].Deployment.Origin.Repository
		}
		tab.ComposeForm = &v
		tab.Edit.ReadOnly = true
		tab.Edit.Panels = servicePanels(sum.App, s.publishHost(ctx, sum.App))
		addKeptSizes(&tab.Edit, sum.Compose.Compose)
	} else if sum.App.Source.Kind == app.SourceCompose {
		// Made from Compose before the file was kept: ask for it once. The
		// per-field form stays editable until the file is pasted (US2).
		v := notKeptComposeView(sum.AppRecord)
		tab.ComposeForm = &v
	}
	// What the person may do about the app (feature 053): a person who may not configure it sees the
	// definition read-only, as the app that keeps its Compose file does, and no form to define it.
	tab.CanMaintain = s.can(ctx, "maintain", id)
	if !s.can(ctx, "configure", id) {
		tab.NoConfigure, tab.ComposeForm, tab.Edit.ReadOnly = true, nil, true
		tab.Domains.CanAdd = false
		if tab.Edit.Panels == nil {
			tab.Edit.Panels = servicePanels(sum.App, s.publishHost(ctx, sum.App))
		}
	}
	s.addPlacement(r, tab, sum, extra.Placement) // after the read-only panels exist
	addScale(tab, sum, extra.Scale)
	if section == sectionServices {
		hardened, err := s.svc.Hardening(ctx, id)
		if err != nil {
			s.serverError(w, r, "read the hardening", err)
			return
		}
		live, err := s.svc.LiveDeployment(ctx, id)
		if err != nil {
			s.serverError(w, r, "read the live deployment", err)
			return
		}
		tab.Hardening = hardeningOf(id, hardened, live, tab.CanMaintain, r.URL.Query().Get("hardening"))
		// Each service says what its copies run, as the panel's state does, until the next deploy.
		runs := hardened
		if live != nil {
			runs = live.Deployment.Hardened
		}
		addSecurity(tab, sum, runs)
	}
	if err := s.addBuild(r, tab, sum, extra.Build, extra.Git); err != nil {
		s.serverError(w, r, "read the Git access", err)
		return
	}
	if !sum.App.Defined() && !tab.NoConfigure {
		// Nothing to edit yet: the form that gives it a definition replaces the per-service one.
		form := newForm()
		if extra.Define != nil {
			form = *extra.Define
		}
		tab.Define = &defineView{Action: "/apps/" + id + "/define", Revision: sum.Revision, Form: form}
	}
	if section == sectionOverview {
		if err := s.addOverview(r, tab, sum); err != nil {
			s.serverError(w, r, "read the Overview", err)
			return
		}
	}
	s.render(w, status, "app", appPage{pageData: head, appHeader: s.header(r.Context(), sum, "configure"), Configure: tab, Cfg: configNavOf(sum.App, section)})
}

// addOverview gives the tab what only Overview draws: the summaries, the schedules and the backups.
func (s *server) addOverview(r *http.Request, tab *configureTab, sum service.AppSummary) error {
	ctx, id := r.Context(), sum.App.ID
	schedules, err := s.svc.ListSchedules(ctx, service.ScheduleFilter{App: id})
	if err != nil {
		return fmt.Errorf("list schedules: %w", err)
	}
	newestRuns := map[string]service.ScheduleRun{}
	for _, sc := range schedules {
		runs, err := s.svc.ListScheduleRuns(ctx, sc.ID, 1)
		if err != nil {
			return fmt.Errorf("list schedule runs: %w", err)
		}
		if len(runs) > 0 {
			newestRuns[sc.ID] = runs[0]
		}
	}
	tab.Schedules = schedulesPanelOf(id, schedules, newestRuns)
	if !tab.CanMaintain {
		tab.Schedules.NewHref = ""
	}
	var backups []store.BackupRecord
	if slices.ContainsFunc(sum.App.Services, func(svc app.Service) bool { return svc.Backup != nil }) {
		// The last backup is a nicety: an app whose backups can't be read draws the line without it.
		if backups, _, err = s.svc.ListBackups(ctx, id); err != nil {
			s.log.Warn("read backups for the Overview", "app", id, "error", err)
			backups = nil
		}
	}
	v := s.overviewOf(r, sum, s.templateFactOf(r, sum.AppRecord), backups)
	tab.Overview = &v
	return nil
}

// showConfigure answers GET /apps/{id}/configure: the Overview.
func (s *server) showConfigure(w http.ResponseWriter, r *http.Request, session string) {
	s.configurePage(w, r, http.StatusOK, r.PathValue("id"), configureExtras{})
}

// showConfigureSection answers GET /apps/{id}/configure/{source,services,integrations}.
func (s *server) showConfigureSection(section string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, session string) {
		s.configurePage(w, r, http.StatusOK, r.PathValue("id"), configureExtras{Section: section})
	}
}

// createWebhook answers POST /apps/{id}/webhook: it makes the app's webhook
// token, or replaces it (the old one stops working at once). The answer is the
// Configure tab itself, status 200, with the whole URL: a redirect would put
// the token in the browser's history, and it is shown only here.
func (s *server) createWebhook(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	tok, err := s.svc.CreateWebhookToken(r.Context(), id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case err != nil:
		s.serverError(w, r, "create webhook token", err)
	default:
		s.configurePage(w, r, http.StatusOK, id, configureExtras{Section: sectionIntegrations, WebhookURL: s.origin(r) + tok.Path})
	}
}

// createDeployToken answers POST /apps/{id}/deploy-token (feature 020): it makes
// a token that can deploy only this app's name in its project, and answers the
// Configure tab itself, status 200, with the token: it is shown once, so a
// redirect would lose it.
func (s *server) createDeployToken(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	sum, err := s.svc.AppSummary(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	created, err := s.makeDeployToken(r, id, sum.Place)
	if err != nil {
		s.serverError(w, r, "create deploy token", err)
		return
	}
	s.configurePage(w, r, http.StatusOK, id, configureExtras{
		Section:     sectionIntegrations,
		DeployToken: &deployTokenView{Name: created.Info.Name, Value: created.Token}})
}

// revokeWebhook answers POST /apps/{id}/webhook/revoke: the webhook refuses
// every call from now on. Revoking when there is no token is fine.
func (s *server) revokeWebhook(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	switch err := s.svc.DeleteWebhookToken(r.Context(), id); {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case err != nil:
		s.serverError(w, r, "revoke webhook token", err)
	default:
		http.Redirect(w, r, sectionHref(id, sectionIntegrations), http.StatusSeeOther)
	}
}

// extendDeleteDeadline moves the response's write deadline to the longest a delete can take, since a delete that
// waited out a deploy, or of an app whose copies with volumes take long to stop, goes past the server's own 30 s
// write timeout, which would drop the answer. The wrappers on the route pass this on through their Unwrap.
func (s *server) extendDeleteDeadline(w http.ResponseWriter, id string) {
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.svc.DeleteAnswerWithin())); err != nil {
		s.log.Warn("can't extend the write deadline of a delete", "app", id, "error", err)
	}
}

// deleteApp answers POST /apps/{id}/delete (research R16). The form must carry
// the app's own ID as "confirm", exactly: console.js only keeps the button off
// until it matches, so this is the real guard. A wrong name draws the tab
// again (422) with the confirmation open. An app another action still holds
// after the service's wait is 409, nothing touched; Caravana stopping before the delete holds the lock (at its first
// read or during that wait) is 503. A Nomad or secret store
// that failed or stalled (502) keeps the app, which may be partly gone already,
// and says so: a second Delete finishes it. Success goes to the Apps page,
// which says the app was deleted.
func (s *server) deleteApp(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	if r.PostForm.Get("confirm") != id {
		s.configurePage(w, r, http.StatusUnprocessableEntity, id,
			configureExtras{DeleteError: sentence{plain("Type "), mono(id), plain(" to confirm.")}})
		return
	}

	s.extendDeleteDeadline(w, id)
	err := s.svc.DeleteApp(r.Context(), id)
	switch {
	case err == nil, errors.Is(err, store.ErrNotFound):
		// Not found after the right name typed: it is already gone (a second
		// click, another tab), which is what was asked for.
		http.Redirect(w, r, "/apps?deleted="+url.QueryEscape(id), http.StatusSeeOther)
	case errors.Is(err, service.ErrAppBusy):
		s.log.Warn("can't delete app: it is busy", "app", id, "error", err)
		s.configurePage(w, r, http.StatusConflict, id, configureExtras{
			DeleteNotice: sentence{plain("A volume backup, a restore or another action of this app is running, so nothing was deleted. Wait for it to finish, then delete the app again.")}})
	case errors.Is(err, service.ErrStopping):
		// Caravana stopped before the delete held the app's lock (at its first read or while it waited): nothing was
		// touched. Stopping cancels every
		// request's context before its handler answers, so the page is drawn on a context of its own, or its
		// reads would fail and the answer be a 500 (as for Run a command).
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		w.Header().Set("Retry-After", strconv.Itoa(int(service.StoppingRetryAfter(err).Seconds())))
		s.configurePage(w, r.WithContext(ctx), http.StatusServiceUnavailable, id, configureExtras{
			DeleteNotice: sentence{plain(service.DeleteStoppingWords)}})
	case service.NomadTimedOut(err.Error()):
		s.log.Warn("can't delete app: Nomad didn't answer in time", "app", id, "error", err)
		s.configurePage(w, r, http.StatusBadGateway, id, configureExtras{
			DeleteNotice: sentence{plain(service.NomadTimedOutWords + ", so the delete didn't finish. Its copies may already be gone. Delete it again to finish.")}})
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		s.log.Warn("can't delete app: Nomad couldn't be reached or refused a step", "app", id, "error", err)
		s.configurePage(w, r, http.StatusBadGateway, id, configureExtras{
			DeleteNotice: sentence{plain("Nomad couldn't be reached or refused it, so the delete didn't finish. Its copies may already be gone. Delete it again to finish.")}})
	case errors.Is(err, secrets.ErrUnavailable):
		s.log.Warn("can't delete app: the secret store refused", "app", id, "error", err)
		s.configurePage(w, r, http.StatusBadGateway, id, configureExtras{
			DeleteNotice: sentence{plain("The app's job is stopped, but its secrets couldn't be deleted, so the app is still here. Try again.")}})
	default:
		s.serverError(w, r, "delete app", err)
	}
}

// referenceRefusal is what a secret reference that couldn't be read looks like
// on any page that deploys (feature 037): a path the provider doesn't have or a
// provider that refused Caravana is the definition's fault (422); a provider
// that is down is not (502). The sentence names the provider and the path in
// Caravana's words, never a value, and says what was kept.
func referenceRefusal(e *service.ReferenceError) (status int, notice sentence, ok bool) {
	status = http.StatusUnprocessableEntity
	if errors.Is(e.Err, secrets.ErrSourceUnavailable) {
		status = http.StatusBadGateway
	}
	notice = sentence{plain(e.Error() + " ("), mono(e.Field), plain("). Nothing was deployed. The running copies keep their secrets.")}
	return status, notice, true
}

// sourceVersion is the version label of the deployment sourceID, found in the
// page's records or read from the service; "" when it can't be said.
func (s *server) sourceVersion(ctx context.Context, recs []store.DeploymentRecord, appID, sourceID string) string {
	if i := slices.IndexFunc(recs, func(r store.DeploymentRecord) bool { return r.Deployment.ID == sourceID }); i >= 0 {
		return versionLabel(recs[i].JobVersion)
	}
	src, err := s.svc.GetDeployment(ctx, appID, sourceID)
	if err != nil {
		return ""
	}
	return versionLabel(src.JobVersion)
}
