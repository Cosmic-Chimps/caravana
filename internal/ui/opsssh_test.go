package ui

import (
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// The SSH and open ports page (feature 069, the designer's rulings R1-R33): its words, its rows and marks, its
// reasons, and that nothing on it changes anything.

// sentinelBan is an address seeded as a ban, a login and a failed source: the page shows it, and no needs-you
// sentence does (R31).
const sentinelBan = "203.0.113.77"

// sshBlock is the security block of a healthy server: SSH, web traffic and the mesh open behind an active
// firewall, key login only, Fail2ban running with the sentinel banned.
func sshBlock() *service.NodeSecurity {
	at := time.Now().UTC()
	return &service.NodeSecurity{
		ReadAt: at.Format(time.RFC3339),
		SSH: service.NodeSSH{Installed: true, Ports: []int{22}, PasswordAuthentication: "no", KbdInteractiveAuthentication: "no",
			UsePam: "yes", PubkeyAuthentication: "yes", PermitRootLogin: "prohibit-password", MaxAuthTries: 6},
		Fail2ban: service.NodeFail2ban{Installed: true, Running: true, Jails: []service.NodeJail{
			{Name: "sshd", CurrentlyFailed: 2, TotalFailed: 41, CurrentlyBanned: 1, TotalBanned: 3, Banned: []string{sentinelBan}}}},
		Sockets: service.NodeSockets{Interface: "eth0", Addresses: []string{"192.168.5.15"}, List: []service.NodeSocket{
			{Protocol: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd"},
			{Protocol: "tcp", Address: "::", Port: 22, Process: "sshd"},
			{Protocol: "tcp", Address: "0.0.0.0", Port: 80, Process: "traefik"},
			{Protocol: "tcp", Address: "0.0.0.0", Port: 443, Process: "traefik"},
			{Protocol: "udp", Address: "0.0.0.0", Port: 51820},
		}},
		Firewall: service.NodeFirewall{Installed: true, Active: true, DefaultIncoming: "deny", Allow: []service.NodeRule{
			{Ports: "22", Protocol: "tcp", From: "Anywhere"},
			{Ports: "80,443", Protocol: "tcp", From: "Anywhere"},
			{Ports: "51820", Protocol: "udp", From: "Anywhere"},
		}},
		Logins: service.NodeLogins{
			Accepted:  []service.NodeLogin{{At: at.Add(-2 * time.Hour).Format(time.RFC3339), User: "root", Method: "publickey", From: sentinelBan}},
			Failed:    318,
			FailedTop: []service.NodeFailedFrom{{From: sentinelBan, Count: 120}},
			LinesRead: 2210,
		},
	}
}

// syncSecurity has the first server (hel-1) report the block.
func (e *consoleEnv) syncSecurity(t *testing.T, token string, sec *service.NodeSecurity) {
	t.Helper()
	r := healthy(2)
	r.Security = sec
	if _, err := e.Svc.NodeSync(t.Context(), token, r); err != nil {
		t.Fatalf("NodeSync with a security block: %v", err)
	}
}

// sshPageOf syncs the block as hel-1 and draws its page.
func sshPageOf(t *testing.T, mutate func(*service.NodeSecurity)) (*consoleEnv, string) {
	t.Helper()
	e := serversEnv(t)
	sec := sshBlock()
	if mutate != nil {
		mutate(sec)
	}
	e.syncSecurity(t, e.firstToken(t), sec)
	resp, body := e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET the SSH and open ports page = %d\n%s", resp.StatusCode, text(body))
	}
	return e, body
}

// mainOf is the page's own content: the shell around it has its own controls, marks and "Security" in the sidebar.
func mainOf(body string) string {
	start, end := strings.Index(body, `<header class="cv-pagehead">`), strings.Index(body, "</main>")
	if start < 0 || end < start {
		return body
	}
	return body[start:end]
}

func mustContain(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s lacks %q:\n%s", what, want, got)
		}
	}
}

func mustNotContain(t *testing.T, what, got string, unwanted ...string) {
	t.Helper()
	for _, no := range unwanted {
		if strings.Contains(got, no) {
			t.Errorf("%s has %q:\n%s", what, no, got)
		}
	}
}

// ---- the page ---------------------------------------------------------------------------------

func TestSSHPageDrawsAKnownReading(t *testing.T) {
	_, full := sshPageOf(t, nil)
	body := mainOf(full)
	words := text(body)
	mustContain(t, "the page", words,
		"← hel-1",
		"SSH and open ports",
		"What on hel-1 is open to the internet, and who logs in over SSH. Caravana's agent reads it every 5 minutes; nothing here changes the server.",
		"Last read just now.",
		// Open ports (R12-R14): the rows with their words.
		"22/tcp 0.0.0.0 [::] sshd SSH lets it in",
		"80/tcp 0.0.0.0 traefik Caravana: web traffic lets it in",
		"51820/udp 0.0.0.0 — Caravana: network between servers lets it in",
		// The note that is always there (R17).
		"Open to the internet means listening on a public address of the server with its firewall letting it in. A firewall at your hosting provider isn't seen from here.",
		// SSH (R19): password off, no mark; root, key, tries, port.
		"Password login off PasswordAuthentication no",
		"Root login with a key only PermitRootLogin prohibit-password",
		"Key login on PubkeyAuthentication yes",
		"Tries per connection 6 MaxAuthTries",
		"Port 22 Port",
		"as sshd -T reports them",
		"Settings inside a Match block of sshd's configuration aren't seen here.",
		// Fail2ban (R21, R22).
		"Fail2ban is running with 1 jail.",
		"counts since Fail2ban last started",
		"sshd 1 3 2 41",
		"Banned addresses · 1",
		// Logins (R24, R25).
		"last 7 days",
		"root key "+sentinelBan,
		"Failed in the last 24 hours",
		"318 failed attempts. The address that tried most: "+sentinelBan+" 120 attempts",
	)
	// The sections, in order (R3), with their anchors.
	last := -1
	for _, id := range []string{`id="ports"`, `id="ssh"`, `id="fail2ban"`, `id="logins"`} {
		i := strings.Index(body, id)
		if i < 0 || i < last {
			t.Errorf("section %s is missing or out of order (%d after %d)", id, i, last)
		}
		last = i
	}
	// Password login is off, and the fix is not offered.
	mustNotContain(t, "a page with key login only", words, "To turn it off", "sudo systemctl reload ssh", "needs you")
	// No row is marked: nothing here needs the owner (R15).
	if n := strings.Count(body, "cv-mark-warning"); n != 0 {
		t.Errorf("%d warning marks on a page where nothing needs the owner", n)
	}
	// The title (R1), and no "Security" or Traefik in any words (R31).
	mustContain(t, "the title", full, "<title>hel-1 · SSH and open ports")
	mustNotContain(t, "the page", words, "Traefik", "Security")
}

// Nothing on the page changes anything (R5, R31): no form, no post, no primary button; the one control besides
// the disclosures is the Copy button of a command, hidden until the script shows it.
func TestSSHPageIsReadOnly(t *testing.T) {
	_, full := sshPageOf(t, func(s *service.NodeSecurity) {
		s.SSH.PasswordAuthentication = "yes"
		s.Fail2ban = service.NodeFail2ban{Installed: true}
	})
	body := mainOf(full)
	mustNotContain(t, "the page", body, "<form", `method="post"`, "cv-btn-primary", "hx-post")
	for _, button := range regexp.MustCompile(`<button[^>]*>`).FindAllString(body, -1) {
		// The shell's own controls (the sidebar, the account menu) aren't the page's: only its Copy buttons count.
		if strings.Contains(button, "data-copy") && !strings.Contains(button, " hidden") {
			t.Errorf("a Copy button isn't hidden: %s", button)
		}
	}
	if n := strings.Count(body, `data-copy="`); n != 2 {
		t.Errorf("%d Copy buttons, want 2 (the reload and Fail2ban's start)", n)
	}
	// Only the owner's pages: a member is refused (R1).
	e := serversEnv(t)
	member := e.memberCookie(t, service.RoleView)
	if resp, _ := e.do(t, request{path: "/ops/servers/hel-1/ssh-and-ports", cookies: []*http.Cookie{member}}); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a member's GET = %d, want 403", resp.StatusCode)
	}
	// An unknown server is a 404 page that says so, like the server page's.
	resp, nope := e.get(t, "/ops/servers/nowhere/ssh-and-ports")
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(text(nope), "No server called nowhere") {
		t.Errorf("an unknown server = %d\n%s", resp.StatusCode, text(nope))
	}
}

// Password login on is marked and explained (R19, R20); the page names the settings that are on.
func TestSSHPageOffersTheFixForPasswordLogin(t *testing.T) {
	for name, tc := range map[string]struct {
		mutate func(*service.NodeSecurity)
		note   string
		fix    string
	}{
		"password": {func(s *service.NodeSecurity) { s.SSH.PasswordAuthentication = "yes" }, "PasswordAuthentication yes",
			"To turn it off, create /etc/ssh/sshd_config.d/00-caravana.conf with the line PasswordAuthentication no, check from a second terminal that your key still logs in, then run:"},
		"keyboard": {func(s *service.NodeSecurity) { s.SSH.KbdInteractiveAuthentication = "yes" }, "KbdInteractiveAuthentication yes · UsePAM yes",
			"To turn it off, create /etc/ssh/sshd_config.d/00-caravana.conf with the line KbdInteractiveAuthentication no, check from a second terminal that your key still logs in, then run:"},
		"both": {func(s *service.NodeSecurity) {
			s.SSH.PasswordAuthentication, s.SSH.KbdInteractiveAuthentication = "yes", "yes"
		},
			"PasswordAuthentication yes · KbdInteractiveAuthentication yes · UsePAM yes",
			"To turn it off, create /etc/ssh/sshd_config.d/00-caravana.conf with the lines PasswordAuthentication no and KbdInteractiveAuthentication no, check from a second terminal that your key still logs in, then run:"},
	} {
		t.Run(name, func(t *testing.T) {
			_, full := sshPageOf(t, tc.mutate)
			body := mainOf(full)
			words := text(body)
			mustContain(t, "the page", words, "Password login needs you: on "+tc.note, tc.fix, "sudo systemctl reload ssh")
			if n := strings.Count(body, "cv-mark-warning"); n != 1 {
				t.Errorf("%d warning marks, want the one before \"on\"", n)
			}
			mustContain(t, "the mark", body, `cv-mark-warning" aria-hidden="true"></span><span class="sr-only">needs you: </span> on`)
		})
	}
}

// A port that is neither Caravana's nor an app's, open: the one row with the mark, first (R15, R16); the
// firewall's blocked ports last; Docker's and a published port's rows say they go around it.
func TestSSHPageRowsAndMarks(t *testing.T) {
	e := serversEnv(t)
	a := whoamiApp()
	a.Services[0].Ports = []app.Port{{Name: "http", ContainerPort: 80}, {Name: "db", ContainerPort: 5432, Published: 15432}}
	e.seed(t, a)
	e.Nomad.SetCopies(a.ID, api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", NodeName: "hel-1"})
	sec := sshBlock()
	sec.Sockets.List = append(sec.Sockets.List,
		service.NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 8080, Process: "node"},
		service.NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 3306, Process: "mysqld"},       // blocked by ufw
		service.NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 9000, Process: "docker-proxy"}, // Docker's
		service.NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 4646, Process: "nomad"})
	sec.Firewall.Allow = append(sec.Firewall.Allow, service.NodeRule{Ports: "8080", Protocol: "tcp", From: "Anywhere"})
	e.syncSecurity(t, e.firstToken(t), sec)
	_, body := e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	words := text(body)

	rows := regexp.MustCompile(`(?s)<div class="cv-sshrow" role="row">.*?</div>\s*</div>`).FindAllString(strings.SplitN(body, `id="ssh"`, 2)[0], -1)
	var marked []string
	for _, r := range rows {
		if strings.Contains(r, "cv-mark-warning") {
			marked = append(marked, text(r))
		}
	}
	// 8080 is allowed through ufw; 9000 is Docker's, which goes around it: both need the owner.
	if len(marked) != 2 || !strings.HasPrefix(marked[0], "needs you: 8080/tcp") || !strings.HasPrefix(marked[1], "needs you: 9000/tcp") {
		t.Errorf("marked rows = %q", marked)
	}
	mustContain(t, "the rows", words,
		"8080/tcp 0.0.0.0 node Not Caravana's or an app's lets it in",
		"9000/tcp 0.0.0.0 docker-proxy Docker, outside Caravana goes around it",
		"15432/tcp — — Published by whoami/web Anyone can reach this database and try its password. goes around it",
		"3306/tcp 0.0.0.0 mysqld Not Caravana's or an app's blocks it",
		"4646/tcp 0.0.0.0 nomad Caravana: Nomad blocks it",
		"A published port goes around the firewall: Nomad opens it while the app's copy runs, and the app's Compose file sets it.",
		"Docker publishes its ports around the firewall too, so ufw doesn't block them.",
	)
	// R16: the items, the published ports, SSH and Caravana's own, then the blocked ones.
	order := []string{"8080/tcp", "9000/tcp", "15432/tcp", "22/tcp", "80/tcp", "443/tcp", "51820/udp", "3306/tcp", "4646/tcp"}
	last := -1
	for _, port := range order {
		i := strings.Index(words, " "+port+" ")
		if i < 0 || i < last {
			t.Errorf("%s is missing or out of order in %s", port, words)
		}
		last = i
	}
	// The published row never names the app by its ID: the place label does (R13).
	mustNotContain(t, "the page", words, "Traefik")
}

// Under no firewall, every port says so (R11, R14).
func TestSSHPageSaysWhenThereIsNoFirewall(t *testing.T) {
	_, body := sshPageOf(t, func(s *service.NodeSecurity) { s.Firewall = service.NodeFirewall{Installed: true} })
	words := text(body)
	mustContain(t, "an inactive firewall", words, "The firewall (ufw) is off, so every port here is open to the internet.", "off")
	mustNotContain(t, "an inactive firewall", words, "lets it in")
	_, body = sshPageOf(t, func(s *service.NodeSecurity) { s.Firewall = service.NodeFirewall{} })
	mustContain(t, "a missing firewall", text(body), "There is no firewall (ufw isn't installed), so every port here is open to the internet.")
	// An active firewall says nothing above the table.
	_, body = sshPageOf(t, nil)
	mustNotContain(t, "an active firewall", text(body), "so every port here is open to the internet", "rules the agent doesn't read")
	// One with rules the agent didn't keep says why a port reads "unknown".
	_, body = sshPageOf(t, func(s *service.NodeSecurity) { s.Firewall.Truncated = true })
	mustContain(t, "a cut rule list", text(body), "The firewall (ufw) has rules the agent doesn't read, so for a port marked unknown, one of them may let it in.")
}

// A sockets list the agent cut says so above the table, with the idle mark, after the firewall's line when both
// show (follow-up R4, R5); a whole list says nothing.
func TestSSHPageSaysWhenThePortsListIsCut(t *testing.T) {
	const cut = "The server has more open ports than the agent reads, so some aren't listed."
	_, body := sshPageOf(t, nil)
	mustNotContain(t, "a whole list", text(body), cut)

	_, full := sshPageOf(t, func(s *service.NodeSecurity) { s.Sockets.Truncated, s.Firewall.Truncated = true, true })
	body = mainOf(full)
	words := text(body)
	mustContain(t, "a cut list", words, cut)
	fw := strings.Index(words, "The firewall (ufw) has rules the agent doesn't read")
	if at := strings.Index(words, cut); fw < 0 || at < fw || at > strings.Index(words, "Listens on") {
		t.Errorf("the cut-list line should come after the firewall's and before the table:\n%s", words)
	}
	mustContain(t, "the cut-list line", body, `cv-mark-idle" aria-hidden="true"></span><span>The server has more open ports than the agent reads`)
	if n := strings.Count(body, "<button"); n != strings.Count(body, "data-copy=") {
		t.Errorf("%d buttons: one isn't a command's Copy", n)
	}
}

// Fail2ban running with a jail the agent couldn't read: the state drops its count, a line says some jails aren't
// listed, the agent's error is under it, and the jails it read are listed (follow-up R6-R8).
func TestSSHPageSaysAJailWasntRead(t *testing.T) {
	const agentErr = `jail recidive: no "Currently failed" line`
	_, full := sshPageOf(t, func(s *service.NodeSecurity) { s.Fail2ban.Error = agentErr })
	body := mainOf(full)
	words := text(body)
	mustContain(t, "a jail unread", words, "Fail2ban is running. The agent couldn't read every jail on its last reading, so some aren't listed.",
		`The agent's error: `+agentErr, "Jail Banned now")
	mustNotContain(t, "a jail unread", words, "Fail2ban is running with")
	mustContain(t, "the error's markup", body, `<p class="cv-deploy-note cv-sshnote">The agent's error: <span class="cv-inline-mono text-fg-1 cv-sshnoteerr">jail recidive: no &#34;Currently failed&#34; line</span></p>`)

	// Without an error the count stays and neither line shows.
	_, full = sshPageOf(t, nil)
	words = text(mainOf(full))
	mustContain(t, "every jail read", words, "Fail2ban is running with 1 jail.")
	mustNotContain(t, "every jail read", words, "couldn't read every jail", "The agent's error")

	// No jail read at all: only the section's one line and the agent's error under it, no table (wtkz W7).
	_, full = sshPageOf(t, func(s *service.NodeSecurity) { s.Fail2ban.Error, s.Fail2ban.Jails = agentErr, nil })
	words = text(mainOf(full))
	mustContain(t, "no jail read", words, "The agent couldn't read Fail2ban on its last reading. The agent's error: "+agentErr)
	mustNotContain(t, "no jail read", words, "Fail2ban is running", "couldn't read every jail", "Banned now")
}

// An unread SSH or Logins section has the agent's error under its line; sshd not installed has none (wtkz W8).
func TestSSHPageShowsTheAgentsErrorOnUnreadSections(t *testing.T) {
	_, full := sshPageOf(t, func(s *service.NodeSecurity) {
		s.SSH = service.NodeSSH{Error: "sshd -T: exit status 255"}
		s.Logins = service.NodeLogins{Error: "journalctl: exit status 1"}
	})
	body := mainOf(full)
	words := text(body)
	mustContain(t, "unread sections", words,
		"The agent couldn't read sshd's settings on its last reading. The agent's error: sshd -T: exit status 255",
		"The agent couldn't read the SSH logins on its last reading. The agent's error: journalctl: exit status 1")
	ssh := body[strings.Index(body, `id="ssh"`):strings.Index(body, `id="fail2ban"`)]
	mustContain(t, "the SSH note in its space panel", ssh, `<p class="cv-deploy-note cv-sshnote">The agent's error: `)

	_, full = sshPageOf(t, func(s *service.NodeSecurity) { s.SSH = service.NodeSSH{} })
	words = text(mainOf(full))
	mustContain(t, "no sshd", words, "sshd isn't installed on this server.")
	if strings.Contains(words[strings.Index(words, "sshd isn't installed"):strings.Index(words, "Fail2ban")], "The agent's error") {
		t.Errorf("sshd not installed has an agent's error:\n%s", words)
	}
}

// The agent read some sockets and not all: they are listed, after the firewall's and the cut-list lines a line says
// some may not be, with the agent's error under it, and the agent's own rows stay in the table (wtkz W1-W6, W10).
func TestSSHPageListsAPartlyReadPortsList(t *testing.T) {
	const agentErr = "can't read /proc/net/udp6"
	const partly = "The agent couldn't read every open port on its last reading, so some may not be listed."
	_, full := sshPageOf(t, func(s *service.NodeSecurity) {
		s.Sockets.Error, s.Sockets.Truncated, s.Firewall.Truncated = agentErr, true, true
	})
	body := mainOf(full)
	words := text(body)
	mustContain(t, "a partly read list", words, partly+" The agent's error: "+agentErr, "22/tcp", "80/tcp", "443/tcp", "51820/udp")
	mustNotContain(t, "a partly read list", words, "The agent couldn't read the open ports", "The agent found nothing listening")
	fw, cut, at, table := strings.Index(words, "The firewall (ufw) has rules"), strings.Index(words, "The server has more open ports"),
		strings.Index(words, partly), strings.Index(words, "Listens on")
	if fw < 0 || cut < fw || at < cut || table < at {
		t.Errorf("the lines should go firewall, cut list, partly read, then the table:\n%s", words)
	}
	mustContain(t, "the partly read line and its note", body,
		`cv-mark-idle" aria-hidden="true"></span><span>`+html.EscapeString(partly)+"</span></p>\n"+
			`<p class="cv-deploy-note cv-sshnote">The agent's error: <span class="cv-inline-mono text-fg-1 cv-sshnoteerr">`+html.EscapeString(agentErr)+`</span></p>`)
	// The line is idle: the error adds no warning mark of its own to the panel.
	ports := body[strings.Index(body, `id="ports"`):strings.Index(body, `id="ssh"`)]
	if marks, rows := strings.Count(ports, "cv-mark-warning"), strings.Count(ports, "needs you: "); marks != rows {
		t.Errorf("%d warning marks in Open ports, %d rows that need you", marks, rows)
	}

	// No socket read: the same line and note, no "found nothing" and no table.
	_, full = sshPageOf(t, func(s *service.NodeSecurity) { s.Sockets.Error, s.Sockets.List = agentErr, nil })
	words = text(mainOf(full))
	mustContain(t, "no socket read", words, partly+" The agent's error: "+agentErr)
	mustNotContain(t, "no socket read", words, "The agent found nothing listening", "Listens on")
}

// The firewall's unread line has the agent's error under it, first in Open ports; with a cut and partly read list
// too, each line keeps its own note in order (z82j F1-F3, F5, F9 a, c).
func TestSSHPageShowsTheFirewallsError(t *testing.T) {
	const fwErr = "ufw: permission denied"
	const fwLine = "The agent couldn't read the firewall (ufw), so what it lets in isn't known."
	portsOf := func(body string) string {
		return body[strings.Index(body, `id="ports"`):strings.Index(body, `id="ssh"`)]
	}

	_, full := sshPageOf(t, func(s *service.NodeSecurity) { s.Firewall = service.NodeFirewall{Installed: true, Error: fwErr} })
	ports := portsOf(mainOf(full))
	words := text(ports)
	mustContain(t, "an unread firewall", words, fwLine+" The agent's error: "+fwErr)
	line := `<p class="cv-spacewhy cv-sshline"><span class="cv-mark cv-mark-lg cv-mark-idle" aria-hidden="true"></span><span>` +
		html.EscapeString("The agent couldn't read the firewall (")
	mustContain(t, "the firewall's line, idle, and its note", ports, line,
		html.EscapeString(", so what it lets in isn't known.")+"</span></p>\n"+
			`<p class="cv-deploy-note cv-sshnote">The agent's error: <span class="cv-inline-mono text-fg-1 cv-sshnoteerr">`+html.EscapeString(fwErr)+`</span></p>`)
	if first := strings.Index(ports, `<p class="cv-spacewhy cv-sshline"`); first < 0 || first != strings.Index(ports, line) {
		t.Errorf("the firewall's line isn't the first line of Open ports:\n%s", words)
	}
	if strings.Contains(ports, "cv-mark-warning") && strings.Count(ports, "cv-mark-warning") != strings.Count(ports, "needs you: ") {
		t.Errorf("the firewall's error adds a warning mark to Open ports:\n%s", words)
	}
	if note, table := strings.Index(words, "The agent's error: "+fwErr), strings.Index(words, "Listens on"); table < note {
		t.Errorf("the note should come before the table (F5):\n%s", words)
	}

	// The firewall, the sockets list cut and the sockets partly read: five lines in order, two notes, each its own.
	const portsErr = "can't read /proc/net/udp6"
	_, full = sshPageOf(t, func(s *service.NodeSecurity) {
		s.Firewall = service.NodeFirewall{Installed: true, Error: fwErr}
		s.Sockets.Error, s.Sockets.Truncated = portsErr, true
	})
	ports = portsOf(mainOf(full))
	words = text(ports)
	at := []int{
		strings.Index(words, fwLine),
		strings.Index(words, "The agent's error: "+fwErr),
		strings.Index(words, "The server has more open ports than the agent reads"),
		strings.Index(words, "The agent couldn't read every open port on its last reading, so some may not be listed. The agent's error: "+portsErr),
		strings.Index(words, "Listens on"),
	}
	for i := 1; i < len(at); i++ {
		if at[0] < 0 || at[i] <= at[i-1] {
			t.Fatalf("the lines should go firewall and its note, cut list, partly read and its note, then the table:\n%s", words)
		}
	}
	if n := strings.Count(ports, `class="cv-deploy-note cv-sshnote"`); n != 2 {
		t.Errorf("%d notes in Open ports, want 2:\n%s", n, words)
	}
	// The same text twice stays two notes.
	_, full = sshPageOf(t, func(s *service.NodeSecurity) {
		s.Firewall = service.NodeFirewall{Installed: true, Error: portsErr}
		s.Sockets.Error = portsErr
	})
	if n := strings.Count(portsOf(mainOf(full)), `class="cv-deploy-note cv-sshnote">The agent's error: <span class="cv-inline-mono text-fg-1 cv-sshnoteerr">`+html.EscapeString(portsErr)+"<"); n != 2 {
		t.Errorf("%d notes with the same error, want 2", n)
	}
}

// The firewall's lines, drawn as the page draws them: an unread firewall with an empty error has the line alone; off,
// missing and active with rules the agent doesn't read keep their marks and have no note (z82j F1, F6, F9 b, d).
func TestSSHViewFirewallLines(t *testing.T) {
	srv := newTestServer(t, newUIEnv(t, true, ""))
	draw := func(t *testing.T, p *sshPorts) string {
		t.Helper()
		var b strings.Builder
		if err := srv.pages["opsssh"].ExecuteTemplate(&b, "ssh-ports", p); err != nil {
			t.Fatalf("draw Open ports: %v", err)
		}
		return b.String()
	}
	const unread = "The agent couldn't read the firewall (ufw), so what it lets in isn't known."

	v := knownView()
	v.Firewall = &service.SecurityFirewall{State: service.FirewallUnreadable}
	p := sshViewOf(sshNow, v, places{}).Ports
	if p.Line != nil || p.Unread == nil || p.Unread.Text.String() != unread || p.Unread.AgentError != "" {
		t.Fatalf("an unread firewall with no error = line %+v, unread %+v", p.Line, p.Unread)
	}
	body := draw(t, p)
	mustContain(t, "an unread firewall with no error", text(body), unread)
	mustContain(t, "an unread firewall with no error", body, `cv-mark-idle" aria-hidden="true"></span><span>`+html.EscapeString("The agent couldn't read the firewall ("))
	mustNotContain(t, "an unread firewall with no error", body, "The agent's error:", "cv-sshnote")

	for _, tc := range []struct {
		name, mark, words string
		fw                service.SecurityFirewall
	}{
		{"off", "warning", "The firewall (ufw) is off, so every port here is open to the internet.", service.SecurityFirewall{State: service.FirewallInactive}},
		{"missing", "warning", "There is no firewall (ufw isn't installed), so every port here is open to the internet.", service.SecurityFirewall{State: service.FirewallNotInstalled}},
		{"rules not read", "idle", "The firewall (ufw) has rules the agent doesn't read, so for a port marked unknown, one of them may let it in.", service.SecurityFirewall{State: service.FirewallActive, Truncated: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := knownView()
			v.Firewall = &tc.fw
			p := sshViewOf(sshNow, v, places{}).Ports
			if p.Unread != nil || p.Line == nil || p.Line.Mark != tc.mark || p.Line.Text.String() != tc.words {
				t.Fatalf("line %+v, unread %+v; want the %s mark and %q", p.Line, p.Unread, tc.mark, tc.words)
			}
			body := draw(t, p)
			mustContain(t, tc.name, text(body), tc.words)
			mustNotContain(t, tc.name, body, "The agent's error:", "cv-sshnote")
		})
	}
}

// The words of a server with no reading (R6-R8), and the ports apps publish, which the console knows without one.
func TestSSHPageSaysWhyThereIsNoReading(t *testing.T) {
	// A server Caravana doesn't manage: the lab's node.
	e := srvEnv(t)
	resp, body := e.get(t, "/ops/servers/lab/ssh-and-ports")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET the lab's page = %d", resp.StatusCode)
	}
	words := text(body)
	mustContain(t, "an unmanaged server", words, "SSH and open ports are read by Caravana's agent on the server. lab isn't a server Caravana manages.")
	mustNotContain(t, "an unmanaged server", words, "Last read", `id="ssh"`, `id="fail2ban"`, `id="logins"`, "Fail2ban")

	// A managed server that hasn't sent a reading yet, and one whose agent is older.
	e = serversEnv(t)
	_, body = e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	mustContain(t, "a server waiting", text(body), "The agent on hel-1 hasn't sent its first reading yet. It comes with the agent's next report.")
	if _, err := e.Svc.NodeSync(t.Context(), e.firstToken(t), healthy(2)); err != nil {
		t.Fatal(err)
	}
	_, body = e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	mustContain(t, "an old agent", text(body), "The agent on hel-1 is older and doesn't read SSH and open ports. Run the installer on it again to update it.")
	mustNotContain(t, "an old agent", text(body), "Last read", `id="ssh"`)
}

// With no reading, the ports apps publish on the server are still listed: the console knows them from Nomad.
func TestSSHPageListsPublishedPortsWithoutAReading(t *testing.T) {
	e := serversEnv(t)
	a := whoamiApp()
	a.Services[0].Ports = []app.Port{{Name: "http", ContainerPort: 80}, {Name: "db", ContainerPort: 5432, Published: 15432}}
	e.seed(t, a)
	e.Nomad.SetCopies(a.ID, api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", NodeName: "hel-1"})
	_, body := e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	mustContain(t, "the page", text(body), "hasn't sent its first reading yet", `Open ports`,
		"15432/tcp — — Published by whoami/web Anyone can reach this database and try its password. goes around it")
}

// ---- the view, built from what the service says -------------------------------------------------

var sshNow = time.Date(2026, 12, 12, 14, 0, 0, 0, time.UTC)

// knownView is a view with facts: nothing open, Fail2ban not installed, no logins.
func knownView() service.ServerSecurityView {
	return service.ServerSecurityView{
		Server: "hel-1", Managed: true, LastReport: sshNow.Add(-time.Minute), ReadAt: sshNow.Add(-3 * time.Minute),
		SSH:      &service.SecuritySSH{Known: true, KeyLogin: true, RootLogin: "keys_only", MaxAuthTries: 6, Ports: []int{22}},
		Fail2ban: &service.SecurityFail2ban{State: service.Fail2banNotInstalled},
		Firewall: &service.SecurityFirewall{State: service.FirewallActive, DefaultIncoming: "deny"},
		Logins:   &service.SecurityLogins{},
	}
}

func TestSSHViewStale(t *testing.T) {
	v := knownView()
	v.Stale, v.LastReport = true, sshNow.Add(-42*time.Minute)
	got := sshViewOf(sshNow, v, places{})
	if got.Stale.String() != "No report from the agent on hel-1 for 42 minutes. What follows is its last reading." {
		t.Errorf("stale = %q", got.Stale)
	}
	// The sections are drawn from the last reading, and its time stays (R9).
	if got.SSH == nil || got.Read.Text != "3 min ago" {
		t.Errorf("sections %v, read %q", got.SSH, got.Read.Text)
	}
	v.LastReport = sshNow.Add(-3 * time.Hour)
	if s := sshViewOf(sshNow, v, places{}).Stale.String(); !strings.Contains(s, "for 3 hours.") {
		t.Errorf("stale = %q", s)
	}
	if sshViewOf(sshNow, knownView(), places{}).Stale != nil {
		t.Error("a fresh reading says it is stale")
	}
}

// A part the agent couldn't read draws only its one line, with the agent's error; the others draw normally (R10,
// wtkz W7, W8). The open ports list what the agent did read under their own line (W1-W5).
func TestSSHViewSaysWhichPartIsUnread(t *testing.T) {
	v := knownView()
	v.PortsError = "can't read /proc/net/udp6"
	v.Ports = []service.SecurityPort{{Protocol: "tcp", Port: 22, Kind: service.SocketSSH, Firewall: service.SecurityFWAllowed, Open: true}}
	v.SSH = &service.SecuritySSH{Error: "sshd -T failed"}
	v.Fail2ban = &service.SecurityFail2ban{State: service.Fail2banUnreadable, Error: "no answer"}
	v.Logins = &service.SecurityLogins{Error: "journalctl failed"}
	got := sshViewOf(sshNow, v, places{})
	for what, tc := range map[string]struct {
		line *sshUnread
		err  string
	}{
		"sshd's settings": {got.SSH.Error, "sshd -T failed"},
		"Fail2ban":        {got.F2B.Error, "no answer"},
		"the SSH logins":  {got.Logins.Error, "journalctl failed"},
	} {
		if want := "The agent couldn't read " + what + " on its last reading."; tc.line == nil || tc.line.Text.String() != want || tc.line.AgentError != tc.err {
			t.Errorf("%s: %+v, want %q with the error %q", what, tc.line, want, tc.err)
		}
	}
	// Only the line: nothing else of an unread section is drawn.
	if len(got.SSH.Rows) != 0 || got.F2B.State != nil || len(got.Logins.Accepted) != 0 || got.Logins.Failed != "" {
		t.Errorf("an unread section draws more than its line: %+v", got)
	}
	// The ports the agent read are listed, under a line that says some may not be.
	if want := "The agent couldn't read every open port on its last reading, so some may not be listed."; got.Ports.Error == nil ||
		got.Ports.Error.Text.String() != want || got.Ports.Error.AgentError != v.PortsError {
		t.Errorf("ports: %+v, want %q with the agent's error", got.Ports.Error, want)
	}
	if len(got.Ports.Rows) != 1 || got.Ports.Rows[0].Port != "22/tcp" || got.Ports.Empty != nil {
		t.Errorf("the ports the agent read aren't listed: %+v", got.Ports)
	}

	v = knownView()
	v.SSH.Known, v.SSH.Error = false, ""
	if s := sshViewOf(sshNow, v, places{}).SSH.Error; s == nil || s.Text.String() != "sshd isn't installed on this server." || s.AgentError != "" {
		t.Errorf("no sshd = %+v", s)
	}
}

func TestSSHViewFail2banStates(t *testing.T) {
	for name, tc := range map[string]struct {
		f    service.SecurityFail2ban
		mark string
		line string
		cmd  string
	}{
		"two jails": {service.SecurityFail2ban{State: service.Fail2banRunning, Jails: []service.SecurityJail{{Name: "sshd"}, {Name: "recidive"}}},
			"healthy", "Fail2ban is running with 2 jails.", ""},
		"one jail": {service.SecurityFail2ban{State: service.Fail2banRunning, Jails: []service.SecurityJail{{Name: "sshd"}}},
			"healthy", "Fail2ban is running with 1 jail.", ""},
		"no jails": {service.SecurityFail2ban{State: service.Fail2banRunning},
			"warning", "Fail2ban is running with no jails, so it bans no one.", ""},
		"not running": {service.SecurityFail2ban{State: service.Fail2banNotRunning},
			"warning", "Fail2ban is installed but isn't running, so it bans no one.", "sudo systemctl enable --now fail2ban"},
		"not installed": {service.SecurityFail2ban{State: service.Fail2banNotInstalled},
			"idle", "Fail2ban isn't installed. It bans addresses that keep failing to log in. To install it:", "sudo apt install fail2ban"},
	} {
		v := knownView()
		v.Fail2ban = &tc.f
		got := sshViewOf(sshNow, v, places{}).F2B
		if got.State == nil || got.State.Mark != tc.mark || got.State.Text.String() != tc.line {
			t.Errorf("%s: state = %+v, want %s %q", name, got.State, tc.mark, tc.line)
		}
		if (tc.cmd == "") != (got.Cmd == nil) || (got.Cmd != nil && got.Cmd.Text != tc.cmd) {
			t.Errorf("%s: command = %+v, want %q", name, got.Cmd, tc.cmd)
		}
	}
}

// The jails: sshd first, a closed disclosure for a jail with bans (at most 50, then "and N more"), a line for
// one with none (R22, R23).
func TestSSHViewJailsAndBans(t *testing.T) {
	v := knownView()
	v.Fail2ban = &service.SecurityFail2ban{State: service.Fail2banRunning, Jails: []service.SecurityJail{
		{Name: "sshd", CurrentlyFailed: 2, TotalFailed: 41, CurrentlyBanned: 62, TotalBanned: 90, Banned: make([]string, 50), BannedMore: 12},
		{Name: "recidive"}}}
	got := sshViewOf(sshNow, v, places{}).F2B.Jails
	if len(got) != 2 || got[0].Name != "sshd" || !got[0].HasBans || got[0].BannedCount != "62" || got[0].More != 12 || len(got[0].Banned) != 50 {
		t.Errorf("sshd = %+v", got[0])
	}
	if got[1].HasBans || got[1].BannedNow != "0" {
		t.Errorf("recidive = %+v", got[1])
	}
	_, body := sshPageOf(t, func(s *service.NodeSecurity) {
		s.Fail2ban.Jails = append(s.Fail2ban.Jails, service.NodeJail{Name: "recidive", TotalFailed: 5})
	})
	mustContain(t, "the jails", text(body), "No address is banned.", "Banned addresses · 1")
	if n := strings.Count(body, `<details class="cv-sshbans">`); n != 1 {
		t.Errorf("%d disclosures (or one open), want one, closed", n)
	}
	mustContain(t, "the page", body, `class="cv-sshbanlist">`+sentinelBan+`</p>`)
}

// The logins: newest first with the clock partial, the empty line, and the failed attempts in their three forms
// (R24, R25).
func TestSSHViewLogins(t *testing.T) {
	v := knownView()
	got := sshViewOf(sshNow, v, places{}).Logins
	if got.Failed != "No failed attempts." || got.FailedLead != "" || len(got.Accepted) != 0 || len(got.Top) != 0 {
		t.Errorf("no logins = %+v", got)
	}
	v.Logins = &service.SecurityLogins{Failed: 1, FailedTop: []service.SecurityFailedFrom{{From: "198.51.100.4", Count: 1}}}
	got = sshViewOf(sshNow, v, places{}).Logins
	if got.Failed != "1 failed attempt." || got.FailedLead != "The address that tried most:" || got.Top[0].Unit != " attempt" {
		t.Errorf("one = %+v", got)
	}
	v.Logins = &service.SecurityLogins{Failed: 143, FailedTop: []service.SecurityFailedFrom{{From: "198.51.100.4", Count: 48}, {From: "198.51.100.5", Count: 30}},
		Accepted: []service.SecurityLogin{{At: sshNow.Add(-27 * time.Hour), User: "deploy", Method: "keyboard-interactive", From: "198.51.100.9"},
			{At: sshNow.Add(-50 * time.Hour), User: "root", Method: "password", From: "198.51.100.9"}}}
	got = sshViewOf(sshNow, v, places{}).Logins
	if got.Failed != "143 failed attempts." || got.FailedLead != "The 2 addresses that tried most:" || got.Top[0].Count != "48" || got.Top[0].Unit != " attempts" {
		t.Errorf("many = %+v", got)
	}
	if got.Accepted[0].When.Text != "Dec 11, 11:00 UTC" || got.Accepted[0].Method != "keyboard-interactive" || !got.Accepted[0].MethodMono ||
		got.Accepted[1].Method != "password" || got.Accepted[1].MethodMono {
		t.Errorf("accepted = %+v", got.Accepted)
	}
}

// The notes under the table, each only when a row of its kind exists (R17), and R18's line.
func TestSSHViewNotes(t *testing.T) {
	v := knownView()
	v.Ports = []service.SecurityPort{{Protocol: "tcp", Port: 22, Kind: service.SocketSSH, Firewall: service.SecurityFWAllowed, Open: true}}
	notes := func(v service.ServerSecurityView) []string {
		var out []string
		for _, n := range sshViewOf(sshNow, v, places{}).Ports.Notes {
			out = append(out, n.String())
		}
		return out
	}
	always := "Open to the internet means listening on a public address of the server with its firewall letting it in. A firewall at your hosting provider isn't seen from here."
	if got := notes(v); len(got) != 1 || got[0] != always {
		t.Errorf("notes = %q", got)
	}
	v.Ports = append(v.Ports, service.SecurityPort{Protocol: "tcp", Port: 9000, Kind: service.SocketDocker, Firewall: service.SecurityFWBypassed, Open: true, NeedsYou: true},
		service.SecurityPort{Protocol: "tcp", Port: 15432, Kind: service.SocketPublished, Firewall: service.SecurityFWBypassed, Open: true, AppID: "db", AppName: "db", Service: "postgres", Database: true})
	got := notes(v)
	if len(got) != 3 || !strings.HasPrefix(got[0], "A published port goes around the firewall: Nomad opens it") ||
		got[1] != "Docker publishes its ports around the firewall too, so ufw doesn't block them." || got[2] != always {
		t.Errorf("notes = %q", got)
	}
	rows := sshViewOf(sshNow, v, places{}).Ports.Rows
	if !rows[1].NeedsYou || rows[2].What.String() != "Published by db/postgres" || !rows[2].Database || rows[0].Database {
		t.Errorf("rows = %+v", rows)
	}
}

// A published port of an app in another place is labeled with the place, muted, never by its raw ID (R13).
func TestSSHViewLabelsAPublishedPortWithItsPlace(t *testing.T) {
	v := knownView()
	v.Ports = []service.SecurityPort{{Protocol: "tcp", Port: 15432, Kind: service.SocketPublished, Firewall: service.SecurityFWBypassed, Open: true,
		AppID: "shop--staging--db", Project: "shop", Environment: "staging", AppName: "db", Service: "postgres"}}
	pl := places{Projects: []service.Project{{ID: "shop", DisplayName: "Shop"}}}
	what := sshViewOf(sshNow, v, pl).Ports.Rows[0].What
	if what.String() != "Published by Shop › staging › db/postgres" {
		t.Errorf("what = %q", what)
	}
	if strings.Contains(what.String(), "--") {
		t.Errorf("the raw ID is in %q", what)
	}
}

// ---- long addresses, and what must not appear ----------------------------------------------------

// A 39-character IPv6 address reaches the page in Listens on, From and the ban list (the layout's overflow is
// checked by render; here the address is whole in the page).
func TestSSHPageHoldsALongIPv6Address(t *testing.T) {
	const long = "2001:0db8:85a3:08d3:1319:8a2e:0370:7344"
	if len(long) != 39 {
		t.Fatalf("the test address is %d characters", len(long))
	}
	_, body := sshPageOf(t, func(s *service.NodeSecurity) {
		s.Sockets.List = append(s.Sockets.List, service.NodeSocket{Protocol: "tcp", Address: long, Port: 8443, Process: "node"})
		s.Fail2ban.Jails[0].Banned = []string{long}
		s.Logins.Accepted[0].From = long
		s.Logins.FailedTop = []service.NodeFailedFrom{{From: long, Count: 3}}
	})
	if n := strings.Count(body, long); n != 4 {
		t.Errorf("the address is on the page %d times, want 4 (Listens on, the ban list, From, the failed list)", n)
	}
}

// No visitor address is in any needs-you sentence (R28, R31), however much the page shows it.
func TestSecurityItemsNeverHoldAVisitorAddress(t *testing.T) {
	e := serversEnv(t)
	sec := sshBlock()
	sec.SSH.PasswordAuthentication = "yes"
	sec.Sockets.List = append(sec.Sockets.List, service.NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 5432, Process: "postgres"})
	sec.Firewall.Allow = append(sec.Firewall.Allow, service.NodeRule{Ports: "5432", Protocol: "tcp", From: "Anywhere"})
	e.syncSecurity(t, e.firstToken(t), sec)
	att, err := e.Svc.Attention(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var seen []string
	for _, it := range att.Items {
		if it.Kind != service.AttentionSSHPasswordLogin && it.Kind != service.AttentionServerPortOpen {
			continue
		}
		seen = append(seen, string(it.Kind))
		row := e.Server.attentionRow(now, it, places{}, nil)
		if all := row.Text.String() + " " + row.Action + " " + row.Href; strings.Contains(all, sentinelBan) {
			t.Errorf("%s names the visitor: %s", it.Kind, all)
		}
	}
	if len(seen) != 2 {
		t.Errorf("items = %v, want the two security kinds", seen)
	}
	_, page := e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	mustContain(t, "the page", page, sentinelBan)
	// The server page's banners carry the items: their words, with the action that opens the page (R29).
	_, body := e.get(t, "/")
	mustNotContain(t, "the home page", body, sentinelBan)
}

// The server page's line under its facts (R4): a link on a managed server, a sentence on one Caravana doesn't
// manage; its banners (R29) carry the two items with the action that opens the page, and the page itself draws none.
func TestServerPageLinksToSSHAndPorts(t *testing.T) {
	e := srvEnv(t)
	_, body := e.get(t, "/ops/servers/lab")
	words := text(body)
	mustContain(t, "an unmanaged server's page", words, "SSH and open ports aren't read on this server: Caravana doesn't manage it.")
	mustNotContain(t, "an unmanaged server's page", body, "/ssh-and-ports")

	e = sampledServersEnv(t)
	sec := sshBlock()
	sec.SSH.PasswordAuthentication = "yes"
	sec.Sockets.List = append(sec.Sockets.List, service.NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 5432, Process: "postgres"})
	sec.Firewall.Allow = append(sec.Firewall.Allow, service.NodeRule{Ports: "5432", Protocol: "tcp", From: "Anywhere"})
	e.syncSecurity(t, e.firstToken(t), sec)
	_, body = e.get(t, "/ops/servers/hel-1")
	words = text(body)
	mustContain(t, "a managed server's page", words, "SSH and open ports are read by this server's agent every 5 minutes.",
		"SSH on hel-1 accepts password logins. Open SSH and ports",
		"Port 5432/tcp (postgres) on hel-1 is open to the internet, and it isn't Caravana's or an app's. Open SSH and ports")
	mustContain(t, "a managed server's page", body, `<a href="/ops/servers/hel-1/ssh-and-ports">SSH and open ports</a>`,
		`href="/ops/servers/hel-1/ssh-and-ports#ssh"`, `href="/ops/servers/hel-1/ssh-and-ports#ports"`)
	_, page := e.get(t, "/ops/servers/hel-1/ssh-and-ports")
	mustNotContain(t, "the SSH page", text(page), "accepts password logins", "is open to the internet, and it isn't Caravana's or an app's")
	mustNotContain(t, "the SSH page", page, "cv-dmbanner")
}

// The lede says the agent reads every 5 minutes only where an agent does: a server Caravana doesn't manage, and
// one whose agent is too old to read SSH and open ports, get its first sentence alone (review, designer must).
func TestSSHViewLedeOnlyClaimsAReadingWhereOneIsMade(t *testing.T) {
	const full = "What on hel-1 is open to the internet, and who logs in over SSH. Caravana's agent reads it every 5 minutes; nothing here changes the server."
	const short = "What on hel-1 is open to the internet, and who logs in over SSH."
	cases := []struct {
		reason string
		want   string
	}{
		{"", full},
		{service.SecurityWaiting, full},
		{service.SecurityNoAgent, short},
		{service.SecurityAgentTooOld, short},
	}
	for _, c := range cases {
		v := service.ServerSecurityView{Server: "hel-1", Managed: c.reason != service.SecurityNoAgent, Reason: c.reason}
		if c.reason == "" {
			v = knownView()
		}
		if got := sshViewOf(sshNow, v, places{}).Lede.String(); got != c.want {
			t.Errorf("reason %q: lede = %q, want %q", c.reason, got, c.want)
		}
	}
}
