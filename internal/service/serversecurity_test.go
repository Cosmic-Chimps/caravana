package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/app/apptest"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Server security (feature 069): the console's side of what the node agent reads.

var secNow = time.Date(2026, 12, 12, 16, 45, 0, 0, time.UTC)

// sentinelAddr is an address seeded as a ban, a login and a failed source: it may be on the page and in the
// API answer, and nowhere else (no item, event, feed entry, stored report or log line).
const sentinelAddr = "203.0.113.77"

// goodSecurity is the block of an installed server with SSH, Traefik and WireGuard open and nothing else.
func goodSecurity(at time.Time) *NodeSecurity {
	return &NodeSecurity{
		ReadAt: at.UTC().Format(time.RFC3339),
		SSH: NodeSSH{Installed: true, Ports: []int{22}, PasswordAuthentication: "no", KbdInteractiveAuthentication: "no",
			UsePam: "yes", PubkeyAuthentication: "yes", PermitRootLogin: "prohibit-password", MaxAuthTries: 6},
		Fail2ban: NodeFail2ban{Installed: true, Running: true, Jails: []NodeJail{
			{Name: "sshd", CurrentlyFailed: 2, TotalFailed: 41, CurrentlyBanned: 1, TotalBanned: 3, Banned: []string{sentinelAddr}}}},
		Sockets: NodeSockets{Interface: "eth0", Addresses: []string{"192.168.5.15"}, List: []NodeSocket{
			{Protocol: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd"},
			{Protocol: "tcp", Address: "::", Port: 22, Process: "sshd"},
			{Protocol: "tcp", Address: "0.0.0.0", Port: 80, Process: "traefik"},
			{Protocol: "tcp", Address: "0.0.0.0", Port: 443, Process: "traefik"},
			{Protocol: "udp", Address: "0.0.0.0", Port: 51820},
		}},
		Firewall: NodeFirewall{Installed: true, Active: true, DefaultIncoming: "deny", Allow: []NodeRule{
			{Ports: "22", Protocol: "tcp", From: "Anywhere"},
			{Ports: "80,443", Protocol: "tcp", From: "Anywhere"},
			{Ports: "51820", Protocol: "udp", From: "Anywhere"},
			{Interface: "caravana-mesh", From: "Anywhere"},
		}},
		Logins: NodeLogins{
			Accepted:  []NodeLogin{{At: at.Add(-2 * time.Hour).UTC().Format(time.RFC3339), User: "root", Method: "publickey", From: sentinelAddr}},
			Failed:    318,
			FailedTop: []NodeFailedFrom{{From: sentinelAddr, Count: 120}},
			LinesRead: 2210,
		},
	}
}

func TestCheckSecurity(t *testing.T) {
	if why := checkSecurity(goodSecurity(secNow), secNow); why != "" {
		t.Fatalf("a good block: %s", why)
	}
	for name, mutate := range map[string]func(*NodeSecurity){
		"invalid":              func(s *NodeSecurity) { s.Invalid = true },
		"a time that isn't":    func(s *NodeSecurity) { s.ReadAt = "yesterday" },
		"a clock far ahead":    func(s *NodeSecurity) { s.ReadAt = secNow.Add(11 * time.Minute).Format(time.RFC3339) },
		"a clock far behind":   func(s *NodeSecurity) { s.ReadAt = secNow.Add(-61 * time.Minute).Format(time.RFC3339) },
		"ssh error long":       func(s *NodeSecurity) { s.SSH.Error = strings.Repeat("x", 201) },
		"ssh port 0":           func(s *NodeSecurity) { s.SSH.Ports = []int{0} },
		"too many ssh ports":   func(s *NodeSecurity) { s.SSH.Ports = make([]int, 17) },
		"a setting that isn't": func(s *NodeSecurity) { s.SSH.PasswordAuthentication = "maybe" },
		"a root word unknown":  func(s *NodeSecurity) { s.SSH.PermitRootLogin = "sometimes" },
		"tries out of range":   func(s *NodeSecurity) { s.SSH.MaxAuthTries = -1 },
		"too many jails":       func(s *NodeSecurity) { s.Fail2ban.Jails = make([]NodeJail, 17) },
		"a jail with no name":  func(s *NodeSecurity) { s.Fail2ban.Jails[0].Name = "" },
		"a jail counter":       func(s *NodeSecurity) { s.Fail2ban.Jails[0].TotalBanned = -1 },
		"a counter over 2^40":  func(s *NodeSecurity) { s.Fail2ban.Jails[0].TotalFailed = 1<<40 + 1 },
		"51 banned":            func(s *NodeSecurity) { s.Fail2ban.Jails[0].Banned = make([]string, 51) },
		"a ban that isn't":     func(s *NodeSecurity) { s.Fail2ban.Jails[0].Banned = []string{"not-an-address"} },
		"65 sockets": func(s *NodeSecurity) {
			s.Sockets.List = slices.Repeat([]NodeSocket{{Protocol: "tcp", Address: "0.0.0.0", Port: 1}}, 65)
		},
		"a socket protocol":     func(s *NodeSecurity) { s.Sockets.List[0].Protocol = "sctp" },
		"a socket address":      func(s *NodeSecurity) { s.Sockets.List[0].Address = "everywhere" },
		"a socket port":         func(s *NodeSecurity) { s.Sockets.List[0].Port = 70000 },
		"a process too long":    func(s *NodeSecurity) { s.Sockets.List[0].Process = strings.Repeat("p", 16) },
		"an interface too long": func(s *NodeSecurity) { s.Sockets.Interface = strings.Repeat("i", 16) },
		"17 addresses":          func(s *NodeSecurity) { s.Sockets.Addresses = slices.Repeat([]string{"10.0.0.1"}, 17) },
		"a default unknown":     func(s *NodeSecurity) { s.Firewall.DefaultIncoming = "maybe" },
		"65 rules":              func(s *NodeSecurity) { s.Firewall.Allow = make([]NodeRule, 65) },
		"rule ports with text":  func(s *NodeSecurity) { s.Firewall.Allow[0].Ports = "22/tcp" },
		"a rule protocol":       func(s *NodeSecurity) { s.Firewall.Allow[0].Protocol = "icmp" },
		"a rule source":         func(s *NodeSecurity) { s.Firewall.Allow[0].From = "somewhere" },
		"11 accepted":           func(s *NodeSecurity) { s.Logins.Accepted = make([]NodeLogin, 11) },
		"an accepted time":      func(s *NodeSecurity) { s.Logins.Accepted[0].At = "noon" },
		"a user with a newline": func(s *NodeSecurity) { s.Logins.Accepted[0].User = "ro\not" },
		"an accepted source":    func(s *NodeSecurity) { s.Logins.Accepted[0].From = "home" },
		"6 failed sources":      func(s *NodeSecurity) { s.Logins.FailedTop = slices.Repeat(s.Logins.FailedTop, 6) },
		"a failed count of 0":   func(s *NodeSecurity) { s.Logins.FailedTop[0].Count = 0 },
		"lines read negative":   func(s *NodeSecurity) { s.Logins.LinesRead = -1 },
	} {
		t.Run(name, func(t *testing.T) {
			s := goodSecurity(secNow)
			mutate(s)
			why := checkSecurity(s, secNow)
			if why == "" {
				t.Fatal("the block was accepted")
			}
			if strings.Contains(why, sentinelAddr) || strings.Contains(why, "not-an-address") || strings.Contains(why, "ro\not") {
				t.Errorf("the reason holds a value: %q", why)
			}
		})
	}
	// The words the console doesn't judge may be anything printable, and "unknown" is a login's source.
	s := goodSecurity(secNow)
	s.Logins.Accepted[0].From = "unknown"
	s.Logins.FailedTop[0].From = "unknown"
	s.Firewall.Allow = append(s.Firewall.Allow, NodeRule{From: "10.0.0.0/8"}, NodeRule{Ports: "60000:61000", Protocol: "udp", From: "2001:db8::/32", V6: true})
	if why := checkSecurity(s, secNow); why != "" {
		t.Errorf("unknown and prefixes: %s", why)
	}
}

func TestNodeSecurityDecodesLeniently(t *testing.T) {
	for name, body := range map[string]string{
		"a counter that isn't a number": `{"agent":"1","security":{"readAt":"x","ssh":{"maxAuthTries":"six"}}}`,
		"the wrong shape":               `{"agent":"1","security":[1,2]}`,
	} {
		var r NodeReport
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Errorf("%s: the report didn't decode: %v", name, err)
			continue
		}
		if r.Security == nil || !r.Security.Invalid || r.Agent != "1" {
			t.Errorf("%s: security = %+v", name, r.Security)
		}
	}
	var r NodeReport
	if err := json.Unmarshal([]byte(`{"agent":"1"}`), &r); err != nil || r.Security != nil {
		t.Errorf("no block: %+v, %v", r.Security, err)
	}
	// What the agent's contract example holds decodes to the block it says.
	body := `{"agent":"1","security":{"readAt":"2026-12-12T16:40:00Z","ssh":{"installed":true,"ports":[22],"permitRootLogin":"prohibit-password","maxAuthTries":6},
	"sockets":{"interface":"eth0","addresses":["192.168.5.15"],"list":[{"protocol":"tcp","address":"0.0.0.0","port":22,"process":"sshd"}]}}}`
	if err := json.Unmarshal([]byte(body), &r); err != nil || r.Security == nil || r.Security.Invalid ||
		r.Security.SSH.Ports[0] != 22 || r.Security.Sockets.List[0].Process != "sshd" {
		t.Errorf("the contract's example: %+v, %v", r.Security, err)
	}
}

func TestServerSecurityState(t *testing.T) {
	var st serverSecurityState
	reason := func(index int) string { _, r := st.get(index); return r }

	if reason(0) != SecurityNoAgent {
		t.Errorf("a node with no row: %q", reason(0))
	}
	if reason(2) != SecurityWaiting {
		t.Errorf("no sync yet: %q", reason(2))
	}
	// A sync with no block: an older agent.
	if why := st.note(2, nil, secNow); why != "" || reason(2) != SecurityAgentTooOld {
		t.Errorf("a sync without a block: %q, %q", why, reason(2))
	}
	// A usable block.
	if why := st.note(2, goodSecurity(secNow), secNow); why != "" {
		t.Fatalf("a good block dropped: %s", why)
	}
	block, r := st.get(2)
	if block == nil || r != "" {
		t.Fatalf("held: %v, %q", block, r)
	}
	// A block that can't be used is dropped and the one held stays.
	bad := goodSecurity(secNow)
	bad.Sockets.List[0].Port = 0
	if why := st.note(2, bad, secNow); why == "" {
		t.Error("a bad block was kept")
	}
	if b, _ := st.get(2); b != block {
		t.Error("a dropped block replaced the held one")
	}
	// With none held, a block that can't be used is waiting, not "too old": the agent does send it.
	if why := st.note(3, bad, secNow); why == "" || reason(3) != SecurityWaiting {
		t.Errorf("a first block that can't be used: %q, %q", why, reason(3))
	}
	// A sync with no block takes the block away.
	st.note(2, nil, secNow)
	if b, r := st.get(2); b != nil || r != SecurityAgentTooOld {
		t.Errorf("after a sync without a block: %v, %q", b, r)
	}
	st.note(2, goodSecurity(secNow), secNow)
	st.forget(2)
	if reason(2) != SecurityWaiting {
		t.Errorf("after forget: %q", reason(2))
	}
}

func TestClassifySocket(t *testing.T) {
	cases := []struct {
		protocol string
		port     int
		process  string
		ssh      []int
		want     string
	}{
		{"tcp", 22, "sshd", []int{22}, SocketSSH},
		{"tcp", 2222, "sshd-session", []int{2222}, SocketSSH},
		{"tcp", 22, "systemd", []int{22}, SocketSSH}, // ssh.socket
		{"tcp", 9090, "systemd", []int{22}, SocketOther},
		{"tcp", 9090, "systemd", nil, SocketOther}, // sshd's ports unknown: a socket systemd holds isn't called sshd's
		{"tcp", 22, "sshd", nil, SocketSSH},        // sshd's ports unknown: the process says it
		{"tcp", 2200, "sshd", []int{22}, SocketOther},
		{"udp", 22, "sshd", []int{22}, SocketOther},
		{"tcp", 80, "traefik", []int{22}, SocketTraefik},
		{"tcp", 443, "traefik", nil, SocketTraefik},
		{"udp", 443, "traefik", nil, SocketTraefik},
		{"tcp", 8080, "traefik", nil, SocketOther},
		{"tcp", 80, "nginx", nil, SocketOther},
		{"udp", 51820, "", []int{22}, SocketWireGuard},
		{"udp", 51820, "nc", []int{22}, SocketOther}, // a program on the mesh port is not WireGuard's kernel socket
		{"tcp", 51820, "", nil, SocketOther},
		{"tcp", 4646, "nomad", nil, SocketNomad},
		{"udp", 4648, "nomad", nil, SocketNomad},
		{"tcp", 7070, "caravana", nil, SocketCaravana},
		{"tcp", 7071, "caravana-node", nil, SocketCaravana},
		{"tcp", 5432, "docker-proxy", nil, SocketDocker},
		{"udp", 3478, "docker-proxy", nil, SocketDocker},
		{"tcp", 5432, "postgres", nil, SocketOther},
		{"tcp", 5432, "", nil, SocketOther},
	}
	for _, c := range cases {
		if got := classifySocket(c.protocol, c.port, c.process, c.ssh); got != c.want {
			t.Errorf("%s/%d %q (ssh %v) = %q, want %q", c.protocol, c.port, c.process, c.ssh, got, c.want)
		}
	}
}

func TestFirewallVerdict(t *testing.T) {
	active := func(def string, rules ...NodeRule) NodeFirewall {
		return NodeFirewall{Installed: true, Active: true, DefaultIncoming: def, Allow: rules}
	}
	anywhere := func(ports, protocol string) NodeRule {
		return NodeRule{Ports: ports, Protocol: protocol, From: "Anywhere"}
	}
	cases := []struct {
		name     string
		kind     string
		protocol string
		port     int
		fw       NodeFirewall
		want     string
	}{
		{"a rule for the port", SocketOther, "tcp", 22, active("deny", anywhere("22", "tcp")), SecurityFWAllowed},
		{"no rule", SocketOther, "tcp", 5432, active("deny", anywhere("22", "tcp")), SecurityFWBlocked},
		{"the wrong protocol", SocketOther, "udp", 22, active("deny", anywhere("22", "tcp")), SecurityFWBlocked},
		{"a rule for both protocols", SocketOther, "udp", 53, active("deny", anywhere("53", "")), SecurityFWAllowed},
		{"a list: first", SocketOther, "tcp", 80, active("deny", anywhere("80,443", "tcp")), SecurityFWAllowed},
		{"a list: last", SocketOther, "tcp", 443, active("deny", anywhere("80,443", "tcp")), SecurityFWAllowed},
		{"a list: neither", SocketOther, "tcp", 8080, active("deny", anywhere("80,443", "tcp")), SecurityFWBlocked},
		{"a range: inside", SocketOther, "udp", 60500, active("deny", anywhere("60000:61000", "udp")), SecurityFWAllowed},
		{"a range: its ends", SocketOther, "udp", 61000, active("deny", anywhere("60000:61000", "udp")), SecurityFWAllowed},
		{"a range: outside", SocketOther, "udp", 61001, active("deny", anywhere("60000:61000", "udp")), SecurityFWBlocked},
		{"a list with a range", SocketOther, "tcp", 6000, active("deny", anywhere("22,5000:7000", "tcp")), SecurityFWAllowed},
		{"any port, one protocol", SocketOther, "tcp", 9999, active("deny", anywhere("", "tcp")), SecurityFWAllowed},
		{"a rule on an interface only", SocketOther, "tcp", 22, active("deny", NodeRule{Ports: "22", Protocol: "tcp", Interface: "caravana-mesh", From: "Anywhere"}), SecurityFWBlocked},
		{"a rule on the public interface", SocketOther, "tcp", 5432, active("deny", NodeRule{Ports: "5432", Protocol: "tcp", Interface: "eth0", From: "Anywhere"}), SecurityFWAllowed},
		{"a rule list the agent cut", SocketOther, "tcp", 5432, NodeFirewall{Installed: true, Active: true, DefaultIncoming: "deny", Allow: []NodeRule{anywhere("22", "tcp")}, Truncated: true}, SecurityFWUnknown},
		{"a cut list that still covers it", SocketOther, "tcp", 22, NodeFirewall{Installed: true, Active: true, DefaultIncoming: "deny", Allow: []NodeRule{anywhere("22", "tcp")}, Truncated: true}, SecurityFWAllowed},
		{"a rule from one address only", SocketOther, "tcp", 22, active("deny", NodeRule{Ports: "22", Protocol: "tcp", From: "198.51.100.4"}), SecurityFWBlocked},
		{"the default allows", SocketOther, "tcp", 5432, active("allow"), SecurityFWAllowed},
		{"reject is not allow", SocketOther, "tcp", 5432, active("reject"), SecurityFWBlocked},
		{"docker goes around", SocketDocker, "tcp", 5432, active("deny"), SecurityFWBypassed},
		{"published goes around", SocketPublished, "udp", 3478, active("deny"), SecurityFWBypassed},
		{"published with no firewall", SocketPublished, "udp", 3478, NodeFirewall{}, SecurityFWBypassed},
		{"ufw not installed", SocketOther, "tcp", 5432, NodeFirewall{}, SecurityFWNoFirewall},
		{"ufw inactive", SocketOther, "tcp", 5432, NodeFirewall{Installed: true}, SecurityFWNoFirewall},
		{"ufw couldn't be read", SocketOther, "tcp", 5432, NodeFirewall{Installed: true, Error: "boom"}, SecurityFWUnknown},
	}
	for _, c := range cases {
		if got := firewallVerdict(c.kind, c.protocol, c.port, c.fw, "eth0"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestPasswordLoginAndRootLogin(t *testing.T) {
	cases := []struct {
		pw, kbd, pam string
		want         bool
	}{
		{"no", "no", "yes", false},
		{"yes", "no", "yes", true},
		{"yes", "no", "no", true},
		{"no", "yes", "yes", true}, // PAM asks for the account's password
		{"no", "yes", "no", false}, // nothing answers keyboard-interactive
		{"", "", "", false},        // sshd couldn't be read
	}
	for _, c := range cases {
		if got := passwordLogin(NodeSSH{PasswordAuthentication: c.pw, KbdInteractiveAuthentication: c.kbd, UsePam: c.pam}); got != c.want {
			t.Errorf("password %q, kbd %q, pam %q = %v, want %v", c.pw, c.kbd, c.pam, got, c.want)
		}
	}
	for in, want := range map[string]string{
		"yes": "yes", "no": "no", "prohibit-password": "keys_only", "without-password": "keys_only",
		"forced-commands-only": "forced_commands_only", "": "", "other": "",
	} {
		if got := rootLoginWord(in); got != want {
			t.Errorf("rootLoginWord(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSecuritySocketsMergeAndSort(t *testing.T) {
	sec := goodSecurity(secNow)
	sec.Sockets.List = append(sec.Sockets.List,
		NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 5432, Process: "postgres"},
		NodeSocket{Protocol: "tcp", Address: "::", Port: 5432, Process: "postgres"},
		NodeSocket{Protocol: "tcp", Address: "192.168.5.15", Port: 8080, Process: "node"},
		NodeSocket{Protocol: "udp", Address: "0.0.0.0", Port: 68, Process: "systemd-network"},
		NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 6379, Process: "docker-proxy"})
	rows := securitySockets(sec)
	byName := map[string]SecurityPort{}
	for _, r := range rows {
		byName[r.Name()] = r
	}
	if len(rows) != len(byName) {
		t.Errorf("a port and protocol has more than one row: %d rows, %d names", len(rows), len(byName))
	}
	if ssh := byName["22/tcp"]; ssh.Kind != SocketSSH || !slices.Equal(ssh.Addresses, []string{"0.0.0.0", "::"}) || ssh.NeedsYou {
		t.Errorf("ssh = %+v", ssh)
	}
	if pg := byName["5432/tcp"]; pg.Kind != SocketOther || pg.Firewall != SecurityFWBlocked || pg.Open || pg.NeedsYou {
		t.Errorf("postgres behind the firewall = %+v", pg)
	}
	if web := byName["8080/tcp"]; web.NeedsYou || web.Open || web.Firewall != SecurityFWBlocked {
		t.Errorf("node on 8080 = %+v, want blocked by the firewall", web)
	}
	if dhcp := byName["68/udp"]; dhcp.NeedsYou {
		t.Errorf("the DHCP client = %+v", dhcp)
	}
	if redis := byName["6379/tcp"]; !redis.NeedsYou || !redis.Open || redis.Firewall != SecurityFWBypassed {
		t.Errorf("a Docker port = %+v", redis)
	}
	for _, name := range []string{"22/tcp", "80/tcp", "443/tcp", "51820/udp"} {
		if r := byName[name]; !r.Open || r.NeedsYou || r.Firewall != SecurityFWAllowed {
			t.Errorf("%s = %+v, want Caravana's own and let in", name, r)
		}
	}
	if byName["51820/udp"].Kind != SocketWireGuard {
		t.Errorf("the mesh port = %+v", byName["51820/udp"])
	}

	// With ufw off, the same sockets are all open, and the ones that aren't Caravana's need the owner.
	sec.Firewall = NodeFirewall{Installed: true}
	var need []string
	for _, r := range securitySockets(sec) {
		if r.NeedsYou {
			need = append(need, r.Name())
		}
	}
	slices.Sort(need)
	if want := []string{"5432/tcp", "6379/tcp", "8080/tcp"}; !slices.Equal(need, want) {
		t.Errorf("needs you with ufw off = %v, want %v", need, want)
	}

	// The page's order: needs you, published, SSH and Caravana's own when open, the rest; each by port.
	rows = append(securitySockets(sec), SecurityPort{Protocol: "udp", Port: 3478, Kind: SocketPublished, Open: true},
		SecurityPort{Protocol: "tcp", Port: 1000, Kind: SocketOther, Firewall: SecurityFWBlocked},
		// Caravana's own, blocked (Traefik on a server that doesn't take the internet's traffic): with the
		// blocked ports, last (designer R16).
		SecurityPort{Protocol: "tcp", Port: 4646, Kind: SocketNomad, Firewall: SecurityFWBlocked})
	sortSecurityPorts(rows)
	var order []string
	for _, r := range rows {
		order = append(order, r.Name())
	}
	want := []string{"5432/tcp", "6379/tcp", "8080/tcp", "3478/udp", "22/tcp", "80/tcp", "443/tcp", "51820/udp", "68/udp", "1000/tcp", "4646/tcp"}
	if !slices.Equal(order, want) {
		t.Errorf("order = %v\nwant    %v", order, want)
	}
}

func TestSecurityItemsOf(t *testing.T) {
	// A server that is as it should be raises nothing.
	if items := securityItemsOf("hel-1", goodSecurity(secNow), secNow); len(items) != 0 {
		t.Errorf("a good block raised %+v", items)
	}
	// The reading is three minutes older than the list: the items carry the reading's time.
	readAt := secNow.Add(-3 * time.Minute)
	sec := goodSecurity(readAt)
	sec.SSH.PasswordAuthentication = "yes"
	sec.Firewall = NodeFirewall{Installed: true}
	for _, port := range []int{5432, 6379, 8080, 9000, 9001} {
		sec.Sockets.List = append(sec.Sockets.List, NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: port, Process: "p" + string(rune('a'+port%7))})
	}
	items := securityItemsOf("hel-1", sec, secNow)
	if len(items) != 2 || items[0].Kind != AttentionSSHPasswordLogin || items[1].Kind != AttentionServerPortOpen {
		t.Fatalf("items = %+v", items)
	}
	pw, ports := items[0], items[1]
	if pw.Detail != "SSH on hel-1 accepts password logins." {
		t.Errorf("password item = %q", pw.Detail)
	}
	if len(ports.Ports) != 3 || ports.PortsMore != 2 || ports.Ports[0].Port != 5432 || ports.Ports[2].Port != 8080 {
		t.Errorf("ports = %+v more %d", ports.Ports, ports.PortsMore)
	}
	if want := "5 ports on hel-1 are open to the internet, and none of them is Caravana's or an app's: 5432/tcp, 6379/tcp, 8080/tcp and 2 more."; ports.Detail != want {
		t.Errorf("port item = %q\nwant        %q", ports.Detail, want)
	}
	for _, it := range items {
		if !it.When.Equal(readAt) {
			t.Errorf("%s: when %v, want the reading's %v", it.Kind, it.When, readAt)
		}
		if it.Level != "warning" || problemKey(it) != string(it.Kind)+"|||hel-1" {
			t.Errorf("%s: level %q key %q", it.Kind, it.Level, problemKey(it))
		}
		if strings.Contains(it.Detail, sentinelAddr) {
			t.Errorf("an address in the item: %q", it.Detail)
		}
	}
	// A reading from a server whose clock runs fast is never in the future: its items take now.
	ahead := goodSecurity(secNow.Add(5 * time.Minute))
	ahead.SSH.PasswordAuthentication = "yes"
	if got := securityItemsOf("hel-1", ahead, secNow); len(got) != 1 || !got[0].When.Equal(secNow) {
		t.Errorf("a reading 5 minutes ahead: %+v, want one item at now", got)
	}
	if got := problemPath(AttentionSSHPasswordLogin, "", "hel-1"); got != "/ops/servers/hel-1/ssh-and-ports#ssh" {
		t.Errorf("path = %q", got)
	}
	if got := problemPath(AttentionServerPortOpen, "", "hel-1"); got != "/ops/servers/hel-1/ssh-and-ports#ports" {
		t.Errorf("path = %q", got)
	}
}

// The three forms of the port item's words (designer R27), with and without a program.
func TestPortOpenWords(t *testing.T) {
	p := func(port int, proto, process string) AttentionPort {
		return AttentionPort{Port: port, Protocol: proto, Process: process}
	}
	cases := []struct {
		name  string
		ports []AttentionPort
		more  int
		want  string
	}{
		{"one with a program", []AttentionPort{p(5432, "tcp", "postgres")}, 0,
			"Port 5432/tcp (postgres) on hel-1 is open to the internet, and it isn't Caravana's or an app's."},
		{"one without", []AttentionPort{p(5432, "tcp", "")}, 0,
			"Port 5432/tcp on hel-1 is open to the internet, and it isn't Caravana's or an app's."},
		{"two", []AttentionPort{p(5432, "tcp", "postgres"), p(53, "udp", "")}, 0,
			"2 ports on hel-1 are open to the internet, and none of them is Caravana's or an app's: 5432/tcp and 53/udp."},
		{"three", []AttentionPort{p(5432, "tcp", "a"), p(6379, "tcp", "b"), p(8080, "tcp", "")}, 0,
			"3 ports on hel-1 are open to the internet, and none of them is Caravana's or an app's: 5432/tcp, 6379/tcp and 8080/tcp."},
		{"four", []AttentionPort{p(1, "tcp", ""), p(2, "tcp", ""), p(3, "tcp", "")}, 1,
			"4 ports on hel-1 are open to the internet, and none of them is Caravana's or an app's: 1/tcp, 2/tcp, 3/tcp and 1 more."},
	}
	for _, c := range cases {
		it := AttentionItem{Kind: AttentionServerPortOpen, Server: "hel-1", Ports: c.ports, PortsMore: c.more}
		parts := ProblemParts(it, nil)
		if got := plainText(parts); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
		for _, part := range parts {
			if part.Mono && strings.Contains(part.Text, " ") {
				t.Errorf("%s: a mono part with a space: %q", c.name, part.Text)
			}
		}
	}
}

// The notifier neither opens nor resolves the two kinds of a server it holds no block for.
func TestSecurityKindsAreNotJudgedWithoutABlock(t *testing.T) {
	now := secNow
	pw := AttentionItem{Kind: AttentionSSHPasswordLogin, Server: "hel-1", Level: "warning"}
	prev := []store.SentProblem{{Key: problemKey(pw), Kind: string(pw.Kind), LastSeenAt: now.Add(-time.Hour)}}

	// Judged, and gone from the list: resolved.
	ch := diffProblems(prev, nil, judged{}, nil, now, time.Minute)
	if len(ch.Resolved) != 1 {
		t.Errorf("judged and gone: %+v", ch)
	}
	// Not judged (the server is named): neither opened nor resolved.
	j := judged{SecurityUnjudged: []string{"hel-1"}}
	ch = diffProblems(prev, nil, j, nil, now, time.Minute)
	if len(ch.Resolved) != 0 {
		t.Errorf("an unjudged server's problem resolved: %+v", ch)
	}
	ch = diffProblems(nil, []AttentionItem{pw}, j, nil, now, time.Minute)
	if len(ch.Opened) != 0 {
		t.Errorf("an unjudged server's problem opened: %+v", ch)
	}
	// Another server's is judged.
	other := judged{SecurityUnjudged: []string{"fsn-2"}}
	if ch = diffProblems(prev, nil, other, nil, now, time.Minute); len(ch.Resolved) != 1 {
		t.Errorf("another server's unjudged flag held it: %+v", ch)
	}
}

// syncSecurity is a sync of the server whose token it is at time at, carrying the block (nil for none).
func (l *serversLab) syncSecurity(t *testing.T, token string, at time.Time, sec *NodeSecurity) {
	t.Helper()
	l.svc.clock.(*fakeClock).Set(at)
	r := healthyReport(1, 2)
	r.Security = sec
	if _, err := l.svc.NodeSync(context.Background(), token, r); err != nil {
		t.Fatalf("sync: %v", err)
	}
}

func TestServerSecurityViewAndItems(t *testing.T) {
	ctx := context.Background()
	l := newServersLab(t)

	// Before any sync with a block: the first server's agent hasn't sent one (the lab's sync has none), and a
	// node Caravana has no row for has no agent.
	v, err := l.svc.ServerSecurity(ctx, "two")
	if err != nil || v.Reason != SecurityAgentTooOld || v.SSH != nil || v.Fail2ban != nil || v.Firewall != nil || v.Logins != nil || !v.Managed {
		t.Fatalf("an agent that sends no block: %+v, %v", v, err)
	}
	l.nomad.AddNode("node-9", "nine", "ready", "")
	if v, err = l.svc.ServerSecurity(ctx, "nine"); err != nil || v.Reason != SecurityNoAgent || v.Managed {
		t.Errorf("an unmanaged node: %+v, %v", v, err)
	}
	if _, err = l.svc.ServerSecurity(ctx, "nobody"); !errors.Is(err, ErrServerNotFound) {
		t.Errorf("an unknown server: %v", err)
	}

	// A good block: facts, as the agent read them.
	at := labBase.Add(time.Hour)
	sec := goodSecurity(at)
	l.syncSecurity(t, l.twoToken, at, sec)
	v, err = l.svc.ServerSecurity(ctx, "two")
	if err != nil || v.Reason != "" || v.Stale || !v.ReadAt.Equal(at) || !v.LastReport.Equal(at) {
		t.Fatalf("view = %+v, %v", v, err)
	}
	if v.SSH == nil || !v.SSH.Known || v.SSH.PasswordLogin || v.SSH.RootLogin != "keys_only" || !v.SSH.KeyLogin || v.SSH.MaxAuthTries != 6 || !slices.Equal(v.SSH.Ports, []int{22}) {
		t.Errorf("ssh = %+v", v.SSH)
	}
	if v.Fail2ban == nil || v.Fail2ban.State != Fail2banRunning || len(v.Fail2ban.Jails) != 1 || v.Fail2ban.Jails[0].BannedMore != 0 {
		t.Errorf("fail2ban = %+v", v.Fail2ban)
	}
	if v.Firewall == nil || v.Firewall.State != FirewallActive || v.Firewall.DefaultIncoming != "deny" {
		t.Errorf("firewall = %+v", v.Firewall)
	}
	if v.Logins == nil || len(v.Logins.Accepted) != 1 || v.Logins.Accepted[0].From != sentinelAddr || v.Logins.Failed != 318 {
		t.Errorf("logins = %+v", v.Logins)
	}
	if len(v.Ports) != 4 { // SSH on 0.0.0.0 and :: is one row
		t.Errorf("ports = %+v", v.Ports)
	}

	// Nothing of the block is in the stored report.
	row, _ := l.store.ServerByName(ctx, "two")
	for _, w := range []string{"security", sentinelAddr, "sshd", "readAt"} {
		if strings.Contains(row.Report, w) {
			t.Errorf("the stored report holds %q: %s", w, row.Report)
		}
	}

	// Stale: no sync for 16 minutes (the facts stay).
	l.svc.clock.(*fakeClock).Set(at.Add(16 * time.Minute))
	if v, _ = l.svc.ServerSecurity(ctx, "two"); !v.Stale || v.Reason != "" || v.SSH == nil {
		t.Errorf("after 16 minutes: stale %v, reason %q, ssh %v", v.Stale, v.Reason, v.SSH)
	}
	l.svc.clock.(*fakeClock).Set(at.Add(14 * time.Minute))
	if v, _ = l.svc.ServerSecurity(ctx, "two"); v.Stale {
		t.Error("stale after 14 minutes")
	}

	// A second, bad block (one that can't be used) leaves the first as the server's reading.
	bad := goodSecurity(at)
	bad.SSH.PermitRootLogin = "sometimes"
	l.syncSecurity(t, l.twoToken, at.Add(time.Minute), bad)
	if v, _ = l.svc.ServerSecurity(ctx, "two"); v.Reason != "" || v.SSH == nil {
		t.Errorf("after a bad block: %+v", v)
	}

	// Items: a good block raises none, and the server is judged.
	att, err := l.svc.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := securityKinds(att); len(got) != 0 {
		t.Errorf("a good server raised %v", got)
	}
	if slices.Contains(att.SecurityUnjudged, "two") || !slices.Contains(att.SecurityUnjudged, firstServerName) {
		t.Errorf("unjudged = %v: two holds a block, the first server's agent sent none", att.SecurityUnjudged)
	}

	// Password login on, and a database open to the internet with no firewall: both items, no address.
	bad = goodSecurity(at)
	bad.SSH.PasswordAuthentication = "yes"
	bad.Sockets.List = append(bad.Sockets.List, NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 5432, Process: "postgres"})
	bad.Firewall = NodeFirewall{Installed: true, Active: false}
	l.syncSecurity(t, l.twoToken, at.Add(2*time.Minute), bad)
	att, err = l.svc.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := securityKinds(att)
	if want := []string{"server_port_open|two", "server_ssh_password_login|two"}; !slices.Equal(got, want) {
		t.Fatalf("items = %v, want %v", got, want)
	}
	for _, it := range att.Items {
		if (it.Kind == AttentionServerPortOpen || it.Kind == AttentionSSHPasswordLogin) && strings.Contains(it.Detail, sentinelAddr) {
			t.Errorf("an address in %s: %q", it.Kind, it.Detail)
		}
	}

	// The view of the same block: a database port with no firewall is open and needs the owner.
	v, _ = l.svc.ServerSecurity(ctx, "two")
	if len(v.Ports) == 0 || v.Ports[0].Port != 5432 || !v.Ports[0].NeedsYou || v.Ports[0].Firewall != SecurityFWNoFirewall || !v.SSH.PasswordLogin || v.Firewall.State != FirewallInactive {
		t.Errorf("view = ports %+v ssh %+v firewall %+v", v.Ports, v.SSH, v.Firewall)
	}

	// A stale block is still judged: the items stay until a fresh reading clears them.
	l.svc.clock.(*fakeClock).Set(at.Add(2 * time.Hour))
	if att, _ = l.svc.Attention(ctx); len(securityKinds(att)) != 2 {
		t.Errorf("a stale block's items = %v", securityKinds(att))
	}

	// A fresh good block clears them; an agent that sends none takes the server out of judging.
	l.syncSecurity(t, l.twoToken, at.Add(3*time.Hour), goodSecurity(at.Add(3*time.Hour)))
	if att, _ = l.svc.Attention(ctx); len(securityKinds(att)) != 0 {
		t.Errorf("after a fresh reading: %v", securityKinds(att))
	}
	l.syncSecurity(t, l.twoToken, at.Add(3*time.Hour+time.Minute), nil)
	if att, _ = l.svc.Attention(ctx); !slices.Contains(att.SecurityUnjudged, "two") {
		t.Errorf("unjudged = %v", att.SecurityUnjudged)
	}
}

// securityKinds is the security items of the list as kind|server, in the list's order.
func securityKinds(att Attention) []string {
	var out []string
	for _, it := range att.Items {
		if it.Kind == AttentionServerPortOpen || it.Kind == AttentionSSHPasswordLogin {
			out = append(out, string(it.Kind)+"|"+it.Server)
		}
	}
	slices.Sort(out)
	return out
}

// The ports apps publish on a server (feature 041) are listed from the stored app and the copies running on
// its node, whether or not its agent has sent a block; a copy elsewhere, or one that ended, adds none.
func TestServerSecurityListsPublishedPorts(t *testing.T) {
	ctx := context.Background()
	l := newServersLab(t)
	a := apptest.Whoami().App
	a.Services[0].Ports = []app.Port{{Name: "http", ContainerPort: 80}, {Name: "db", ContainerPort: 5432, Published: 15432}, {Name: "dns", ContainerPort: 53, Protocol: "tcp+udp", Published: 5353}}
	saveApp(t, l.env, a)
	l.nomad.SetCopies(a.ID,
		api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "running", NodeName: "two"},
		api.AllocationListStub{ID: "c2", TaskGroup: "web", ClientStatus: "running", NodeName: firstServerName})

	v, err := l.svc.ServerSecurity(ctx, "two")
	if err != nil || v.PublishedUnavailable || v.Reason != SecurityAgentTooOld {
		t.Fatalf("view = %+v, %v", v, err)
	}
	var got []string
	for _, p := range v.Ports {
		got = append(got, p.Name()+" "+p.Kind+" "+p.Firewall+" "+p.AppID+"/"+p.Service)
		if !p.Open || p.NeedsYou || len(p.Addresses) != 0 {
			t.Errorf("%s: open %v needsYou %v addresses %v", p.Name(), p.Open, p.NeedsYou, p.Addresses)
		}
	}
	want := []string{"5353/tcp published bypassed whoami/web", "5353/udp published bypassed whoami/web", "15432/tcp published bypassed whoami/web"}
	if !slices.Equal(got, want) {
		t.Errorf("ports = %v\nwant    %v", got, want)
	}
	if !v.Ports[2].Database || v.Ports[0].Database {
		t.Errorf("the database flag: %+v", v.Ports)
	}

	// A published port with a socket of its own on the same port keeps the socket's row: it is the exposure.
	sec := goodSecurity(labBase)
	sec.Sockets.List = append(sec.Sockets.List, NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 15432, Process: "postgres"})
	l.syncSecurity(t, l.twoToken, labBase, sec)
	v, _ = l.svc.ServerSecurity(ctx, "two")
	for _, p := range v.Ports {
		if p.Port == 15432 && (p.Kind != SocketOther || p.Process != "postgres") {
			t.Errorf("the socket's row was replaced: %+v", p)
		}
	}

	// The copy ended: no port. Nomad down: the list says it isn't known.
	l.nomad.SetCopies(a.ID, api.AllocationListStub{ID: "c1", TaskGroup: "web", ClientStatus: "complete", NodeName: "two"})
	v, _ = l.svc.ServerSecurity(ctx, "two")
	for _, p := range v.Ports {
		if p.Kind == SocketPublished {
			t.Errorf("a port of a copy that ended: %+v", p)
		}
	}
	l.nomad.Down()
	if v, err = l.svc.ServerSecurity(ctx, "two"); err == nil && !v.PublishedUnavailable {
		t.Errorf("with Nomad down: %+v", v)
	}
}

// No address, user name or ban reaches a log line, the stored report, an item or a feed entry.
func TestSecurityBlockNeverLeaksAnAddress(t *testing.T) {
	ctx := context.Background()
	l := newServersLab(t)
	logs := &bytes.Buffer{}
	l.svc = startServiceLogging(t, l.store, l.svc.deployer, l.secrets, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	now := time.Date(2026, 12, 12, 16, 0, 0, 0, time.UTC)

	good := goodSecurity(now)
	good.SSH.PasswordAuthentication = "yes"
	good.Sockets.List = append(good.Sockets.List, NodeSocket{Protocol: "tcp", Address: "0.0.0.0", Port: 5432, Process: "postgres"})
	good.Firewall.Allow = append(good.Firewall.Allow, NodeRule{Ports: "5432", Protocol: "tcp", From: "Anywhere"})
	l.syncSecurity(t, l.twoToken, now, good)

	// A block that can't be used: the sync still answers, and the log names the reason, not the values.
	bad := goodSecurity(now)
	bad.Fail2ban.Jails[0].Banned = []string{sentinelAddr, "not-an-address"}
	bad.Logins.Accepted[0].User = "root-sentinel-user"
	l.syncSecurity(t, l.twoToken, now.Add(30*time.Second), bad)

	att, err := l.svc.Attention(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, it := range att.Items {
		texts = append(texts, it.Detail, plainText(ProblemParts(it, nil)), problemKey(it))
		ev := problemEvent(it, "https://console.test", now)
		b, _ := json.Marshal(ev)
		texts = append(texts, string(b))
	}
	row, _ := l.store.ServerByName(ctx, "two")
	texts = append(texts, row.Report, logs.String())
	if !strings.Contains(logs.String(), "the security block of a sync was dropped") {
		t.Errorf("the log doesn't say a block was dropped: %s", logs)
	}
	for _, text := range texts {
		for _, secret := range []string{sentinelAddr, "root-sentinel-user", "not-an-address"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q is in %q", secret, text)
			}
		}
	}
}
