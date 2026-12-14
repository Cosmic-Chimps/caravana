package ui

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// The SSH and open ports page (feature 069, designer's rulings R1-R33): /ops/servers/{name}/ssh-and-ports,
// what on a server is open to the internet and who logs in over SSH. It reads only service.ServerSecurity,
// the same view the API's GET /v1/servers/{name}/security answers, and changes nothing: no form, no post.
// The words are the designer's; they are written once, here.

// sshPage is the whole page. Missing is set for a name no server has.
type sshPage struct {
	pageData
	Name    string
	Back    string
	Missing *srvMissing
	View    sshView
}

// sshView is what the page draws, built from the service's view by sshViewOf (a pure function).
type sshView struct {
	Lede sentence
	// Read is "Last read 3 min ago."'s time; Text is empty when no reading has come.
	Read when
	// Stale is the notice of a server that hasn't reported for a while (R9): the sections are its last reading.
	Stale sentence
	// Why is the one line that says why there is no reading (R6-R8), drawn in place of SSH, Fail2ban and
	// Logins, as a line of the ssh-unread partial without an agent's error. Open ports still lists the ports apps
	// publish on the server.
	Why    *sshUnread
	Ports  *sshPorts
	SSH    *sshSSH
	F2B    *sshFail2ban
	Logins *sshLogins
}

// sshLine is one line of a panel: a mark and a sentence. Mark is "" for a line with none.
type sshLine struct {
	Mark string
	Text sentence
}

// sshUnread is the line of a part the agent couldn't read, or read only in part, with the idle mark, and the
// agent's own error under it when it sent one (follow-up R8, wtkz W3, W7, W8, z82j F1).
type sshUnread struct {
	Text       sentence
	AgentError string
}

// sshCmd is a command to copy: its id for the Copy button and its text.
type sshCmd struct {
	ID, Text string
}

// sshPorts is the Open ports section.
type sshPorts struct {
	// Line is the line above the table (R11): the firewall is off or missing, or has rules the agent doesn't read.
	Line *sshLine
	// Unread is the firewall's line instead of Line when the agent couldn't read it, with the agent's error (z82j F1).
	Unread *sshUnread
	// Cut is the line under the firewall's (follow-up R4, R5, z82j F3): the agent cut the list of sockets, so some
	// aren't listed.
	Cut *sshLine
	// Error is the line under Cut when the agent couldn't read every socket (wtkz W2, W3, W5): what it read is listed.
	Error *sshUnread
	// Empty says the agent found no socket on a public address (no row to draw).
	Empty sentence
	Rows  []sshPortRow
	// Marked says a row has the needs-you mark, so every row's port makes room for it and the ports line up.
	Marked bool
	// Notes are the lines under the table, each only when a row of its kind exists (R17).
	Notes []sentence
}

// sshPortRow is one row of the table: one port and protocol.
type sshPortRow struct {
	Kind     string // the service's kind of socket: the notes under the table look for each kind
	NeedsYou bool
	Port     string
	Listens  []string
	Program  string
	What     sentence
	// Database says an app publishes a database port: the template draws R18's second line under What
	// ("Anyone can reach this database and try its password.").
	Database bool
	Firewall string
}

// sshSSH is the SSH section.
type sshSSH struct {
	Error *sshUnread
	Rows  []sshRow
	// Fix is R20's text and command, when password login is on.
	Fix    sentence
	FixCmd sshCmd
}

// sshRow is one row of the SSH section: the label, the value (Mono when it is a number), sshd's own setting
// as the note.
type sshRow struct {
	Label string
	Mark  bool
	Value string
	Mono  bool
	Note  sentence
}

// sshFail2ban is the Fail2ban section.
type sshFail2ban struct {
	State *sshLine
	// Error is the line under State when the agent couldn't read Fail2ban (State is nil then), or read some jails
	// and not every one (follow-up R7).
	Error *sshUnread
	// Cmd is the command that fixes the state, when there is one.
	Cmd   *sshCmd
	Jails []sshJail
}

// sshJail is one jail and the addresses it holds.
type sshJail struct {
	Name                  string
	BannedNow, BannedAll  string
	FailingNow, FailedAll string
	Banned                []string
	BannedCount           string
	More                  int64
	HasBans               bool
}

// sshLogins is the Logins over SSH section.
type sshLogins struct {
	Error    *sshUnread
	Accepted []sshLogin
	// Failed is the sentence of the failed panel (R25): "143 failed attempts." and, with attempts, the lead-in
	// of the list.
	Failed     string
	FailedLead string
	Top        []sshFailedFrom
}

// sshLogin is one accepted login.
type sshLogin struct {
	When       clockTime
	User       string
	Method     string
	MethodMono bool
	From       string
}

// sshFailedFrom is one of the addresses that tried most.
type sshFailedFrom struct {
	From  string
	Count string
	Unit  string
}

// The commands on the page (R20, R21): the ones the owner runs on the server, over SSH.
const (
	sshReloadCmd = "sudo systemctl reload ssh"
	f2bEnableCmd = "sudo systemctl enable --now fail2ban"
	f2bInstall   = "sudo apt install fail2ban"
)

// ---- the handlers ------------------------------------------------------------------------------

// showSSHPorts answers GET /ops/servers/{name}/ssh-and-ports (through showServerSub).
func (s *server) showSSHPorts(w http.ResponseWriter, r *http.Request, name string) {
	ctx := r.Context()
	v, err := s.svc.ServerSecurity(ctx, name)
	if err != nil && !errors.Is(err, service.ErrServerNotFound) {
		s.serverError(w, r, "draw the SSH and open ports page", err)
		return
	}
	page := sshPage{Name: name, Back: serverHref(name)}
	title, crumbs := name+" · SSH and open ports", []crumb{{Label: "Servers", Href: "/ops/servers"},
		{Label: name, Href: page.Back}, {Label: "SSH and open ports"}}
	status := http.StatusOK
	if err != nil {
		// Like the server page's own 404: with one server it names that one, with several it points at the list.
		page.Missing, status = s.missingServer(ctx, name), http.StatusNotFound
		title, crumbs = "Server not found", []crumb{{Label: "Servers", Href: "/ops/servers"}, {Label: "Server not found"}}
	} else {
		pl, err := s.loadPlaces(ctx)
		if err != nil {
			s.serverError(w, r, "draw the SSH and open ports page", err)
			return
		}
		page.Name = v.Server
		page.View = sshViewOf(s.now().UTC(), v, pl)
	}
	head, err := s.shellPage(r, title, navOpsServer, crumbs...)
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	page.pageData = head
	s.render(w, status, "opsssh", page)
}

// ---- the view ----------------------------------------------------------------------------------

// sshViewOf builds what the page draws from the service's view, at now. Pure: the same view gives the same page.
func sshViewOf(now time.Time, v service.ServerSecurityView, pl places) sshView {
	out := sshView{Lede: sentence{plain("What on "), mono(v.Server),
		plain(" is open to the internet, and who logs in over SSH. Caravana's agent reads it every 5 minutes; nothing here changes the server.")}}
	if v.Reason == service.SecurityNoAgent || v.Reason == service.SecurityAgentTooOld {
		// No agent reads this server, or its agent doesn't read these: the lede says only what the page is for.
		out.Lede = sentence{plain("What on "), mono(v.Server), plain(" is open to the internet, and who logs in over SSH.")}
	}

	if v.Reason != "" {
		out.Why = &sshUnread{Text: securityWhy(v)}
		// The ports apps publish are the console's own knowledge, so they are listed without a reading.
		if rows := portRowsOf(v, pl, true); len(rows) > 0 {
			out.Ports = portsOf(v, rows)
		}
		return out
	}

	out.Read = when{Text: agoWords(now, v.ReadAt), Exact: v.ReadAt.UTC().Format("2006-01-02 15:04:05 UTC"), ISO: v.ReadAt.UTC().Format(time.RFC3339)}
	if v.Stale {
		out.Stale = sentence{plain("No report from the agent on "), mono(v.Server), plain(" for " + sinceWords(now, v.LastReport) + ". What follows is its last reading.")}
	}
	out.Ports = portsOf(v, portRowsOf(v, pl, false))
	out.SSH = sshOf(v.SSH)
	out.F2B = fail2banOf(v.Fail2ban)
	out.Logins = loginsOf(now, v.Logins)
	return out
}

// securityWhy is the line that says why a server has no reading (R6-R8).
func securityWhy(v service.ServerSecurityView) sentence {
	switch v.Reason {
	case service.SecurityNoAgent:
		return sentence{plain("SSH and open ports are read by Caravana's agent on the server. "), mono(v.Server), plain(" isn't a server Caravana manages.")}
	case service.SecurityAgentTooOld:
		return sentence{plain("The agent on "), mono(v.Server), plain(" is older and doesn't read SSH and open ports. Run the installer on it again to update it.")}
	}
	// After a restart the console holds no reading; it comes with the agent's next report, about 30 s on (R3).
	return sentence{plain("The agent on "), mono(v.Server), plain(" hasn't sent its first reading yet. It comes with the agent's next report.")}
}

// sinceWords says how long it has been since t, in the words of R9: "42 minutes", "3 hours", "2 days".
func sinceWords(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < 2*time.Hour:
		return plural(max(1, int(d/time.Minute)), "minute")
	case d < 48*time.Hour:
		return plural(int(d/time.Hour), "hour")
	}
	return plural(int(d/(24*time.Hour)), "day")
}

// ---- Open ports --------------------------------------------------------------------------------

// portRowsOf are the table's rows, in the service's order (R16). publishedOnly keeps the ports apps publish:
// what the console knows without the agent's sockets.
func portRowsOf(v service.ServerSecurityView, pl places, publishedOnly bool) []sshPortRow {
	var rows []sshPortRow
	for _, p := range v.Ports {
		if publishedOnly && p.Kind != service.SocketPublished {
			continue
		}
		row := sshPortRow{Kind: p.Kind, NeedsYou: p.NeedsYou, Port: p.Name(), Listens: listenWords(p.Addresses), Program: p.Process,
			What: portWhat(p, pl), Database: p.Database, Firewall: firewallWords(p.Firewall)}
		rows = append(rows, row)
	}
	return rows
}

// listenWords are a socket's addresses as the table writes them: an IPv6 wildcard is "[::]", as ss and netstat write it.
func listenWords(addresses []string) []string {
	out := slices.Clone(addresses)
	for i, a := range out {
		if a == "::" {
			out[i] = "[::]"
		}
	}
	return out
}

// portWhat is the "What it is" cell (R13). Traefik is never named, and an app never by its raw ID.
func portWhat(p service.SecurityPort, pl places) sentence {
	switch p.Kind {
	case service.SocketSSH:
		return plainS("SSH")
	case service.SocketTraefik:
		return plainS("Caravana: web traffic")
	case service.SocketWireGuard:
		return plainS("Caravana: network between servers")
	case service.SocketNomad:
		return plainS("Caravana: Nomad")
	case service.SocketCaravana:
		return plainS("Caravana: console")
	case service.SocketPublished:
		place := app.Place{Project: p.Project, Environment: p.Environment, Name: p.AppName}
		return join(plainS("Published by "), pl.label(place, p.AppID, "/"+p.Service))
	case service.SocketDocker:
		return plainS("Docker, outside Caravana")
	}
	return plainS("Not Caravana's or an app's")
}

// firewallWords is the Firewall cell (R14). "unknown" is for a firewall the agent couldn't read, or one with rules
// it didn't keep that might cover the port (the line above the table says so).
func firewallWords(verdict string) string {
	switch verdict {
	case service.SecurityFWAllowed:
		return "lets it in"
	case service.SecurityFWBlocked:
		return "blocks it"
	case service.SecurityFWBypassed:
		return "goes around it"
	case service.SecurityFWNoFirewall:
		return "off"
	}
	return "unknown"
}

// portsOf is the Open ports section: the line above the table (R11), the rows and the notes under them (R17).
func portsOf(v service.ServerSecurityView, rows []sshPortRow) *sshPorts {
	out := &sshPorts{Rows: rows}
	out.Marked = slices.ContainsFunc(rows, func(r sshPortRow) bool { return r.NeedsYou })
	if fw := v.Firewall; fw != nil {
		switch fw.State {
		case service.FirewallInactive:
			out.Line = &sshLine{Mark: "warning", Text: sentence{plain("The firewall ("), mono("ufw"), plain(") is off, so every port here is open to the internet.")}}
		case service.FirewallNotInstalled:
			out.Line = &sshLine{Mark: "warning", Text: sentence{plain("There is no firewall ("), mono("ufw"), plain(" isn't installed), so every port here is open to the internet.")}}
		case service.FirewallUnreadable:
			out.Unread = &sshUnread{Text: sentence{plain("The agent couldn't read the firewall ("), mono("ufw"), plain("), so what it lets in isn't known.")}, AgentError: fw.Error}
		case service.FirewallActive:
			if fw.Truncated {
				out.Line = &sshLine{Mark: "idle", Text: sentence{plain("The firewall ("), mono("ufw"), plain(") has rules the agent doesn't read, so for a port marked unknown, one of them may let it in.")}}
			}
		}
	}
	if v.PortsTruncated {
		out.Cut = &sshLine{Mark: "idle", Text: plainS("The server has more open ports than the agent reads, so some aren't listed.")}
	}
	if v.PortsError != "" {
		// The agent sends the sockets it could read with its error. "may": a file it couldn't read may have held no
		// public socket, and with none read the console can't tell that from nothing read at all (wtkz W2, W5).
		out.Error = &sshUnread{Text: plainS("The agent couldn't read every open port on its last reading, so some may not be listed."), AgentError: v.PortsError}
	}
	if len(rows) == 0 && out.Error == nil {
		out.Empty = plainS("The agent found nothing listening on a public address.")
	}
	kind := func(k string) bool {
		return slices.ContainsFunc(rows, func(r sshPortRow) bool { return r.Kind == k })
	}
	if len(rows) > 0 && kind(service.SocketPublished) {
		out.Notes = append(out.Notes, plainS("A published port goes around the firewall: Nomad opens it while the app's copy runs, and the app's Compose file sets it."))
	}
	if kind(service.SocketDocker) {
		out.Notes = append(out.Notes, sentence{plain("Docker publishes its ports around the firewall too, so "), mono("ufw"), plain(" doesn't block them.")})
	}
	if len(rows) > 0 {
		out.Notes = append(out.Notes, plainS("Open to the internet means listening on a public address of the server with its firewall letting it in. A firewall at your hosting provider isn't seen from here."))
	}
	if v.PublishedUnavailable {
		out.Notes = append(out.Notes, plainS("Nomad can't be read right now, so the ports apps publish aren't listed."))
	}
	return out
}

// ---- SSH ---------------------------------------------------------------------------------------

// sshOf is the SSH section (R19, R20).
func sshOf(s *service.SecuritySSH) *sshSSH {
	out := &sshSSH{}
	switch {
	case s == nil:
		return out
	case s.Error != "":
		out.Error = &sshUnread{Text: plainS("The agent couldn't read sshd's settings on its last reading."), AgentError: s.Error}
		return out
	case !s.Known:
		out.Error = &sshUnread{Text: sentence{mono("sshd"), plain(" isn't installed on this server.")}}
		return out
	}

	pw := sshRow{Label: "Password login", Value: "off", Note: sentence{mono("PasswordAuthentication no")}}
	if s.PasswordLogin {
		pw.Mark, pw.Value = true, "on"
		var notes []string
		if s.PasswordAuthentication {
			notes = append(notes, "PasswordAuthentication yes")
		}
		if s.KeyboardInteractive && s.UsePAM {
			notes = append(notes, "KbdInteractiveAuthentication yes · UsePAM yes")
		}
		pw.Note = sentence{mono(strings.Join(notes, " · "))}
		out.Fix = sshFixWords(s)
		out.FixCmd = sshCmd{ID: "ssh-reload", Text: sshReloadCmd}
	}
	out.Rows = append(out.Rows, pw)

	if word, setting := rootLoginWords(s.RootLogin); word != "" {
		out.Rows = append(out.Rows, sshRow{Label: "Root login", Value: word, Note: sentence{mono("PermitRootLogin " + setting)}})
	}
	key := sshRow{Label: "Key login", Value: "off", Note: sentence{mono("PubkeyAuthentication no")}}
	if s.KeyLogin {
		key.Value, key.Note = "on", sentence{mono("PubkeyAuthentication yes")}
	}
	out.Rows = append(out.Rows, key)
	if s.MaxAuthTries > 0 {
		out.Rows = append(out.Rows, sshRow{Label: "Tries per connection", Value: strconv.Itoa(s.MaxAuthTries), Mono: true, Note: sentence{mono("MaxAuthTries")}})
	}
	if len(s.Ports) > 0 {
		label := "Port"
		if len(s.Ports) > 1 {
			label = "Ports"
		}
		ports := make([]string, len(s.Ports))
		for i, p := range s.Ports {
			ports[i] = strconv.Itoa(p)
		}
		out.Rows = append(out.Rows, sshRow{Label: label, Value: strings.Join(ports, ", "), Mono: true, Note: sentence{mono("Port")}})
	}
	return out
}

// rootLoginWords is the Root login row's value in words, and sshd's own value for its note (R19).
func rootLoginWords(rootLogin string) (word, setting string) {
	switch rootLogin {
	case "yes":
		return "allowed", "yes"
	case "keys_only":
		return "with a key only", "prohibit-password"
	case "forced_commands_only":
		return "only for set commands, with a key", "forced-commands-only"
	case "no":
		return "off", "no"
	}
	return "", ""
}

// sshFixFile is the file the fix creates. The installer writes none there; its 00- name makes sshd read it before
// the others (50-cloud-init.conf can turn passwords on), and sshd keeps the first value it reads (follow-up R1).
const sshFixFile = "/etc/ssh/sshd_config.d/00-caravana.conf"

// sshFixWords is R20's text as the follow-up's R1 and R2 word it: the file to create with the settings that are
// on, then the command that follows.
func sshFixWords(s *service.SecuritySSH) sentence {
	var settings sentence
	switch {
	case s.PasswordAuthentication && s.KeyboardInteractive && s.UsePAM:
		settings = sentence{plain(" with the lines "), mono("PasswordAuthentication no"), plain(" and "), mono("KbdInteractiveAuthentication no")}
	case s.PasswordAuthentication:
		settings = sentence{plain(" with the line "), mono("PasswordAuthentication no")}
	default:
		settings = sentence{plain(" with the line "), mono("KbdInteractiveAuthentication no")}
	}
	return join(sentence{plain("To turn it off, create "), mono(sshFixFile)}, settings,
		plainS(", check from a second terminal that your key still logs in, then run:"))
}

// ---- Fail2ban ----------------------------------------------------------------------------------

// fail2banOf is the Fail2ban section (R21-R23).
func fail2banOf(f *service.SecurityFail2ban) *sshFail2ban {
	out := &sshFail2ban{}
	if f == nil {
		return out
	}
	switch f.State {
	case service.Fail2banUnreadable:
		out.Error = &sshUnread{Text: plainS("The agent couldn't read Fail2ban on its last reading."), AgentError: f.Error}
		return out
	case service.Fail2banNotInstalled:
		out.State = &sshLine{Mark: "idle", Text: plainS("Fail2ban isn't installed. It bans addresses that keep failing to log in. To install it:")}
		out.Cmd = &sshCmd{ID: "f2b-install", Text: f2bInstall}
		return out
	case service.Fail2banNotRunning:
		out.State = &sshLine{Mark: "warning", Text: plainS("Fail2ban is installed but isn't running, so it bans no one.")}
		out.Cmd = &sshCmd{ID: "f2b-enable", Text: f2bEnableCmd}
		return out
	}
	if len(f.Jails) == 0 {
		out.State = &sshLine{Mark: "warning", Text: plainS("Fail2ban is running with no jails, so it bans no one.")}
		return out
	}
	out.State = &sshLine{Mark: "healthy", Text: plainS("Fail2ban is running with " + plural(len(f.Jails), "jail") + ".")}
	if f.Error != "" {
		// Some jails were read and one wasn't: the count would leave that one out, and the agent keeps only its
		// first error, so how many are missing isn't known (follow-up R6-R8).
		out.State.Text = plainS("Fail2ban is running.")
		out.Error = &sshUnread{Text: plainS("The agent couldn't read every jail on its last reading, so some aren't listed."), AgentError: f.Error}
	}
	for _, j := range f.Jails {
		count := max(j.CurrentlyBanned, int64(len(j.Banned)))
		out.Jails = append(out.Jails, sshJail{Name: j.Name, BannedNow: strconv.FormatInt(j.CurrentlyBanned, 10), BannedAll: strconv.FormatInt(j.TotalBanned, 10),
			FailingNow: strconv.FormatInt(j.CurrentlyFailed, 10), FailedAll: strconv.FormatInt(j.TotalFailed, 10),
			Banned: j.Banned, BannedCount: strconv.FormatInt(count, 10), More: j.BannedMore, HasBans: count > 0})
	}
	return out
}

// ---- Logins ------------------------------------------------------------------------------------

// loginsOf is the Logins over SSH section (R24, R25).
func loginsOf(now time.Time, l *service.SecurityLogins) *sshLogins {
	out := &sshLogins{}
	if l == nil {
		return out
	}
	if l.Error != "" {
		out.Error = &sshUnread{Text: plainS("The agent couldn't read the SSH logins on its last reading."), AgentError: l.Error}
		return out
	}
	for _, a := range l.Accepted {
		at := a.At.UTC()
		clock := clockAt(at, shortDate(now, at)+", "+at.Format("15:04")+" UTC", localDate)
		method, isMono := loginMethod(a.Method)
		out.Accepted = append(out.Accepted, sshLogin{When: clock, User: a.User, Method: method, MethodMono: isMono, From: a.From})
	}
	switch {
	case l.Failed == 0:
		out.Failed = "No failed attempts."
	case l.Failed == 1:
		out.Failed = "1 failed attempt."
	default:
		out.Failed = strconv.FormatInt(l.Failed, 10) + " failed attempts."
	}
	if l.Failed > 0 && len(l.FailedTop) > 0 {
		out.FailedLead = "The address that tried most:"
		if len(l.FailedTop) > 1 {
			out.FailedLead = "The " + strconv.Itoa(len(l.FailedTop)) + " addresses that tried most:"
		}
	}
	for _, f := range l.FailedTop {
		unit := " attempts"
		if f.Count == 1 {
			unit = " attempt"
		}
		out.Top = append(out.Top, sshFailedFrom{From: f.From, Count: strconv.FormatInt(f.Count, 10), Unit: unit})
	}
	return out
}

// loginMethod is the Method cell: sshd's "publickey" is "key"; "password" stays; any other method is its own
// word, in mono.
func loginMethod(method string) (word string, inMono bool) {
	switch method {
	case "publickey":
		return "key", false
	case "password":
		return "password", false
	}
	return method, true
}

// sshPageHref is the page's address for a server; the sections' anchors are #ports, #ssh, #fail2ban and #logins.
func sshPageHref(name string) string {
	return "/ops/servers/" + url.PathEscape(name) + "/ssh-and-ports"
}
