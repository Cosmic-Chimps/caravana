package service

import (
	"cmp"
	"context"
	"encoding/json"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/mesh"
)

// Server security (feature 069, read only). Each managed server's node agent reads, every few minutes, how
// sshd is set, what Fail2ban holds, which sockets listen on a public address, what the firewall lets in and who
// logged in over SSH, and sends it in its sync as the security block of the report (agent contract:
// nodeagent.SecurityReport). The console keeps each server's newest block in memory, never in SQLite or the
// stored report: the addresses and user names in it reach the page and the API answer for owners and admins
// and nothing else (no log line, audit entry, notification or self-backup). The console decides what the
// facts mean: which sockets are Caravana's own, whether the firewall lets each in, and whether password login
// is on. A server that has no block says why in one reason, never an empty section.

// The limits of the security block (contracts/agent.md "The console's checks").
const (
	maxSecuritySSHPorts  = 16
	maxSecurityJails     = 16
	maxSecurityBanned    = 50
	maxSecuritySockets   = 64
	maxSecurityAddresses = 16
	maxSecurityRules     = 64
	maxSecurityAccepted  = 10
	maxSecurityTop       = 5
	// maxSecurityCount bounds every counter (2^40).
	maxSecurityCount = 1 << 40
	// The longest texts of the block.
	maxSecurityError   = 200
	maxSecurityJail    = 64
	maxSecurityUser    = 64
	maxSecurityMethod  = 32
	maxSecurityProcess = 15
	maxSecurityIface   = 15
	maxSecurityWord    = 32
	maxSecurityPorts   = 64

	// securityClockAhead is how far in the future a reading's time may be, and securityMaxAge how old: a
	// reading dated outside them comes from a clock that is wrong, and is dropped.
	securityClockAhead = 10 * time.Minute
	securityMaxAge     = time.Hour
	// securityStaleAfter is how long a server may go without a sync before the page says what it shows is the
	// last reading (designer R9).
	securityStaleAfter = 15 * time.Minute
)

// The reasons a server has no security facts to show.
const (
	// SecurityNoAgent: the server isn't managed by Caravana, so nothing reports for it.
	SecurityNoAgent = "no_agent"
	// SecurityAgentTooOld: the agent syncs and its report has no security block (an agent older than 069).
	SecurityAgentTooOld = "agent_too_old"
	// SecurityWaiting: no block has come since the console started (or the last one couldn't be used).
	SecurityWaiting = "waiting"
)

// The kinds of a listening socket, in the view.
const (
	SocketSSH       = "ssh"
	SocketTraefik   = "traefik"
	SocketWireGuard = "wireguard"
	SocketNomad     = "nomad"
	SocketCaravana  = "caravana"
	SocketDocker    = "docker"
	SocketPublished = "published"
	SocketOther     = "other"
)

// What the firewall does about a port. SecurityFWUnknown is for a firewall the agent couldn't read: nothing
// is said either way.
const (
	SecurityFWAllowed    = "allowed"
	SecurityFWBlocked    = "blocked"
	SecurityFWBypassed   = "bypassed"
	SecurityFWNoFirewall = "no_firewall"
	SecurityFWUnknown    = "unknown"
)

// ---- what the agent sends ---------------------------------------------------------------------

// NodeSecurity is the security block of a sync's report (agent contract: nodeagent.SecurityReport). The
// console's copy of the shape: the service doesn't import the agent's types.
type NodeSecurity struct {
	ReadAt   string       `json:"readAt"`
	SSH      NodeSSH      `json:"ssh"`
	Fail2ban NodeFail2ban `json:"fail2ban"`
	Sockets  NodeSockets  `json:"sockets"`
	Firewall NodeFirewall `json:"firewall"`
	Logins   NodeLogins   `json:"logins"`
	// Invalid is set when the block didn't decode (a field of the wrong type): it is dropped, and the sync
	// that carried it goes on.
	Invalid bool `json:"-"`
}

// NodeSSH is sshd's effective settings, in the words `sshd -T` prints.
type NodeSSH struct {
	Installed                    bool   `json:"installed"`
	Error                        string `json:"error"`
	Ports                        []int  `json:"ports"`
	PasswordAuthentication       string `json:"passwordAuthentication"`
	KbdInteractiveAuthentication string `json:"kbdInteractiveAuthentication"`
	UsePam                       string `json:"usePam"`
	PubkeyAuthentication         string `json:"pubkeyAuthentication"`
	PermitRootLogin              string `json:"permitRootLogin"`
	MaxAuthTries                 int    `json:"maxAuthTries"`
}

// NodeFail2ban is what Fail2ban says.
type NodeFail2ban struct {
	Installed bool       `json:"installed"`
	Running   bool       `json:"running"`
	Error     string     `json:"error"`
	Jails     []NodeJail `json:"jails"`
}

// NodeJail is one Fail2ban jail: its counters and the addresses it holds banned now (at most 50).
type NodeJail struct {
	Name            string   `json:"name"`
	CurrentlyFailed int64    `json:"currentlyFailed"`
	TotalFailed     int64    `json:"totalFailed"`
	CurrentlyBanned int64    `json:"currentlyBanned"`
	TotalBanned     int64    `json:"totalBanned"`
	Banned          []string `json:"banned"`
}

// NodeSockets is the sockets on a public address.
type NodeSockets struct {
	Error     string       `json:"error"`
	Interface string       `json:"interface"`
	Addresses []string     `json:"addresses"`
	List      []NodeSocket `json:"list"`
	Truncated bool         `json:"truncated"`
}

// NodeSocket is one listening (TCP) or bound (UDP) socket. Process is "" for a kernel socket or one whose
// owner the agent couldn't find.
type NodeSocket struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Process  string `json:"process"`
}

// NodeFirewall is ufw's state and the rules that let traffic in.
type NodeFirewall struct {
	Installed       bool       `json:"installed"`
	Active          bool       `json:"active"`
	Error           string     `json:"error"`
	DefaultIncoming string     `json:"defaultIncoming"`
	Allow           []NodeRule `json:"allow"`
	Truncated       bool       `json:"truncated"`
}

// NodeRule is one ufw rule that lets traffic in: Ports is "22", "80,443", "60000:61000" or "" for any,
// Protocol "tcp", "udp" or "" for both, Interface "" for any, From "Anywhere" or an address or prefix.
type NodeRule struct {
	Ports     string `json:"ports"`
	Protocol  string `json:"protocol"`
	Interface string `json:"interface"`
	From      string `json:"from"`
	V6        bool   `json:"v6"`
}

// NodeLogins is what sshd's messages in the journal say.
type NodeLogins struct {
	Error     string           `json:"error"`
	Accepted  []NodeLogin      `json:"accepted"`
	Failed    int64            `json:"failed"`
	FailedTop []NodeFailedFrom `json:"failedTop"`
	LinesRead int64            `json:"linesRead"`
	Truncated bool             `json:"truncated"`
}

// NodeLogin is one accepted login.
type NodeLogin struct {
	At     string `json:"at"`
	User   string `json:"user"`
	Method string `json:"method"`
	From   string `json:"from"`
}

// NodeFailedFrom is a source address and how many failed connections it made in 24 hours.
type NodeFailedFrom struct {
	From  string `json:"from"`
	Count int64  `json:"count"`
}

// UnmarshalJSON reads the block and, when it doesn't read, marks it invalid instead of failing the whole
// report: a block the console can't use is dropped, never a reason to refuse a sync.
func (n *NodeSecurity) UnmarshalJSON(b []byte) error {
	type plain NodeSecurity
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		*n = NodeSecurity{Invalid: true}
		return nil
	}
	*n = NodeSecurity(p)
	return nil
}

// ---- the checks -------------------------------------------------------------------------------

// checkSecurity says why a security block can't be used, "" when it can. It names the first thing wrong and
// never a value: the texts are the agent's, and a banned address or a user name is not for a log line.
func checkSecurity(sec *NodeSecurity, now time.Time) string {
	if sec.Invalid {
		return "the block didn't decode"
	}
	at, err := time.Parse(time.RFC3339, sec.ReadAt)
	switch {
	case err != nil:
		return "the time of the reading isn't a time"
	case at.After(now.Add(securityClockAhead)):
		return "the time of the reading is more than 10 minutes ahead of the console's"
	case at.Before(now.Add(-securityMaxAge)):
		return "the time of the reading is more than an hour behind the console's"
	}
	for _, check := range []func() string{
		func() string { return checkSSH(sec.SSH) },
		func() string { return checkFail2ban(sec.Fail2ban) },
		func() string { return checkSockets(sec.Sockets) },
		func() string { return checkFirewall(sec.Firewall) },
		func() string { return checkLogins(sec.Logins) },
	} {
		if why := check(); why != "" {
			return why
		}
	}
	return ""
}

// badText says a text is too long or holds a control character.
func badText(v string, limit int) bool { return checkTextMax("", v, limit) != nil }

// badAddress says a text isn't an IP address or a prefix.
func badAddress(v string) bool {
	if _, err := netip.ParseAddr(v); err == nil {
		return false
	}
	_, err := netip.ParsePrefix(v)
	return err != nil
}

// badCount says a counter is negative or past 2^40.
func badCount(n int64) bool { return n < 0 || n > maxSecurityCount }

// oneOf says v is one of the words.
func oneOf(v string, words ...string) bool { return slices.Contains(words, v) }

func checkSSH(s NodeSSH) string {
	switch {
	case badText(s.Error, maxSecurityError):
		return "the sshd error isn't usable"
	case len(s.Ports) > maxSecuritySSHPorts || slices.ContainsFunc(s.Ports, func(p int) bool { return p < 1 || p > 65535 }):
		return "sshd's ports aren't usable"
	case !oneOf(s.PasswordAuthentication, "", "yes", "no"), !oneOf(s.KbdInteractiveAuthentication, "", "yes", "no"),
		!oneOf(s.UsePam, "", "yes", "no"), !oneOf(s.PubkeyAuthentication, "", "yes", "no"):
		return "an sshd setting isn't yes or no"
	case !oneOf(s.PermitRootLogin, "", "yes", "no", "prohibit-password", "without-password", "forced-commands-only"):
		return "sshd's root login isn't a word the console knows"
	case s.MaxAuthTries < 0 || s.MaxAuthTries > 1<<20:
		return "sshd's tries per connection is out of range"
	}
	return ""
}

func checkFail2ban(f NodeFail2ban) string {
	if badText(f.Error, maxSecurityError) {
		return "the Fail2ban error isn't usable"
	}
	if len(f.Jails) > maxSecurityJails {
		return "too many Fail2ban jails"
	}
	for _, j := range f.Jails {
		switch {
		case j.Name == "" || badText(j.Name, maxSecurityJail):
			return "a jail name isn't usable"
		case badCount(j.CurrentlyFailed), badCount(j.TotalFailed), badCount(j.CurrentlyBanned), badCount(j.TotalBanned):
			return "a jail counter is out of range"
		case len(j.Banned) > maxSecurityBanned:
			return "too many banned addresses in a jail"
		case slices.ContainsFunc(j.Banned, badAddress):
			return "a banned address isn't an address"
		}
	}
	return ""
}

func checkSockets(s NodeSockets) string {
	switch {
	case badText(s.Error, maxSecurityError):
		return "the sockets error isn't usable"
	case badText(s.Interface, maxSecurityIface):
		return "the interface name isn't usable"
	case len(s.Addresses) > maxSecurityAddresses || slices.ContainsFunc(s.Addresses, badAddress):
		return "the interface's addresses aren't usable"
	case len(s.List) > maxSecuritySockets:
		return "too many sockets"
	}
	for _, k := range s.List {
		switch {
		case !oneOf(k.Protocol, "tcp", "udp"):
			return "a socket's protocol isn't tcp or udp"
		case badAddress(k.Address):
			return "a socket's address isn't an address"
		case k.Port < 1 || k.Port > 65535:
			return "a socket's port is out of range"
		case badText(k.Process, maxSecurityProcess):
			return "a socket's process name isn't usable"
		}
	}
	return ""
}

func checkFirewall(f NodeFirewall) string {
	switch {
	case badText(f.Error, maxSecurityError):
		return "the firewall error isn't usable"
	case !oneOf(f.DefaultIncoming, "", "deny", "reject", "allow"):
		return "the firewall's default isn't a word the console knows"
	case len(f.Allow) > maxSecurityRules:
		return "too many firewall rules"
	}
	for _, r := range f.Allow {
		switch {
		case len(r.Ports) > maxSecurityPorts || strings.Trim(r.Ports, "0123456789,:") != "":
			return "a firewall rule's ports aren't usable"
		case !oneOf(r.Protocol, "", "tcp", "udp"):
			return "a firewall rule's protocol isn't tcp or udp"
		case badText(r.Interface, maxSecurityIface):
			return "a firewall rule's interface isn't usable"
		case r.From != "Anywhere" && badAddress(r.From):
			return "a firewall rule's source isn't usable"
		}
	}
	return ""
}

func checkLogins(l NodeLogins) string {
	switch {
	case badText(l.Error, maxSecurityError):
		return "the logins error isn't usable"
	case len(l.Accepted) > maxSecurityAccepted:
		return "too many accepted logins"
	case badCount(l.Failed), badCount(l.LinesRead):
		return "a login counter is out of range"
	case len(l.FailedTop) > maxSecurityTop:
		return "too many failed sources"
	}
	for _, a := range l.Accepted {
		if _, err := time.Parse(time.RFC3339, a.At); err != nil {
			return "an accepted login's time isn't a time"
		}
		if badText(a.User, maxSecurityUser) || badText(a.Method, maxSecurityMethod) {
			return "an accepted login's user or method isn't usable"
		}
		if a.From != "unknown" && badAddress(a.From) {
			return "an accepted login's address isn't an address"
		}
	}
	for _, f := range l.FailedTop {
		if (f.From != "unknown" && badAddress(f.From)) || f.Count < 1 || badCount(f.Count) {
			return "a failed source isn't usable"
		}
	}
	return ""
}

// ---- what the console keeps -------------------------------------------------------------------

// serverSecurity is what is kept of one server's agent.
type serverSecurity struct {
	block    *NodeSecurity // the newest usable block; nil when the newest sync had none
	sawBlock bool          // the newest sync carried a block (usable or not)
}

// serverSecurityState is every server's, by server index. It is in memory only: after a restart a server
// waits for its agent's next sync (30 seconds) before it has facts again.
type serverSecurityState struct {
	mu      sync.Mutex
	servers map[int]*serverSecurity
}

// note records a sync of server index with the report's security block (nil when it had none). A block that
// doesn't pass checkSecurity is dropped (the reason is returned for the log): the server keeps the block it
// had, which is still its last usable reading. A sync with no block at all clears the server's block, since
// an agent that stops sending one has been replaced by an older one.
func (st *serverSecurityState) note(index int, sec *NodeSecurity, now time.Time) (dropped string) {
	if sec != nil {
		dropped = checkSecurity(sec, now)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.servers == nil {
		st.servers = map[int]*serverSecurity{}
	}
	sv := st.servers[index]
	if sv == nil {
		sv = &serverSecurity{}
		st.servers[index] = sv
	}
	switch {
	case sec == nil:
		sv.block, sv.sawBlock = nil, false
	case dropped != "":
		sv.sawBlock = true
	default:
		sv.block, sv.sawBlock = sec, true
	}
	return dropped
}

// forget drops a server's block (it was removed).
func (st *serverSecurityState) forget(index int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.servers, index)
}

// get is a server's newest usable block, nil without one, and why there is none: SecurityNoAgent for a node
// Caravana doesn't manage (index 0), SecurityAgentTooOld for an agent whose sync had no block,
// SecurityWaiting for no sync since the console started or a block that couldn't be used. The block is
// shared and never changed after it is stored.
func (st *serverSecurityState) get(index int) (block *NodeSecurity, reason string) {
	if index <= 0 {
		return nil, SecurityNoAgent
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	sv := st.servers[index]
	switch {
	case sv == nil:
		return nil, SecurityWaiting
	case sv.block != nil:
		return sv.block, ""
	case !sv.sawBlock:
		return nil, SecurityAgentTooOld
	}
	return nil, SecurityWaiting
}

// ---- the meaning ------------------------------------------------------------------------------

// passwordLogin says sshd lets a person log in with a password: password authentication is on, or the
// keyboard-interactive method is on and PAM answers it with the account's password.
func passwordLogin(s NodeSSH) bool {
	return s.PasswordAuthentication == "yes" || (s.KbdInteractiveAuthentication == "yes" && s.UsePam == "yes")
}

// rootLoginWord is sshd's PermitRootLogin in the console's words: "yes", "keys_only" (prohibit-password, and
// its old name without-password), "forced_commands_only", "no"; "" when sshd didn't say.
func rootLoginWord(v string) string {
	switch v {
	case "yes", "no":
		return v
	case "prohibit-password", "without-password":
		return "keys_only"
	case "forced-commands-only":
		return "forced_commands_only"
	}
	return ""
}

// classifySocket says whose a listening socket is. sshPorts are sshd's own ports: sshd (or the sshd-session of
// OpenSSH 9.8 and later) holds one, or systemd for a socket it holds for sshd; when sshd's ports are not known
// (its settings couldn't be read) the process name alone says it for sshd itself. Traefik holds 80 and 443,
// WireGuard's mesh port is a kernel socket (no process holds it), and the rest is told by the process: Nomad, Caravana (and its node
// agent), Docker's userland proxy. Anything else is "other".
func classifySocket(protocol string, port int, process string, sshPorts []int) string {
	sshPort := len(sshPorts) == 0 || slices.Contains(sshPorts, port)
	switch {
	case process == "docker-proxy":
		return SocketDocker
	case process == "nomad":
		return SocketNomad
	case process == "caravana" || process == "caravana-node":
		return SocketCaravana
	case process == "traefik" && (port == 80 || port == 443):
		return SocketTraefik
	case protocol == "udp" && port == mesh.Port && process == "":
		return SocketWireGuard // a kernel socket: a program bound to the port is someone else's
	case protocol == "tcp" && sshPort && (process == "sshd" || process == "sshd-session"):
		return SocketSSH
	case protocol == "tcp" && slices.Contains(sshPorts, port) && process == "systemd":
		return SocketSSH
	}
	return SocketOther
}

// ruleCovers says a ufw rule's ports and protocol include the port: "22", "80,443" or "60000:61000", or none
// for any port, and tcp, udp or none for both.
func ruleCovers(r NodeRule, protocol string, port int) bool {
	if r.Protocol != "" && r.Protocol != protocol {
		return false
	}
	if r.Ports == "" {
		return true
	}
	for _, item := range strings.Split(r.Ports, ",") {
		if lo, hi, isRange := strings.Cut(item, ":"); isRange {
			from, err1 := strconv.Atoi(lo)
			to, err2 := strconv.Atoi(hi)
			if err1 == nil && err2 == nil && port >= from && port <= to {
				return true
			}
		} else if n, err := strconv.Atoi(item); err == nil && n == port {
			return true
		}
	}
	return false
}

// firewallVerdict says whether ufw lets the internet reach a port. A published (Nomad) or Docker port is
// mapped before ufw's rules see the packet, so it is "bypassed". Without a firewall (not installed, or not
// active) every port is reachable: "no_firewall". An unreadable firewall says nothing: "unknown". Otherwise
// "allowed" when the default for incoming traffic is allow, or a rule from anywhere covers the port and
// protocol on no interface in particular or on publicIface, the interface of the default route (where the
// internet's traffic arrives; a rule on the mesh or on lo doesn't open a port to the internet). With no such
// rule the port is "blocked", or "unknown" when the agent cut the rule list (Truncated): a rule it left out may
// open it. IPv4 and IPv6 are not told apart: ufw writes a rule for both.
func firewallVerdict(kind, protocol string, port int, fw NodeFirewall, publicIface string) string {
	switch {
	case kind == SocketDocker || kind == SocketPublished:
		return SecurityFWBypassed
	case !fw.Installed || (fw.Error == "" && !fw.Active):
		return SecurityFWNoFirewall
	case fw.Error != "":
		return SecurityFWUnknown
	case fw.DefaultIncoming == "allow":
		return SecurityFWAllowed
	}
	for _, r := range fw.Allow {
		onPublic := r.Interface == "" || (publicIface != "" && r.Interface == publicIface)
		if r.From == "Anywhere" && onPublic && ruleCovers(r, protocol, port) {
			return SecurityFWAllowed
		}
	}
	if fw.Truncated {
		return SecurityFWUnknown
	}
	return SecurityFWBlocked
}

// isDHCPClient says a socket is the DHCP client's (68/udp and, for IPv6, 546/udp): a cloud VM's network
// configuration listens there and it isn't an exposure worth a needs-you item.
func isDHCPClient(protocol string, port int) bool {
	return protocol == "udp" && (port == 68 || port == 546)
}

// databasePorts are the container ports a database listens on by default: a published one gets a line of its
// own on the page (designer R18).
var databasePorts = []int{5432, 3306, 6379, 27017}

// SecurityPort is one row of a server's open ports: a socket the server listens on from a public address, or
// a port an app's copy on it publishes (feature 041). A socket is one row per protocol and port: Addresses
// are every address it is bound to ("0.0.0.0" and "::" for a dual-stack one), none for a published port.
type SecurityPort struct {
	Protocol  string
	Port      int
	Addresses []string
	Process   string // "" for a kernel socket, one whose owner isn't known, and a published port
	Kind      string // SocketSSH ... SocketOther
	// The app and service that publish the port (Kind SocketPublished), with the place the app is in.
	AppID, Project, Environment, AppName, Service string
	Firewall                                      string // SecurityFW...
	// Open says the internet can reach it: the firewall doesn't block it. A firewall that couldn't be read
	// says nothing, and the port isn't called open.
	Open bool
	// NeedsYou says it is open and neither Caravana's nor an app's (Other or Docker), bar the DHCP client:
	// the port server_port_open names.
	NeedsYou bool
	// Database says an app publishes a database port (5432, 3306, 6379 or 27017): anyone can try its password.
	Database bool
}

// Name is the port as the page writes it: "5432/tcp".
func (p SecurityPort) Name() string { return strconv.Itoa(p.Port) + "/" + p.Protocol }

// securitySockets is the sockets of a block as rows: one per protocol and port, addresses merged (IPv4 first),
// each told whose it is and what the firewall does. Pure.
func securitySockets(sec *NodeSecurity) []SecurityPort {
	var rows []SecurityPort
	index := map[string]int{}
	for _, k := range sec.Sockets.List {
		key := k.Protocol + "/" + strconv.Itoa(k.Port)
		i, seen := index[key]
		if !seen {
			index[key] = len(rows)
			rows = append(rows, SecurityPort{Protocol: k.Protocol, Port: k.Port})
			i = len(rows) - 1
		}
		row := &rows[i]
		if !slices.Contains(row.Addresses, k.Address) {
			row.Addresses = append(row.Addresses, k.Address)
		}
		if row.Process == "" {
			row.Process = k.Process
		}
	}
	for i := range rows {
		row := &rows[i]
		sort.SliceStable(row.Addresses, func(a, b int) bool {
			return !strings.Contains(row.Addresses[a], ":") && strings.Contains(row.Addresses[b], ":")
		})
		row.Kind = classifySocket(row.Protocol, row.Port, row.Process, sec.SSH.Ports)
		row.Firewall = firewallVerdict(row.Kind, row.Protocol, row.Port, sec.Firewall, sec.Sockets.Interface)
		row.Open = row.Firewall != SecurityFWBlocked && row.Firewall != SecurityFWUnknown
		row.NeedsYou = row.Open && (row.Kind == SocketOther || row.Kind == SocketDocker) && !isDHCPClient(row.Protocol, row.Port)
	}
	return rows
}

// sortSecurityPorts puts the rows in the page's order (designer R16): the ports that need the owner, then the
// ports apps publish, then SSH and Caravana's own that are open, then the rest: every port the firewall
// blocks (Caravana's own included) or that couldn't be judged, and the open ones that need nothing (the DHCP
// client); each group by port number, then protocol.
func sortSecurityPorts(rows []SecurityPort) {
	group := func(p SecurityPort) int {
		switch {
		case p.NeedsYou:
			return 0
		case p.Kind == SocketPublished:
			return 1
		case !p.Open || p.Kind == SocketOther || p.Kind == SocketDocker:
			return 3
		}
		return 2
	}
	sort.SliceStable(rows, func(a, b int) bool {
		x, y := rows[a], rows[b]
		if gx, gy := group(x), group(y); gx != gy {
			return gx < gy
		}
		if x.Port != y.Port {
			return x.Port < y.Port
		}
		return x.Protocol < y.Protocol
	})
}

// ---- the view ---------------------------------------------------------------------------------

// ServerSecurityView is what Service.ServerSecurity says about one server: the page's and the API's one
// source (feature 069). Reason is "" when the facts are known, else SecurityNoAgent, SecurityAgentTooOld or
// SecurityWaiting, and SSH, Fail2ban, Firewall and Logins are then nil; Ports still lists the ports apps
// publish on the server. Stale says the server hasn't synced for more than 15 minutes, so the facts are its
// last reading (ReadAt).
type ServerSecurityView struct {
	Server     string
	Managed    bool
	Reason     string
	LastReport time.Time // the server's newest sync; zero when it has made none
	Stale      bool
	ReadAt     time.Time // zero without facts

	SSH      *SecuritySSH
	Fail2ban *SecurityFail2ban
	Firewall *SecurityFirewall
	Ports    []SecurityPort
	// PortsError is the agent's error reading the sockets (the ones it could read are listed).
	PortsError string
	// PortsTruncated says the agent cut the list of sockets at the 64 it reads: some aren't listed.
	PortsTruncated bool
	// PublishedUnavailable says Nomad couldn't be read, so the ports apps publish on the server aren't listed.
	PublishedUnavailable bool
	Logins               *SecurityLogins
}

// SecuritySSH is how sshd is set. Known is false when sshd isn't installed or its settings couldn't be read
// (Error says why in the second case).
type SecuritySSH struct {
	Known bool
	Error string
	// PasswordLogin says a person can log in with a password; PasswordAuthentication, KeyboardInteractive and
	// UsePAM are the settings it comes from.
	PasswordLogin          bool
	PasswordAuthentication bool
	KeyboardInteractive    bool
	UsePAM                 bool
	RootLogin              string // "yes", "keys_only", "forced_commands_only", "no" or ""
	MaxAuthTries           int
	KeyLogin               bool
	Ports                  []int
}

// The states of Fail2ban.
const (
	Fail2banNotInstalled = "not_installed"
	Fail2banNotRunning   = "not_running"
	Fail2banRunning      = "running"
	Fail2banUnreadable   = "unreadable"
)

// SecurityFail2ban is what Fail2ban says: its state and its jails (sshd first, then by name).
type SecurityFail2ban struct {
	State string
	Error string
	Jails []SecurityJail
}

// SecurityJail is one jail. Banned lists at most 50 addresses of the CurrentlyBanned; BannedMore is the rest.
type SecurityJail struct {
	Name            string
	CurrentlyFailed int64
	TotalFailed     int64
	CurrentlyBanned int64
	TotalBanned     int64
	Banned          []string
	BannedMore      int64
}

// The states of the firewall.
const (
	FirewallActive       = "active"
	FirewallInactive     = "inactive"
	FirewallNotInstalled = "not_installed"
	FirewallUnreadable   = "unreadable"
)

// SecurityFirewall is the firewall's state and its default for incoming traffic.
type SecurityFirewall struct {
	State           string
	Error           string
	DefaultIncoming string
	// Truncated says the firewall has rules the agent didn't keep (more than it reads, or one it can't state):
	// a port none of the kept rules covers is then "unknown", not "blocked".
	Truncated bool
}

// SecurityLogins is who logged in over SSH and who tried: the newest accepted logins, the failed connections
// of the last 24 hours and the sources that made most.
type SecurityLogins struct {
	Error     string
	Accepted  []SecurityLogin
	Failed    int64
	FailedTop []SecurityFailedFrom
	Truncated bool
}

// SecurityLogin is one accepted login.
type SecurityLogin struct {
	At           time.Time
	User, Method string
	From         string
}

// SecurityFailedFrom is a source address and its failed connections.
type SecurityFailedFrom struct {
	From  string
	Count int64
}

// ServerSecurity says how a server stands: how sshd is set, what Fail2ban and the firewall do, which sockets
// listen on a public address and whose they are, which ports apps publish there, and who logged in. It reads
// the agent's last block from memory and Nomad for the copies on the server. An unknown server is
// ErrServerNotFound; one with no facts says why (Reason). Nothing here is stored or logged.
func (s *Service) ServerSecurity(ctx context.Context, name string) (ServerSecurityView, error) {
	view, err := s.Server(ctx, name)
	if err != nil {
		return ServerSecurityView{}, err
	}
	now := s.clock.Now().UTC()
	out := ServerSecurityView{Server: view.Name, Managed: view.Managed, LastReport: view.SeenAt}
	block, reason := s.serverSecurity.get(view.Index)
	out.Reason = reason
	if block != nil {
		out.Stale = !view.SeenAt.IsZero() && now.Sub(view.SeenAt) > securityStaleAfter
		fillSecurity(&out, block)
	}
	published, ok := s.publishedPorts(ctx, view)
	out.PublishedUnavailable = !ok
	for _, p := range published {
		// A socket on the same port and protocol is a real listener and keeps the row: it is the exposure.
		if !slices.ContainsFunc(out.Ports, func(o SecurityPort) bool { return o.Protocol == p.Protocol && o.Port == p.Port }) {
			out.Ports = append(out.Ports, p)
		}
	}
	sortSecurityPorts(out.Ports)
	return out, nil
}

// fillSecurity sets what a block says.
func fillSecurity(out *ServerSecurityView, sec *NodeSecurity) {
	out.ReadAt, _ = parseSecurityTime(sec.ReadAt)

	ssh := sec.SSH
	out.SSH = &SecuritySSH{
		Known: ssh.Installed && ssh.Error == "", Error: ssh.Error,
		PasswordLogin: passwordLogin(ssh), PasswordAuthentication: ssh.PasswordAuthentication == "yes",
		KeyboardInteractive: ssh.KbdInteractiveAuthentication == "yes", UsePAM: ssh.UsePam == "yes",
		RootLogin: rootLoginWord(ssh.PermitRootLogin), MaxAuthTries: ssh.MaxAuthTries,
		KeyLogin: ssh.PubkeyAuthentication == "yes", Ports: slices.Clone(ssh.Ports),
	}

	f2b := sec.Fail2ban
	out.Fail2ban = &SecurityFail2ban{Error: f2b.Error}
	switch {
	case !f2b.Installed:
		out.Fail2ban.State = Fail2banNotInstalled
	case !f2b.Running:
		out.Fail2ban.State = Fail2banNotRunning
	case f2b.Error != "" && len(f2b.Jails) == 0:
		out.Fail2ban.State = Fail2banUnreadable
	default:
		out.Fail2ban.State = Fail2banRunning
	}
	for _, j := range f2b.Jails {
		out.Fail2ban.Jails = append(out.Fail2ban.Jails, SecurityJail{
			Name: j.Name, CurrentlyFailed: j.CurrentlyFailed, TotalFailed: j.TotalFailed,
			CurrentlyBanned: j.CurrentlyBanned, TotalBanned: j.TotalBanned, Banned: slices.Clone(j.Banned),
			BannedMore: max(0, j.CurrentlyBanned-int64(len(j.Banned))),
		})
	}
	sort.SliceStable(out.Fail2ban.Jails, func(a, b int) bool {
		x, y := out.Fail2ban.Jails[a].Name, out.Fail2ban.Jails[b].Name
		if (x == "sshd") != (y == "sshd") {
			return x == "sshd"
		}
		return x < y
	})

	fw := sec.Firewall
	out.Firewall = &SecurityFirewall{Error: fw.Error, DefaultIncoming: fw.DefaultIncoming, Truncated: fw.Truncated}
	switch {
	case !fw.Installed:
		out.Firewall.State = FirewallNotInstalled
	case fw.Error != "":
		out.Firewall.State = FirewallUnreadable
	case fw.Active:
		out.Firewall.State = FirewallActive
	default:
		out.Firewall.State = FirewallInactive
	}

	out.Ports = securitySockets(sec)
	out.PortsError = sec.Sockets.Error
	out.PortsTruncated = sec.Sockets.Truncated

	l := sec.Logins
	out.Logins = &SecurityLogins{Error: l.Error, Failed: l.Failed, Truncated: l.Truncated}
	for _, a := range l.Accepted {
		at, ok := parseSecurityTime(a.At)
		if !ok {
			continue
		}
		out.Logins.Accepted = append(out.Logins.Accepted, SecurityLogin{At: at, User: a.User, Method: a.Method, From: a.From})
	}
	for _, f := range l.FailedTop {
		out.Logins.FailedTop = append(out.Logins.FailedTop, SecurityFailedFrom(f))
	}
}

// parseSecurityTime reads a time of the block, in UTC.
func parseSecurityTime(v string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339, v)
	return t.UTC(), err == nil
}

// publishedPorts are the ports apps publish (feature 041) on the server: every service with a published port
// that has a copy running on its node. A published port is open while its copy runs, whatever the firewall
// says. ok is false when Nomad or the stored apps couldn't be read, so the list is not known.
func (s *Service) publishedPorts(ctx context.Context, view ServerView) (ports []SecurityPort, ok bool) {
	nodes, err := s.deployer.Nodes(ctx)
	if err != nil {
		s.log.Warn("server security: can't read Nomad's nodes", "error", err)
		return nil, false
	}
	if view.NodeID == "" {
		return nil, true // Nomad has no node for the server: nothing runs there
	}
	nodeName := cmp.Or(nodeNameOf(nodes, view.NodeID), view.Name)
	copies, err := s.deployer.AllCopies(ctx)
	if err != nil {
		s.log.Warn("server security: can't read the copies from Nomad", "error", err)
		return nil, false
	}
	records, err := s.store.ListApps(ctx)
	if err != nil {
		s.log.Warn("server security: can't read the apps", "error", err)
		return nil, false
	}
	for _, rec := range records {
		running := map[string]bool{} // the services with a copy running on this node
		for _, c := range copies[rec.App.ID] {
			if c.Node == nodeName && !c.Terminal {
				running[c.Service] = true
			}
		}
		for _, svc := range rec.App.Services {
			if !running[svc.Name] {
				continue
			}
			for _, p := range svc.Ports {
				if !p.IsPublished() {
					continue
				}
				for _, proto := range publishedProtocols(p) {
					ports = append(ports, SecurityPort{
						Protocol: proto, Port: p.Published, Kind: SocketPublished, Firewall: SecurityFWBypassed, Open: true,
						AppID: rec.App.ID, Project: rec.Place.Project, Environment: rec.Place.Environment, AppName: rec.Place.Name,
						Service: svc.Name, Database: slices.Contains(databasePorts, p.ContainerPort),
					})
				}
			}
		}
	}
	return ports, true
}

// publishedProtocols are the protocols a published port is listed with: what the app speaks on it (tcp when
// it doesn't say), both for "tcp+udp". Nomad maps both for every port, but the app's word says which one is
// meant.
func publishedProtocols(p app.Port) []string {
	switch p.Protocol {
	case app.ProtocolUDP:
		return []string{"udp"}
	case app.ProtocolTCPUDP:
		return []string{"tcp", "udp"}
	}
	return []string{"tcp"}
}

// securityNote is the one place a sync's block is kept: noted, then taken out of the report so that
// nothing of it reaches the stored report. It logs only the reason a block was dropped, never its text.
func (s *Service) securityNote(index int, name string, report *NodeReport, now time.Time) {
	if dropped := s.serverSecurity.note(index, report.Security, now); dropped != "" {
		s.log.Warn("the security block of a sync was dropped", "server", name, "why", dropped)
	}
	report.Security = nil
}
