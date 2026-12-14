package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/compose"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// This file is what the Configure tab shows: the definition as a form (one
// panel per service) with the app's facts above it, the secrets, the webhook,
// and the delete section. The handlers of the tab's other sections are in
// app.go; the form's own is here.

// defRow is one fact of the definition: a label and its values (each a mono
// line). Note is a line of small print under the values. A fact with no
// values isn't drawn as a row: its label goes into the panel's one "Using
// defaults" line (defPanelOf).
type defRow struct {
	Label  string
	Values []string
	// Lines are values with their names marked in mono and the words between them in plain text, one
	// per line (the files). A row has Values or Lines.
	Lines []sentence
	Note  string
}

// defPanel is one panel of the definition: the app's own facts, or one
// service's. Defaults names the facts nobody set (no value, or the default
// one), which share one line instead of a row each.
type defPanel struct {
	Title    string
	Rows     []defRow
	Defaults []string
	// Identities are the service's workload identities, read-only (spec 038).
	Identities []identityView
	// Placement is the service's placement, read-only: set in the Compose overlay (feature 042).
	Placement *placementView
	// Scale is the service's scaling, read-only: set in the Compose overlay (feature 043).
	Scale *scaleView
	// Security is what the service asks for beyond or below its app's default, read-only (feature 067).
	Security *securityView
}

// defPanelOf makes a panel from its facts, folding those with no value into
// Defaults.
func defPanelOf(title string, rows []defRow) defPanel {
	p := defPanel{Title: title}
	for _, r := range rows {
		if len(r.Values) == 0 && len(r.Lines) == 0 {
			p.Defaults = append(p.Defaults, defaultName(r.Label))
			continue
		}
		p.Rows = append(p.Rows, r)
	}
	return p
}

// defaultName is a label as it reads in the middle of a sentence: "Health
// check" becomes "health check", but "CPU" stays.
func defaultName(label string) string {
	if len(label) > 1 && label[1] >= 'A' && label[1] <= 'Z' {
		return label
	}
	return strings.ToLower(label[:1]) + label[1:]
}

// webhookView is the webhook section. URL is the whole webhook address with
// its token, set only in the response that created the token (it is shown
// once and never stored).
type webhookView struct {
	// Never says the app was never deployed, so the webhook's first call deploys it.
	Never   bool
	Enabled bool
	Created when
	URL     string
	// Call is the curl line that calls the webhook, without the token: drawn once a token exists.
	Call string
}

// deployTokenView is a deploy token just made, shown once.
type deployTokenView struct {
	Name  string
	Value string
}

// deployTokenSection is the Configure tab's "Deploy token" section. Token is set
// only in the response that made one. Scope is where the app is (the token covers
// its name in its project) and URL the console's address for the example.
type deployTokenSection struct {
	Token *deployTokenView
	Scope app.Place
	URL   string
	// ProjectToken is set when the person may make a token for the whole project (its settings' Deploy
	// token form), so the panel points there.
	ProjectToken bool
}

// deleteView is the delete section. Goes says what will be removed; Error is
// about the name field, Notice about the delete as a whole (Nomad could not
// do its part). Either one opens the confirmation, so the message is in view.
type deleteView struct {
	ID     string
	Goes   sentence
	Error  sentence
	Notice sentence
}

func (d deleteView) Open() bool { return len(d.Error) > 0 || len(d.Notice) > 0 }

// configureTab is the body of the Configure tab (feature 021): per service the
// grid of Copies & size and Deploy, then per app the Domains and Secrets
// panels, then the panels the console needs besides.
type configureTab struct {
	ID string
	// Section is the section this page draws: overview, source, services or integrations (feature 059).
	Section string
	// Defined says the app has services; the Overview draws less without them.
	Defined bool
	// Overview holds the summaries of the Overview section; nil on the others.
	Overview *overviewView
	Compose  bool // the app was made from a Compose file: a note says a file replaces edits
	// ComposeForm is the Compose form drawn first when the app keeps its file
	// (feature 015); the definition is then read-only (Edit.ReadOnly).
	ComposeForm *composeView
	// Notice is a refusal of the tab as a whole: a per-field save that an app
	// edited through its Compose file doesn't take.
	Notice sentence
	// Copied says the app was just copied here from another environment and what
	// it still needs (feature 019); empty otherwise.
	Copied sentence
	// Define is the "Define the app" form of an app with no services yet
	// (feature 019.5); nil once it has a definition.
	Define *defineView
	// Stopped says the owner stopped the app: the forms have no submit, and the
	// Notice says to start it first.
	Stopped bool
	// NoConfigure says the person may only look at the definition (feature 053): no form, no Define,
	// no Delete. CanMaintain says they may make tokens for the app (the webhook and a deploy token).
	NoConfigure bool
	CanMaintain bool
	Edit        editView
	// Hardening is the app's state with the form that turns it on or off (feature 067).
	Hardening hardeningView
	Domains   domainsPanel
	// Site is what a static site app (feature 064) is made of, read-only: Source draws it in place of the
	// image forms. nil for any other app.
	Site    *siteConfig
	Secrets secretsPanel
	// Schedules is the app's schedules (feature 022), built-in ones included.
	Schedules schedulesPanel
	Webhook   webhookView
	Deploy    deployTokenSection
	Export    exportView
	Delete    deleteView
}

// domainsPanel is Configure's Domains panel: each host the app answers on, with
// the service it goes to (drawn when the app has several services), and the links
// to the page that manages them.
type domainsPanel struct {
	Rows []domainRow
	Many bool
	// CanAdd says the Domains page has a form to add one: not for a stopped app, whose
	// page has none. It can add one to an app that keeps its Compose file, through the
	// file's overlay (feature 023).
	CanAdd     bool
	ManageHref string
	AddHref    string
}

// domainRow is one domain of the app: the host, the service it goes to, and
// that service's container port, by name and number.
type domainRow struct {
	Host, Service, PortName string
	Port                    int
}

// domainRowsOf lists the app's domains in the order of its services.
func domainRowsOf(a app.App) []domainRow {
	var rows []domainRow
	for _, svc := range a.Services {
		for _, d := range svc.Domains {
			row := domainRow{Host: d.Host, Service: svc.Name, PortName: d.Port}
			for _, p := range svc.Ports {
				if p.Name == d.Port {
					row.Port = p.ContainerPort
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// secretsPanel is Configure's Secrets panel: the names of each service's
// secrets, never a value, and the link to the page that manages them.
type secretsPanel struct {
	Lines []secretLine // the services that have a secret
	Many  bool         // more than one service: each line starts with its name
	Count int
	// Variables is how many environment variables the app has, over all its services.
	Variables int
	Href      string
}

// schedulesPanel is Configure's Schedules panel (feature 022): a line per
// schedule of the app (failing ones first), the note "6 schedules · 2
// failing" that leads to the Schedules page, and the links to it.
type schedulesPanel struct {
	Lines []scheduleLine
	// Note is "6 schedules · 2 failing" ("1 schedule", "none failing"); "" when
	// there are none. It links to ManageHref.
	Note       string
	ManageHref string
	NewHref    string
}

// scheduleLine is "● rates-sync · every 15 minutes": Mark is the row's mark
// on the Schedules page.
type scheduleLine struct {
	Mark  string
	Name  string
	Words string
}

// schedulesPanelOf lays out an app's schedules for the panel. newest holds
// each schedule's newest run by ID (a missing one is none), which its mark
// reads, as the Schedules page's row does.
func schedulesPanelOf(appID string, list []service.Schedule, newest map[string]service.ScheduleRun) schedulesPanel {
	p := schedulesPanel{ManageHref: "/schedules?app=" + url.QueryEscape(appID), NewHref: "/schedules/new?app=" + url.QueryEscape(appID)}
	var failing, others []scheduleLine
	for _, sc := range list {
		words := strings.ReplaceAll(sc.Words, "`", "")
		if words != "" {
			words = strings.ToLower(words[:1]) + words[1:]
		}
		var run *service.ScheduleRun
		if r, ok := newest[sc.ID]; ok {
			run = &r
		}
		line := scheduleLine{Mark: scheduleMark(sc, run), Name: scheduleName(sc), Words: words}
		if sc.LastRun != nil && runFailed(sc.LastRun.Status) {
			failing = append(failing, line)
		} else {
			others = append(others, line)
		}
	}
	p.Lines = append(failing, others...)
	if len(list) > 0 {
		state := "none failing"
		if len(failing) > 0 {
			state = fmt.Sprintf("%d failing", len(failing))
		}
		p.Note = plural(len(list), "schedule") + " · " + state
	}
	return p
}

// secretLine is one service's secret names, in their stored order.
type secretLine struct {
	Service string
	Names   []string
}

// Summary is the sentence under the names: both counts, and that a secret's value is never here.
func (p secretsPanel) Summary() string {
	if p.Count == 0 && p.Variables == 0 {
		return "No variables or secrets."
	}
	return plural(p.Variables, "variable") + " · " + plural(p.Count, "secret") + ". Values of secrets are never shown here."
}

// Headline is "2 variables · 1 secret", the Overview's strong line.
func (p secretsPanel) Headline() string {
	if p.Variables == 0 && p.Count == 0 {
		return "No variables or secrets."
	}
	return plural(p.Variables, "variable") + " · " + plural(p.Count, "secret")
}

// secretsPanelOf lays out the stored app's secret names for the panel.
func secretsPanelOf(a app.App) secretsPanel {
	p := secretsPanel{Many: len(a.Services) > 1}
	for _, svc := range a.Services {
		p.Variables += len(svc.Env)
		if len(svc.Secrets) == 0 {
			continue
		}
		line := secretLine{Service: svc.Name}
		for _, sec := range svc.Secrets {
			line.Names = append(line.Names, sec.Name)
		}
		p.Count += len(line.Names)
		p.Lines = append(p.Lines, line)
	}
	return p
}

// defineView is the form that gives an app with no definition its first one:
// New app's image fields, posted with the revision the page was drawn from.
type defineView struct {
	Action   string
	Revision string
	Form     newAppForm
}

// editView is the form of the Configure tab: the inputs with what was typed
// (or what is stored), one form per service, and, after a refused stale save,
// what changed under the owner.
//
// An app that keeps its Compose file has no form to edit: ReadOnly is set, and
// Panels hold what its services are, one panel each (feature 015).
type editView struct {
	Action   string
	Form     editForm
	Services []editServiceView
	Many     bool // several services: each grid has a heading with its name
	Stale    *staleView
	ReadOnly bool
	Panels   []defPanel
}

// editServiceView is a service's inputs with the facts of it the form keeps.
// Also lists those facts (the grid's "Also set" panel); Prereq is set when the
// service's image can't be pulled for want of credentials.
type editServiceView struct {
	editService
	Also   []defRow
	Prereq *registryPrereq
	// Identities are the service's workload identities, which the form can't
	// change and a save keeps (spec 038).
	Identities []identityView
	// Placement is the service's Placement panel, with its own form (feature 042).
	Placement placementView
	// Scale is the service's Scaling panel, with its own form (feature 043).
	Scale scaleView
	// Security is the service's Security panel, read-only (feature 067).
	Security securityView
	// Build is the Build panel of a service built from a Git repository, with its Git access
	// (feature 050); nil for any other.
	Build *buildPanel
	// VolumeText is "volume uploads → /uploads", the head of the service's panel on Services; empty
	// without volumes. BackupLine is the service's backup policy in a sentence, read-only there; empty
	// without one. LeftAlone says which other services a save of this one leaves as they are.
	VolumeText, BackupLine, LeftAlone string
	// Served says the service serves an uploaded static site (feature 064): its image is Caddy's, and the
	// pages say "Served by Caddy" in place of an image reference.
	Served bool
	// SizeInFile says the service's copies and memory are inputs for an app that keeps its Compose
	// file: saving writes them into the file's text. SizeLocked is why they are read-only text instead (the
	// place in the file and the reason, drawn as "at <path>, <reason>"), nil when the file couldn't be read at all.
	SizeInFile bool
	SizeLocked *compose.EditError
}

// SizeText is the service's copies and size in words, for an app whose file sets them:
// "1 copy · 512 MB, up to 1 GB". A scaled service's count is the scaling rule's; a size left
// at the default says so.
func (s editServiceView) SizeText() string {
	copies := "1 copy"
	switch {
	case s.Scaled:
		copies = s.ScaleBounds + " copies"
	case s.Edit.Replicas != nil && *s.Edit.Replicas != 1:
		copies = strconv.Itoa(*s.Edit.Replicas) + " copies"
	}
	e := s.Edit
	size := "default size"
	if e.MemoryMB > 0 {
		size = memoryText(e.MemoryMB)
		if e.MemoryMaxMB > e.MemoryMB {
			size += ", up to " + memoryText(e.MemoryMaxMB)
		}
	} else if e.MemoryMaxMB > 0 {
		size = "up to " + memoryText(e.MemoryMaxMB)
	}
	if e.CPUMHz > 0 {
		size += ", " + strconv.Itoa(e.CPUMHz) + " MHz"
	}
	return copies + " · " + size
}

// registryPrereq is the grid's "Needs a container registry" notice (the
// handoff's InlinePrereq): what failed, and the link to where credentials go.
type registryPrereq struct {
	Reason sentence
	Href   string
}

// staleView is the panel after a save refused because the app changed since
// the form was opened: the fields where the app now differs from what was
// typed, with the app's current value.
type staleView struct {
	Diffs []staleDiff
}

// staleDiff is one such field.
type staleDiff struct {
	Service, Label, Current string
}

// editViewOf joins the form with the stored app it edits: the facts a service
// keeps come from the stored service of the same name.
func editViewOf(stored app.App, form editForm, stale *staleView, host string) editView {
	v := editView{Action: "/apps/" + stored.ID + "/configure", Form: form, Stale: stale, Many: len(form.Services) > 1}
	for _, s := range form.Services {
		sv := editServiceView{editService: s}
		for _, svc := range stored.Services {
			if svc.Name == s.Name {
				// The backup has its own line on the Services page; a site's Caddyfile is Caravana's,
				// written from the single-page setting (feature 064), so it isn't listed as the owner's.
				sv.Also = slices.DeleteFunc(alsoSet(svc, s, host), func(r defRow) bool {
					return r.Label == "Backup" || (svc.Site != nil && r.Label == "Files")
				})
				sv.Identities = identitiesOf(svc)
				sv.VolumeText = volumeText(svc)
				sv.BackupLine = backupLine(svc)
				sv.LeftAlone = leftAlone(stored, svc.Name)
				sv.Served = svc.Site != nil
			}
		}
		v.Services = append(v.Services, sv)
	}
	return v
}

// volumeText is the service's volumes as the head of its panel says them: "volume uploads → /uploads".
func volumeText(svc app.Service) string {
	parts := make([]string, len(svc.Volumes))
	for i, v := range svc.Volumes {
		parts[i] = "volume " + v.Name + " → " + v.Path
	}
	return strings.Join(parts, ", ")
}

// backupLine is the service's backup policy in a sentence ("Every day at 03:00 UTC, keeping 14."), "" when it has none.
func backupLine(svc app.Service) string {
	b := svc.Backup
	if b == nil {
		return ""
	}
	words := scheduleText(b.ScheduleOrDefault())
	if b.Automatic() {
		words += ", keeping " + strconv.Itoa(b.KeepOrDefault())
	}
	return strings.ToUpper(words[:1]) + words[1:] + "."
}

// leftAlone says which other services a save of the named one leaves as they are ("worker is left as it
// is."); "" when the app has no other.
func leftAlone(a app.App, name string) string {
	var others []string
	for _, svc := range a.Services {
		if svc.Name != name {
			others = append(others, svc.Name)
		}
	}
	switch len(others) {
	case 0:
		return ""
	case 1:
		return others[0] + " is left as it is."
	}
	return strings.Join(others[:len(others)-1], ", ") + " and " + others[len(others)-1] + " are left as they are."
}

// staleOf lists the fields where the app as stored now differs from what the
// form holds: the current values a refused stale save shows. Services the
// form doesn't have (added since it was drawn) are not listed; their sections
// are in the form that comes back.
func staleOf(current app.App, typed editForm) *staleView {
	now := formOf(current, "")
	v := &staleView{}
	for _, ns := range now.Services {
		ts, ok := typed.service(ns.Name)
		if !ok {
			continue
		}
		typedFields := ts.fields()
		for i, in := range ns.fields() {
			if !ns.shows(in.Name) || sameText(in.Field.Value, typedFields[i].Field.Value) {
				continue
			}
			label := in.Name
			for _, spec := range inputSpecs {
				if spec.Name == in.Name {
					label = spec.Label
				}
			}
			v.Diffs = append(v.Diffs, staleDiff{Service: ns.Name, Label: label, Current: currentText(in.Field.Value)})
		}
	}
	return v
}

// sameText compares two input values as the form does: line breaks and the
// space around the value don't count.
func sameText(a, b string) bool {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	return norm(a) == norm(b)
}

// currentText is an input's stored value on one line, for the stale panel.
func currentText(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "empty"
	}
	return strings.ReplaceAll(v, "\n", ", ")
}

// exportView is the Export section: a download of the live version's
// jobspec, or why there is none yet.
type exportView struct {
	Href string
	Note string
}

// exportOf finds the live version, the newest healthy deployment, among an
// app's deployments (newest first).
func exportOf(appID string, deployments []store.DeploymentRecord) exportView {
	for _, d := range deployments {
		if d.Status != store.StatusHealthy {
			continue
		}
		if d.Definition == nil {
			return exportView{Note: "The live version was deployed before caravana saved what each deployment deployed. Deploy the app again to export it."}
		}
		return exportView{Href: "/apps/" + appID + "/jobspec"}
	}
	return exportView{Note: "Nothing to export yet: the app has no healthy deployment."}
}

// dnsRows are the service's DNS settings, read-only: the servers, and the
// search domains and options when set. None when the service has no dns.
func dnsRows(svc app.Service) []defRow {
	if svc.DNS == nil || svc.DNS.Empty() {
		return nil
	}
	var rows []defRow
	if len(svc.DNS.Servers) > 0 {
		rows = append(rows, defRow{Label: "DNS servers", Values: svc.DNS.Servers})
	}
	if len(svc.DNS.Searches) > 0 {
		rows = append(rows, defRow{Label: "DNS search domains", Values: svc.DNS.Searches})
	}
	if len(svc.DNS.Options) > 0 {
		rows = append(rows, defRow{Label: "DNS options", Values: svc.DNS.Options})
	}
	return rows
}

// publishedRows are the service's published ports, read-only (spec 041): each
// as "3478 · tcp+udp → container 3478", and where they are open. host is the
// name of the server that runs the copy, "" when it isn't known. None when the
// service publishes nothing. The console doesn't edit them: the API and the
// Compose overlay do, and a save of the form keeps them.
func publishedRows(svc app.Service, host string) []defRow {
	var ports []string
	for _, p := range svc.Ports {
		if !p.IsPublished() {
			continue
		}
		protocol := p.Protocol
		if protocol == "" {
			protocol = app.ProtocolTCP
		}
		ports = append(ports, fmt.Sprintf("%d · %s → container %d", p.Published, protocol, p.ContainerPort))
	}
	if len(ports) == 0 {
		return nil
	}
	where := "this server"
	if host != "" {
		where = "server " + host
	}
	return []defRow{
		{Label: "Published ports", Values: ports},
		{Label: "Open on", Values: []string{"the address of " + where + ", while the copy runs"}},
		{Label: "Set through", Values: []string{"the API or the Compose overlay"}},
	}
}

// limitRows are the service's ulimits and sysctls, read-only, sorted: "Limits" in words ("nofile 65536 (soft) ·
// 65536 (hard)" when the two differ, "nofile 65536" and "memlock unlimited" when they don't) and "Kernel settings"
// as "name = value". None when it sets neither.
func limitRows(svc app.Service) []defRow {
	var rows []defRow
	if len(svc.Ulimits) > 0 {
		var limits []string
		for _, name := range slices.Sorted(maps.Keys(svc.Ulimits)) {
			u := svc.Ulimits[name]
			if u.Soft == u.Hard {
				limits = append(limits, name+" "+limitWord(u.Soft))
				continue
			}
			limits = append(limits, name+" "+limitWord(u.Soft)+" (soft) · "+limitWord(u.Hard)+" (hard)")
		}
		rows = append(rows, defRow{Label: "Limits", Values: limits})
	}
	if len(svc.Sysctls) > 0 {
		var sysctls []string
		for _, k := range slices.Sorted(maps.Keys(svc.Sysctls)) {
			sysctls = append(sysctls, k+" = "+svc.Sysctls[k])
		}
		rows = append(rows, defRow{Label: "Kernel settings", Values: sysctls})
	}
	return rows
}

// limitWord is a limit as words: -1 is "unlimited".
func limitWord(v int64) string {
	if v == -1 {
		return "unlimited"
	}
	return strconv.FormatInt(v, 10)
}

// fileRows are the service's files, read-only, one line per file: the path, "mode 0640", and the size of the
// content or "from secret NAME", with the path and the name in mono. The content itself is not drawn (it may be
// long; the Compose file or the API has it). None when the service has none.
func fileRows(svc app.Service) []defRow {
	if len(svc.Files) == 0 {
		return nil
	}
	var lines []sentence
	for _, f := range svc.Files {
		line := sentence{mono(f.Path), plain(" · mode " + f.Perms() + " · ")}
		if f.Secret != "" {
			line = append(line, plain("from secret "), mono(f.Secret))
		} else {
			line = append(line, plain(humanBytes(int64(len(f.Content)))))
		}
		lines = append(lines, line)
	}
	return []defRow{{Label: "Files", Lines: lines}}
}

// alsoSet lists the facts of a service the form can't change and a save keeps,
// for the grid's "Also set" panel: the entrypoint, the command and its
// arguments, the volumes (mount → name), the backup, and the ports and health
// check port the form has no input for, and the DNS settings, ulimits, sysctls and files. Nothing when
// none is set.
func alsoSet(svc app.Service, s editService, host string) []defRow {
	var rows []defRow
	if len(svc.Entrypoint) > 0 {
		rows = append(rows, defRow{Label: "Entrypoint", Values: []string{strings.Join(svc.Entrypoint, " ")}})
	}
	rows = append(rows, dnsRows(svc)...)
	rows = append(rows, limitRows(svc)...)
	rows = append(rows, fileRows(svc)...)
	rows = append(rows, publishedRows(svc, host)...)
	if svc.Command != "" {
		rows = append(rows, defRow{Label: "Command", Values: []string{svc.Command}})
	}
	if len(svc.Args) > 0 {
		rows = append(rows, defRow{Label: "Arguments", Values: []string{strings.Join(svc.Args, " ")}})
	}
	if len(svc.Ports) > 0 && !s.ShowPort {
		var ports []string
		for _, p := range svc.Ports {
			ports = append(ports, p.Name+" → "+strconv.Itoa(p.ContainerPort))
		}
		rows = append(rows, defRow{Label: "Ports", Values: ports})
	}
	if svc.Health != nil && svc.Health.Port != "" && len(svc.Ports) > 1 {
		rows = append(rows, defRow{Label: "Check port", Values: []string{svc.Health.Port}})
	}
	if len(svc.Volumes) > 0 {
		var volumes []string
		for _, v := range svc.Volumes {
			text := v.Path + " → " + v.Name
			if v.ReadOnly {
				text += " (read-only)"
			}
			volumes = append(volumes, text)
		}
		rows = append(rows, defRow{Label: "Volumes", Values: volumes})
	}
	if b := svc.Backup; b != nil {
		rows = append(rows, defRow{Label: "Backup", Values: []string{
			fmt.Sprintf("%s, %s, keeping %d", engineText(*b), scheduleText(b.ScheduleOrDefault()), b.KeepOrDefault())}})
	}
	if text := stopTimeoutText(svc); text != "" {
		rows = append(rows, defRow{Label: "Stop timeout", Values: []string{text}})
	}
	return rows
}

// stopTimeoutText says how long the service gets to stop before Nomad kills
// it: its own setting, or the default of a service with a volume. Empty when
// Nomad's own 5 s applies.
func stopTimeoutText(svc app.Service) string {
	switch {
	case svc.StopTimeout > 0:
		return strconv.Itoa(svc.StopTimeout) + " s"
	case len(svc.Volumes) > 0:
		return strconv.Itoa(app.VolumeStopTimeout) + " s (the default for a service with a volume)"
	}
	return ""
}

// servicePanels shows each service of the app as a panel of facts, for the
// Configure tab of an app that is edited through its Compose file: what the
// file and its overlay made, read-only, but for the domains, which the Domains
// panel lists. Environment values are shown, as the
// edit form shows them; secrets are not here (their names are in the Secrets
// section, their values nowhere).
func servicePanels(a app.App, host string) []defPanel {
	var out []defPanel
	for _, svc := range a.Services {
		rows := []defRow{{Label: "Image", Values: []string{svc.Image}}}
		if svc.Site != nil {
			rows[0] = defRow{Label: "Image", Lines: []sentence{plainS("Served by Caddy")}}
		}
		if len(svc.Env) > 0 {
			var env []string
			for _, v := range svc.Env {
				env = append(env, v.Name+"="+v.Value)
			}
			rows = append(rows, defRow{Label: "Environment", Values: env})
		}
		if len(svc.Entrypoint) > 0 {
			rows = append(rows, defRow{Label: "Entrypoint", Values: svc.Entrypoint})
		}
		rows = append(rows, dnsRows(svc)...)
		rows = append(rows, limitRows(svc)...)
		rows = append(rows, fileRows(svc)...)
		rows = append(rows, publishedRows(svc, host)...)
		if svc.Command != "" {
			rows = append(rows, defRow{Label: "Command", Values: []string{svc.Command}})
		}
		if len(svc.Args) > 0 {
			rows = append(rows, defRow{Label: "Arguments", Values: svc.Args})
		}
		var ports []string
		for _, p := range svc.Ports {
			ports = append(ports, p.Name+" → "+strconv.Itoa(p.ContainerPort))
		}
		rows = append(rows, defRow{Label: "Ports", Values: ports})
		// No Domains row: the Domains panel lists each domain once (feature 021, ruling 12).
		if svc.Replicas != nil {
			rows = append(rows, defRow{Label: "Copies", Values: []string{strconv.Itoa(*svc.Replicas)}})
		}
		if h := svc.Health; h != nil {
			check := "TCP"
			if h.Path != "" {
				check = h.Path
			}
			if h.Interval > 0 {
				check += ", every " + secondsText(h.Interval) + " s"
			}
			if h.Timeout > 0 {
				check += ", timeout " + secondsText(h.Timeout) + " s"
			}
			rows = append(rows, defRow{Label: "Health check", Values: []string{check}})
		}
		if r := svc.Resources; r.CPUMHz > 0 {
			rows = append(rows, defRow{Label: "CPU", Values: []string{strconv.Itoa(r.CPUMHz) + " MHz"}})
		}
		var memory []string
		if r := svc.Resources; r.MemoryMB > 0 {
			memory = append(memory, strconv.Itoa(r.MemoryMB)+" MB reserved")
		}
		if r := svc.Resources; r.MemoryMaxMB > 0 {
			memory = append(memory, "up to "+strconv.Itoa(r.MemoryMaxMB)+" MB")
		}
		rows = append(rows, defRow{Label: "Memory", Values: memory})
		var volumes []string
		for _, v := range svc.Volumes {
			text := v.Name + " → " + v.Path
			if v.ReadOnly {
				text += " (read-only)"
			}
			volumes = append(volumes, text)
		}
		rows = append(rows, defRow{Label: "Volumes", Values: volumes})
		if b := svc.Backup; b != nil {
			when := b.ScheduleOrDefault() + " (UTC)"
			if !b.Automatic() {
				when = scheduleText(b.ScheduleOrDefault())
			}
			rows = append(rows, defRow{Label: "Backup", Values: []string{
				fmt.Sprintf("%s, %s, keeping the last %d", engineText(*b), when, b.KeepOrDefault())}})
		}
		if text := stopTimeoutText(svc); text != "" {
			rows = append(rows, defRow{Label: "Stop timeout", Values: []string{text}})
		}
		panel := defPanelOf(svc.Name, rows)
		panel.Identities = identitiesOf(svc)
		out = append(out, panel)
	}
	return out
}

// whatGoes is the sentence that says what deleting the app removes (research
// R16): its copies stop, its addresses stop answering, its history and its
// webhook token are erased.
func whatGoes(a app.App, sum service.AppSummary, deployments int, hasToken bool) sentence {
	copies := sum.Status.WantedCopies
	verb := "stop"
	if copies == 1 {
		verb = "stops"
	}
	s := sentence{plain("Its " + copyCount(copies) + " " + verb)}
	var hosts []string
	for _, svc := range a.Services {
		for _, d := range svc.Domains {
			hosts = append(hosts, d.Host)
		}
	}
	if deployments == 0 {
		// Created and never deployed (feature 019.5): nothing runs, so nothing stops.
		s = sentence{plain("It was never deployed, so nothing is running.")}
	} else if len(hosts) > 0 {
		s = append(s, plain(" and "))
		for i, h := range hosts {
			switch {
			case i == 0:
			case i == len(hosts)-1:
				s = append(s, plain(" and "))
			default:
				s = append(s, plain(", "))
			}
			s = append(s, mono(h))
		}
		if len(hosts) == 1 {
			s = append(s, plain(" stops answering."))
		} else {
			s = append(s, plain(" stop answering."))
		}
	} else {
		s = append(s, plain("."))
	}

	var erased []string
	if deployments > 0 {
		erased = append(erased, plural(deployments, "deployment"))
	}
	if hasToken {
		erased = append(erased, "webhook token")
	}
	if len(erased) > 0 {
		be := "are"
		if len(erased) == 1 && (hasToken || deployments == 1) {
			be = "is"
		}
		s = append(s, plain(" Its "+strings.Join(erased, " and its ")+" "+be+" erased."))
	}

	var volumes []string
	for _, svc := range a.Services {
		for _, v := range svc.Volumes {
			volumes = append(volumes, v.Name)
		}
	}
	if len(volumes) > 0 {
		word, them := "volume", "it"
		if len(volumes) > 1 {
			word, them = "volumes", "them"
		}
		s = append(s, plain(" Its "+word+" "))
		for i, v := range volumes {
			switch {
			case i == 0:
			case i == len(volumes)-1:
				s = append(s, plain(" and "))
			default:
				s = append(s, plain(", "))
			}
			s = append(s, mono(v))
		}
		s = append(s, plain(" and the data in "+them+" are erased."))
	}
	if slices.ContainsFunc(a.Services, func(svc app.Service) bool { return svc.Backup != nil }) {
		s = append(s, plain(" Its backups stay in the backup destination."))
	}
	return append(s, plain(" This can't be undone."))
}

// maxEditBytes bounds the edit form: environment lists are long, but not this long.
const maxEditBytes = 256 << 10

// savedNote is what a refused deploy adds when the edit was already saved:
// the stored app has the new values, so the next save starts from them.
const savedNote = "The changes are saved; the failed attempt is on the Deployments tab."

// editedThroughFileNotice is the refusal of a per-field save on an app that
// keeps its Compose file (feature 015).
const editedThroughFileNotice = "This app is edited through its Compose file. Change the file above and deploy it."

// saveConfigure answers POST /apps/{id}/configure: it lays the posted form
// over the stored app (applyEdit) and saves and deploys it in one step, on
// the condition that the app still has the revision the form was drawn from.
// Success goes to the deployment's entry on the Deployments tab (a refusal
// draws the form again with everything typed, the message at its input).
func (s *server) saveConfigure(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, maxEditBytes)
	if err := r.ParseForm(); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			s.message(w, r, http.StatusRequestEntityTooLarge, "Too large", "That form is larger than 256 KiB.", "Shorten the longest field and try again.")
			return
		}
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form couldn't be read.", "Go back and try again.")
		return
	}
	// A form without its revision would save over whatever is there.
	revision := strings.TrimSpace(r.PostForm.Get("revision"))
	if revision == "" {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form has no revision.", "Open the Configure tab again and save from there.")
		return
	}
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	// An app that keeps its Compose file is edited through the file. The page
	// has no form to post here, so this is a hand-made post: saving fields
	// would deploy a definition the file doesn't say, and drop the file.
	if rec.Compose != nil {
		s.configurePage(w, r, http.StatusConflict, id, configureExtras{Section: sectionSource, Notice: sentence{plain(editedThroughFileNotice)}})
		return
	}

	form, ok := parseEditForm(r.PostForm, rec.App)
	if !ok {
		form.markFirstError()
		s.drawEdit(w, r, http.StatusUnprocessableEntity, rec.App, form, nil)
		return
	}
	edited := applyEdit(rec.App, form)
	deployment, err := s.svc.DeployIf(ctx, edited, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+deployment.Deployment.ID, http.StatusSeeOther)
		return
	}

	// Whatever happened, draw the form from the app as it is stored now: a
	// deploy that failed after saving, or a stale save, both left a newer one.
	fresh, getErr := s.svc.GetApp(ctx, id)
	switch {
	case errors.Is(getErr, store.ErrNotFound):
		s.appNotFound(w, r, id)
		return
	case getErr != nil:
		s.serverError(w, r, "read app", getErr)
		return
	}
	if errors.Is(err, service.ErrAppChanged) {
		form, _ = parseEditForm(r.PostForm, fresh.App)
		form.Revision = fresh.Revision
		s.drawEdit(w, r, http.StatusConflict, fresh.App, form, staleOf(fresh.App, form))
		return
	}
	form, _ = parseEditForm(r.PostForm, fresh.App)
	form.Revision = fresh.Revision
	status, ok := refuseEdit(&form, edited, err)
	if !ok {
		s.serverError(w, r, "save and deploy from the console", err)
		return
	}
	form.markFirstError()
	s.drawEdit(w, r, status, fresh.App, form, nil)
}

// drawEdit answers a refused save: the whole Configure tab, with what was typed
// and the message at its input. The forms are plain posts, so a refusal is a page.
func (s *server) drawEdit(w http.ResponseWriter, r *http.Request, status int, stored app.App, form editForm, stale *staleView) {
	s.configurePage(w, r, status, stored.ID, configureExtras{Section: sectionOfPost(r.PostForm, form), Form: &form, Stale: stale})
}

// refuseEdit says what a failed save looks like on the form: the message on
// the input it is about, or a sentence for the form as a whole, and the HTTP
// status. edited is the app that was sent, whose service order its field paths
// refer to. ok is false for errors the form has no words for.
func refuseEdit(f *editForm, edited app.App, err error) (status int, ok bool) {
	var fieldErr *app.FieldError
	var imageErr *deploy.ImageError
	var deployErr *service.DeployError

	// onInput puts a message on the input a model path belongs to.
	onInput := func(path, message string) bool {
		name, found := fieldFor(path, edited)
		if !found {
			return false
		}
		field, found := f.field(name)
		if !found {
			return false
		}
		field.Error = sentence{plain(message)}
		return true
	}
	// notice is a sentence for the form; a deploy that failed after the app
	// was saved says so, since the stored app has the changes.
	notice := func(parts ...part) {
		f.Notice = sentence(parts)
		switch {
		case deployErr != nil && len(parts) > 0:
			f.Notice = append(f.Notice, plain(" "+savedNote))
		case deployErr != nil:
			f.Notice = sentence{plain(savedNote)}
		}
	}
	_ = errors.As(err, &deployErr)

	switch {
	case errors.As(err, &fieldErr):
		if !onInput(fieldErr.Field, fieldMessage(fieldErr.Field, fieldErr.Message)) {
			notice(plain("caravana can't deploy this app: "), mono(fieldErr.Field), plain(" "+fieldErr.Message))
		} else if deployErr != nil {
			notice()
		}
		return http.StatusUnprocessableEntity, true
	case errors.As(err, &imageErr):
		status = http.StatusUnprocessableEntity
		if !errors.Is(err, deploy.ErrImageNotFound) && !errors.Is(err, deploy.ErrRegistryAuth) {
			status = http.StatusBadGateway // the registry couldn't answer: not the typed value's fault
		}
		if onInput(imageErr.Field, imageErr.Error()) {
			notice()
		} else {
			notice(plain(imageErr.Error()))
		}
		return status, true
	case errors.Is(err, deploy.ErrNomadUnavailable):
		if service.NomadTimedOut(err.Error()) {
			notice(plain(service.NomadTimedOutWords + ", so the deploy didn't start."))
		} else {
			notice(plain("Nomad can't be reached, so nothing was deployed."))
		}
		return http.StatusBadGateway, true
	case errors.Is(err, secrets.ErrUnavailable):
		notice(plain("The secret store refused the change, so nothing was deployed. The running copies keep their secrets."))
		return http.StatusBadGateway, true
	}
	// A job Nomad rejected, a job Caravana didn't create: the sentences of the Deploy form.
	status, sentenceOf, ok := refuseDeploy(&deployForm{}, err)
	if !ok {
		return 0, false
	}
	notice(sentenceOf...)
	return status, true
}

// alreadyDefinedNotice is the refusal of a "Define the app" post for an app that
// got its definition meanwhile (another tab, or a deploy through the API).
const alreadyDefinedNotice = "This app has a definition now. Edit it below, or open the tab again."

// defineApp answers POST /apps/{id}/define (feature 019.5): the Configure tab's
// "Define the app" form for an app that has no services yet. It builds the one
// service New app would build, from the same fields, and saves and deploys it
// on the condition that the app still has the revision the page was drawn from.
// Success goes to the deployment's entry; a refusal draws the tab again with
// what was typed.
func (s *server) defineApp(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, maxEditBytes)
	if err := r.ParseForm(); err != nil {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form couldn't be read.", "Go back and try again.")
		return
	}
	revision := strings.TrimSpace(r.PostForm.Get("revision"))
	if revision == "" {
		s.message(w, r, http.StatusBadRequest, "Bad request", "That form has no revision.", "Open the Configure tab again and define the app from there.")
		return
	}
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	if rec.App.Defined() {
		s.configurePage(w, r, http.StatusConflict, id, configureExtras{Section: sectionSource, Notice: sentence{plain(alreadyDefinedNotice)}})
		return
	}

	val := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	form := newForm()
	// The service is named like the app in its environment, as New app names it.
	form.Name.Value = cmp.Or(rec.Place.Name, rec.App.ID)
	form.Image.Value, form.Port.Value, form.Domain.Value, form.Health.Value = val("image"), val("port"), val("domain"), val("healthPath")
	a, ok := buildNewApp(&form, true)
	if !ok {
		form.markFirstError()
		s.configurePage(w, r, http.StatusUnprocessableEntity, id, configureExtras{Section: sectionSource, Define: &form})
		return
	}
	a.ID, a.Name, a.Source = id, rec.App.Name, rec.App.Source

	deployment, err := s.svc.DeployIf(ctx, a, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+deployment.Deployment.ID, http.StatusSeeOther)
		return
	}
	if errors.Is(err, service.ErrAppChanged) {
		s.configurePage(w, r, http.StatusConflict, id, configureExtras{Section: sectionSource, Notice: sentence{plain("The app changed since this page was drawn. Read what it is now, then define it again.")}})
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}

	status, ok := refuseNewApp(&form, id, err)
	if !ok {
		s.serverError(w, r, "define app from the console", err)
		return
	}
	var deployErr *service.DeployError
	if errors.As(err, &deployErr) {
		// The definition was saved before the deploy failed: the tab shows the app as
		// defined now, and says what went wrong and where the attempt is.
		s.configurePage(w, r, status, id, configureExtras{Section: sectionSource, Notice: append(form.firstProblem(), plain(" "+savedNote))})
		return
	}
	form.markFirstError()
	s.configurePage(w, r, status, id, configureExtras{Section: sectionSource, Define: &form})
}

// firstProblem is the sentence of the form's first error: its notice, or the
// message under the first field that has one.
func (f *newAppForm) firstProblem() sentence {
	if len(f.Notice) > 0 {
		return slices.Clone(f.Notice)
	}
	for _, in := range f.fields() {
		if len(in.Field.Error) > 0 {
			return slices.Clone(in.Field.Error)
		}
	}
	return nil
}

// addRegistryPrereqs gives a service the "Needs a container registry" notice
// when its image host has no credentials in Settings › Registries and the app's
// last deploy failed on the image: the registry refused the credentials, or the
// image wasn't found (the registry's own words name the host, so a failure of
// another host's image doesn't point at this one). A read that fails leaves the
// notice out: it is a hint, not a fact the page rests on.
func (s *server) addRegistryPrereqs(ctx context.Context, tab *configureTab, sum service.AppSummary) {
	last := sum.LastDeployment
	if last == nil || (last.Status != store.StatusFailed && last.Status != store.StatusReverted) {
		return
	}
	regs, err := s.svc.Registries(ctx)
	if err != nil {
		s.log.Error("read registries for the Configure tab", "app", sum.App.ID, "error", err)
		return
	}
	have := map[string]bool{}
	for _, r := range regs {
		have[r.Host] = true
	}
	for i := range tab.Edit.Services {
		for _, svc := range sum.App.Services {
			if svc.Name == tab.Edit.Services[i].Name {
				tab.Edit.Services[i].Prereq = registryPrereqFor(svc.Image, have, last.Error)
			}
		}
	}
}

// registryPrereqFor is the notice for an image, or nil when there is no reason
// to show it: the host has credentials, or the failure wasn't about the image
// of that host.
func registryPrereqFor(image string, have map[string]bool, deployError string) *registryPrereq {
	ref, err := registry.Parse(image)
	if err != nil || have[ref.Registry] {
		return nil
	}
	msg := strings.ToLower(deployError)
	if !strings.Contains(msg, ref.Registry) || !(registryRefused(deployError) || strings.Contains(msg, "image not found")) {
		return nil
	}
	return &registryPrereq{
		Reason: sentence{plain("The last deploy couldn't pull "), mono(image), plain(". If the image is private, add credentials for "), mono(ref.Registry), plain(" and deploy again.")},
		Href:   registriesHref,
	}
}

// publishHost is the name of the server that opens a's published ports: the
// one that runs Traefik, the first. "" when a publishes nothing, or when the
// installation has no managed servers (a host not yet rerun, the lab): the
// page then says "this server".
func (s *server) publishHost(ctx context.Context, a app.App) string {
	publishes := false
	for _, svc := range a.Services {
		publishes = publishes || svc.Publishes()
	}
	if !publishes {
		return ""
	}
	view, err := s.svc.ListServers(ctx)
	if err != nil {
		return ""
	}
	for _, sv := range view.Servers {
		if sv.Managed && sv.Ingress {
			return sv.Name
		}
	}
	return ""
}

// addPlacement gives every service's panel its Placement: a form of its own for an app edited in the
// console, the rules read-only for an app that keeps its Compose file. draft is what a refused post typed.
func (s *server) addPlacement(r *http.Request, tab *configureTab, sum service.AppSummary, draft *placementPost) {
	servers := s.serverNames(r)
	stopped := sum.StoppedAt != nil
	for _, svc := range sum.App.Services {
		for i := range tab.Edit.Services {
			if tab.Edit.Services[i].Name == svc.Name {
				tab.Edit.Services[i].Placement = placementViewOf(sum.App.ID, sum.Revision, svc, servers, sum.Compose == nil, stopped, draft)
			}
		}
		for i := range tab.Edit.Panels {
			if tab.Edit.Panels[i].Title == svc.Name {
				v := placementViewOf(sum.App.ID, sum.Revision, svc, servers, false, stopped, nil)
				tab.Edit.Panels[i].Placement = &v
			}
		}
	}
}

// addScale gives every service's panel its Scaling: a form of its own for an app edited in the console,
// the rule read-only for an app that keeps its Compose file. draft is what a refused post typed.
func addScale(tab *configureTab, sum service.AppSummary, draft *scalePost) {
	stopped := sum.StoppedAt != nil
	for _, svc := range sum.App.Services {
		for i := range tab.Edit.Services {
			if tab.Edit.Services[i].Name == svc.Name {
				tab.Edit.Services[i].Scale = scaleViewOf(sum.App.ID, sum.Revision, svc, sum.Compose == nil, stopped, draft)
			}
		}
		for i := range tab.Edit.Panels {
			if tab.Edit.Panels[i].Title == svc.Name {
				v := scaleViewOf(sum.App.ID, sum.Revision, svc, false, stopped, nil)
				tab.Edit.Panels[i].Scale = &v
			}
		}
	}
}
