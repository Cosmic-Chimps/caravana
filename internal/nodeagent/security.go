package nodeagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Server security (feature 069, read only). Every few minutes the agent reads what an owner needs to judge a
// server's exposure: how sshd is set (`sshd -T`), what Fail2ban holds, which sockets listen on a public
// address, what the firewall (ufw) lets in, and who logged in or failed to, from the journal. The read is
// kept in /etc/caravana-node/security.json and goes in every report; the console decides what it means.
// Nothing here changes the server, and nothing here comes from the console: no command, path or jail name.
//
// Each of the five parts is read on its own. A part that can't be read says so in its own `error` and the
// others still fill, so one missing program never hides the rest. The parsers are pure functions of the
// text a program or /proc printed, tested on output captured from every supported system.

// The limits and timings of the security block (the console refuses more, and drops the block).
const (
	// securityFile keeps the last read, so the next 30-second sync reuses it for five minutes.
	securityFile = agentDir + "/security.json"
	// securityReadEvery is how old the kept read may get before the agent reads again.
	securityReadEvery = 5 * time.Minute
	// maxSecurityError is the longest error a part carries.
	maxSecurityError = 200
	// maxSSHPorts is the most ports of sshd a report names.
	maxSSHPorts = 16
	// maxJails, maxBanned are the most jails and banned addresses of a jail a report names.
	maxJails  = 16
	maxBanned = 50
	// maxSockets and maxFirewallRules are the most entries of each list; past them the list is cut and
	// truncated says so.
	maxSockets       = 64
	maxFirewallRules = 64
	// maxInterfaceAddrs is the most addresses of the default route's interface a report names.
	maxInterfaceAddrs = 16
	// maxAccepted and maxFailedTop are the logins and the sources of failures a report names.
	maxAccepted  = 10
	maxFailedTop = 5
	// journalLines and journalDays bound the journal read: past the lines, the oldest are not seen.
	journalLines = 20000
	journalDays  = 7
	// failedWindow is how far back failed logins are counted.
	failedWindow = 24 * time.Hour
	// sameConnectionGap is how far apart two lines of one source address and port may be and still belong
	// to one connection: a login attempt lasts at most LoginGraceTime (two minutes by default).
	sameConnectionGap = 5 * time.Minute
	// maxJournalMessage is the longest journal message the parser looks at.
	maxJournalMessage = 4096
	// maxUserName, maxMethodName and maxProcessName are the longest user, login method and process names a
	// report carries; longer ones are cut.
	maxUserName    = 64
	maxMethodName  = 32
	maxProcessName = 15
	// journalTimeout is how long reading the journal may take.
	journalTimeout = time.Minute

	sshdProgram     = "/usr/sbin/sshd"
	fail2banProgram = "/usr/bin/fail2ban-client"
	ufwProgram      = "/usr/sbin/ufw"
)

// jailNameRE is what a jail's name may be before it becomes the argument of `fail2ban-client status`: the
// characters Fail2ban's names use, and no leading "-", which the client would take for an option.
var jailNameRE = regexp.MustCompile(`^[A-Za-z0-9_.@][A-Za-z0-9_.@-]{0,63}$`)

// SecurityReport is the report's security block (contracts/agent.md). ReadAt is when the agent read it.
type SecurityReport struct {
	ReadAt   string           `json:"readAt"`
	SSH      SSHSecurity      `json:"ssh"`
	Fail2ban Fail2banSecurity `json:"fail2ban"`
	Sockets  SocketsSecurity  `json:"sockets"`
	Firewall FirewallSecurity `json:"firewall"`
	Logins   LoginsSecurity   `json:"logins"`
}

// SSHSecurity is sshd's effective settings, the words `sshd -T` prints (lowercase, as sshd says them).
type SSHSecurity struct {
	Installed                    bool   `json:"installed"`
	Error                        string `json:"error,omitempty"`
	Ports                        []int  `json:"ports"`
	PasswordAuthentication       string `json:"passwordAuthentication"`
	KbdInteractiveAuthentication string `json:"kbdInteractiveAuthentication"`
	UsePam                       string `json:"usePam"`
	PubkeyAuthentication         string `json:"pubkeyAuthentication"`
	PermitRootLogin              string `json:"permitRootLogin"`
	MaxAuthTries                 int    `json:"maxAuthTries"`
}

// Fail2banJail is one jail's counters and the addresses it holds banned now (at most maxBanned).
type Fail2banJail struct {
	Name            string   `json:"name"`
	CurrentlyFailed int64    `json:"currentlyFailed"`
	TotalFailed     int64    `json:"totalFailed"`
	CurrentlyBanned int64    `json:"currentlyBanned"`
	TotalBanned     int64    `json:"totalBanned"`
	Banned          []string `json:"banned"`
}

// Fail2banSecurity is what Fail2ban says. Installed is the client's file; Running is a server that
// answered `ping` with pong.
type Fail2banSecurity struct {
	Installed bool           `json:"installed"`
	Running   bool           `json:"running"`
	Error     string         `json:"error,omitempty"`
	Jails     []Fail2banJail `json:"jails"`
}

// ListeningSocket is one socket in the listening state (TCP) or bound with a port (UDP) on a public address.
// Process is the owner's name (comm, at most 15 bytes), "" for a socket of the kernel (WireGuard's) or one
// whose owner the agent couldn't find.
type ListeningSocket struct {
	Protocol string `json:"protocol"`
	Address  string `json:"address"`
	Port     int    `json:"port"`
	Process  string `json:"process"`
}

// SocketsSecurity is the sockets on a public address: the wildcard, or an address of the default route's
// interface (Interface and Addresses). Truncated says the list was cut at maxSockets.
type SocketsSecurity struct {
	Error     string            `json:"error,omitempty"`
	Interface string            `json:"interface"`
	Addresses []string          `json:"addresses"`
	List      []ListeningSocket `json:"list"`
	Truncated bool              `json:"truncated,omitempty"`
}

// FirewallRule is one ufw rule that lets traffic in. Ports is "22", "80,443", "60000:61000" or "" for any;
// Protocol is "tcp", "udp" or "" for both; Interface is where it applies ("" for any); From is "Anywhere" or
// an address or prefix; V6 marks the IPv6 twin of a rule.
type FirewallRule struct {
	Ports     string `json:"ports"`
	Protocol  string `json:"protocol"`
	Interface string `json:"interface,omitempty"`
	From      string `json:"from"`
	V6        bool   `json:"v6,omitempty"`
}

// FirewallSecurity is ufw's state. DefaultIncoming is "deny", "reject", "allow" or "".
type FirewallSecurity struct {
	Installed       bool           `json:"installed"`
	Active          bool           `json:"active"`
	Error           string         `json:"error,omitempty"`
	DefaultIncoming string         `json:"defaultIncoming"`
	Allow           []FirewallRule `json:"allow"`
	Truncated       bool           `json:"truncated,omitempty"`
}

// AcceptedLogin is one accepted ssh login. From is the peer's address, or "unknown" when sshd saw none (a
// connection over a socket that has no address).
type AcceptedLogin struct {
	At     string `json:"at"`
	User   string `json:"user"`
	Method string `json:"method"`
	From   string `json:"from"`
}

// FailedSource is a source address and how many failed connections it made in the last 24 hours.
type FailedSource struct {
	From  string `json:"from"`
	Count int    `json:"count"`
}

// LoginsSecurity is what sshd's messages in the journal say: the newest accepted logins, the number of
// failed connections in 24 hours with the five sources that made most, and how many lines were read.
// Truncated says the journal read hit its line limit before it reached back seven days.
type LoginsSecurity struct {
	Error     string          `json:"error,omitempty"`
	Accepted  []AcceptedLogin `json:"accepted"`
	Failed    int             `json:"failed"`
	FailedTop []FailedSource  `json:"failedTop"`
	LinesRead int             `json:"linesRead"`
	Truncated bool            `json:"truncated,omitempty"`
}

// ---- text helpers -------------------------------------------------------------------------------

// printable makes text safe to put in a report: valid UTF-8, no control characters or other
// unprintable ones, trimmed, at most limit bytes (cut between characters).
func printable(s string, limit int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f:
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	for len(s) > limit {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return strings.TrimSpace(s)
}

// partError is the text a failed part carries: the error cleaned and at most maxSecurityError bytes. It is
// the runner's error (the program, its first argument and the start of its standard error), never the
// program's output.
func partError(err error) string {
	return printable(clean(err.Error()), maxSecurityError)
}

// ---- sshd ---------------------------------------------------------------------------------------

// parseSshdT reads `sshd -T`, "<keyword> <value>" lines in lowercase. Several `port` lines are several
// ports. It fails when none of the settings the console judges is there: an answer that isn't sshd's.
func parseSshdT(out string) (SSHSecurity, error) {
	s := SSHSecurity{Ports: []int{}}
	found := 0
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		key, val, _ := strings.Cut(strings.TrimSpace(line), " ")
		val = printable(val, 32)
		if key == "port" {
			if p, err := strconv.Atoi(val); err == nil && p >= 1 && p <= 65535 && len(s.Ports) < maxSSHPorts && !slices.Contains(s.Ports, p) {
				s.Ports = append(s.Ports, p)
			}
			continue
		}
		if seen[key] {
			continue // sshd prints each of these once; the first wins
		}
		switch key {
		case "passwordauthentication":
			s.PasswordAuthentication = val
		case "kbdinteractiveauthentication":
			s.KbdInteractiveAuthentication = val
		case "usepam":
			s.UsePam = val
		case "pubkeyauthentication":
			s.PubkeyAuthentication = val
		case "permitrootlogin":
			s.PermitRootLogin = val
		case "maxauthtries":
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 || n > 1<<20 {
				continue
			}
			s.MaxAuthTries = n
		default:
			continue
		}
		seen[key] = true
		found++
	}
	if found == 0 {
		return SSHSecurity{}, errors.New("sshd -T printed none of the settings the console reads")
	}
	return s, nil
}

// sshRead reads sshd's settings. A host without sshd is installed: false, which isn't an error.
func (a *Agent) sshRead(ctx context.Context) SSHSecurity {
	if !fileExists(a.path(sshdProgram)) {
		return SSHSecurity{Ports: []int{}}
	}
	out, err := a.run(ctx, sshdProgram, "-T")
	if err != nil {
		return SSHSecurity{Installed: true, Ports: []int{}, Error: partError(err)}
	}
	s, err := parseSshdT(string(out))
	s.Installed = true
	if err != nil {
		s.Ports = []int{}
		s.Error = partError(err)
	}
	return s
}

// fileExists says there is a file (or any entry) at the path.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// ---- Fail2ban -----------------------------------------------------------------------------------

// parseFail2banPing says the server answered: `fail2ban-client ping` prints "Server replied: pong".
func parseFail2banPing(out string) bool {
	return strings.Contains(out, "pong")
}

// treeTrim removes the tree drawing `fail2ban-client status` puts before a label ("|- ", "`- ", "|  |- ").
func treeTrim(line string) string {
	return strings.TrimLeft(line, " \t|`-")
}

// parseFail2banStatus reads `fail2ban-client status`: the line "Jail list:<tab>sshd, nginx". Names that
// aren't a valid jail name are left out (they never become an argument), at most maxJails are returned.
// A text with no "Jail list" line fails.
func parseFail2banStatus(out string) ([]string, error) {
	for _, line := range strings.Split(out, "\n") {
		label, rest, ok := strings.Cut(treeTrim(line), ":")
		if !ok || strings.TrimSpace(label) != "Jail list" {
			continue
		}
		names := []string{}
		for _, n := range strings.FieldsFunc(rest, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			if jailNameRE.MatchString(n) && !slices.Contains(names, n) && len(names) < maxJails {
				names = append(names, n)
			}
		}
		return names, nil
	}
	return nil, errors.New("fail2ban-client status has no jail list")
}

// parseFail2banJail reads `fail2ban-client status <jail>`: four counters and the banned list. Banned
// addresses are checked as addresses or prefixes (anything else is left out) and at most maxBanned are
// kept; CurrentlyBanned still says how many there are. A text missing a counter fails.
func parseFail2banJail(name, out string) (Fail2banJail, error) {
	j := Fail2banJail{Name: name, Banned: []string{}}
	have := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		label, val, ok := strings.Cut(treeTrim(line), ":")
		if !ok {
			continue
		}
		label, val = strings.TrimSpace(label), strings.TrimSpace(val)
		var target *int64
		switch label {
		case "Currently failed":
			target = &j.CurrentlyFailed
		case "Total failed":
			target = &j.TotalFailed
		case "Currently banned":
			target = &j.CurrentlyBanned
		case "Total banned":
			target = &j.TotalBanned
		case "Banned IP list":
			for _, f := range strings.Fields(val) {
				if len(j.Banned) >= maxBanned {
					break
				}
				if s, ok := normalizeAddrOrPrefix(f); ok {
					j.Banned = append(j.Banned, s)
				}
			}
			have[label] = true
			continue
		default:
			continue
		}
		n, err := strconv.ParseInt(val, 10, 64)
		if err != nil || n < 0 || n > 1<<40 {
			return Fail2banJail{}, fmt.Errorf("jail %s: %q isn't a count", name, label)
		}
		*target = n
		have[label] = true
	}
	for _, l := range []string{"Currently failed", "Total failed", "Currently banned", "Total banned"} {
		if !have[l] {
			return Fail2banJail{}, fmt.Errorf("jail %s: no %q line", name, l)
		}
	}
	return j, nil
}

// normalizeAddrOrPrefix returns an IP address or a prefix in its canonical text, or false for any other text.
func normalizeAddrOrPrefix(s string) (string, bool) {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.WithZone("").String(), true
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.String(), true
	}
	return "", false
}

// fail2banRead asks Fail2ban. A server that doesn't answer ping is simply not running (a stopped one is
// refused with exit 255); one that answers is asked for its jails. A jail that can't be read puts its error
// in the part's Error and the other jails are still read.
func (a *Agent) fail2banRead(ctx context.Context) Fail2banSecurity {
	f := Fail2banSecurity{Jails: []Fail2banJail{}}
	if !fileExists(a.path(fail2banProgram)) {
		return f
	}
	f.Installed = true
	out, err := a.run(ctx, fail2banProgram, "ping")
	if err != nil || !parseFail2banPing(string(out)) {
		return f
	}
	f.Running = true
	out, err = a.run(ctx, fail2banProgram, "status")
	if err != nil {
		f.Error = partError(err)
		return f
	}
	names, err := parseFail2banStatus(string(out))
	if err != nil {
		f.Error = partError(err)
		return f
	}
	for _, name := range names {
		out, err := a.run(ctx, fail2banProgram, "status", name)
		if err == nil {
			var j Fail2banJail
			if j, err = parseFail2banJail(name, string(out)); err == nil {
				f.Jails = append(f.Jails, j)
				continue
			}
		}
		if f.Error == "" {
			f.Error = partError(err)
		}
	}
	return f
}

// ---- sockets ------------------------------------------------------------------------------------

// procSocket is one line of /proc/net/{tcp,tcp6,udp,udp6} that is listening (TCP) or bound with a port (UDP).
type procSocket struct {
	Protocol string // "tcp" or "udp"
	Addr     netip.Addr
	Port     int
	Inode    uint64 // 0 for a socket that belongs to the kernel
}

// parseProcNet reads one of /proc/net/{tcp,tcp6,udp,udp6}. A TCP socket counts in state 0A (LISTEN), a UDP
// socket in state 07 with a local port. Addresses are the kernel's hex: four-byte words written in the host's
// byte order (little endian on every system Caravana supports), so 0F05A8C0 is 192.168.5.15; an IPv4-mapped
// IPv6 address is returned as the IPv4 one. Lines that aren't sockets (the header) are skipped.
func parseProcNet(text, protocol string) []procSocket {
	state := "0A"
	if protocol == "udp" {
		state = "07"
	}
	var out []procSocket
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !strings.HasSuffix(f[0], ":") || f[3] != state {
			continue
		}
		host, portHex, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		addr, ok := parseProcAddr(host)
		port, err := strconv.ParseUint(portHex, 16, 16)
		inode, err2 := strconv.ParseUint(f[9], 10, 64)
		if !ok || err != nil || err2 != nil || port == 0 {
			continue
		}
		out = append(out, procSocket{Protocol: protocol, Addr: addr, Port: int(port), Inode: inode})
	}
	return out
}

// parseProcAddr reads the kernel's hex address: 8 digits for IPv4, 32 for IPv6, each four bytes little endian.
func parseProcAddr(h string) (netip.Addr, bool) {
	if len(h) != 8 && len(h) != 32 {
		return netip.Addr{}, false
	}
	b := make([]byte, 0, 16)
	for i := 0; i < len(h); i += 8 {
		w, err := strconv.ParseUint(h[i:i+8], 16, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		b = append(b, byte(w), byte(w>>8), byte(w>>16), byte(w>>24))
	}
	addr, ok := netip.AddrFromSlice(b)
	if !ok {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}

// parseIPAddrShow reads the addresses of one interface from `ip -o addr show`: lines like
// "2: eth0    inet 192.168.5.15/24 metric 200 brd ... scope global ...". Lines of other interfaces are skipped
// (the command is asked for one, the filter makes the parser right for the whole list too). At most
// maxInterfaceAddrs are returned.
func parseIPAddrShow(out, iface string) []netip.Addr {
	var addrs []netip.Addr
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 || f[1] != iface || (f[2] != "inet" && f[2] != "inet6") {
			continue
		}
		p, err := netip.ParsePrefix(f[3])
		if err != nil || len(addrs) >= maxInterfaceAddrs {
			continue
		}
		if a := p.Addr().Unmap().WithZone(""); !slices.Contains(addrs, a) {
			addrs = append(addrs, a)
		}
	}
	return addrs
}

// publicSockets keeps the sockets that listen on the wildcard address or on one of the interface's addresses,
// once each (protocol, address, port), sorted by port, then protocol, then address, and cut at maxSockets
// (the second result says it was cut).
func publicSockets(all []procSocket, ifaceAddrs []netip.Addr) ([]procSocket, bool) {
	var out []procSocket
	seen := map[string]bool{}
	for _, s := range all {
		if !s.Addr.IsUnspecified() && !slices.Contains(ifaceAddrs, s.Addr) {
			continue
		}
		key := s.Protocol + "|" + s.Addr.String() + "|" + strconv.Itoa(s.Port)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Port != b.Port {
			return a.Port < b.Port
		}
		if a.Protocol != b.Protocol {
			return a.Protocol < b.Protocol
		}
		return a.Addr.Less(b.Addr)
	})
	if len(out) > maxSockets {
		return out[:maxSockets], true
	}
	return out, false
}

// socketOwners names the process that holds each wanted socket inode. It walks /proc/<pid>/fd/* for the links
// "socket:[inode]" and reads /proc/<pid>/comm of the holder. When several processes hold one socket (socket
// activation: systemd holds sshd's), the first that isn't "systemd" is the owner; processes are walked in pid
// order so the answer is the same every time. A process that ends during the walk, or one the agent can't read,
// is skipped. An inode with no holder is absent from the answer.
func (a *Agent) socketOwners(wanted map[uint64]bool) map[uint64]string {
	owners := map[uint64]string{}
	if len(wanted) == 0 {
		return owners
	}
	entries, err := os.ReadDir(a.path("/proc"))
	if err != nil {
		return owners
	}
	var pids []int
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	sort.Ints(pids)
	for _, pid := range pids {
		dir := a.path("/proc/" + strconv.Itoa(pid))
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		comm, commRead := "", false
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
			if err != nil {
				continue
			}
			inode, ok := socketInode(link)
			if !ok || !wanted[inode] {
				continue
			}
			if !commRead {
				commRead = true
				if b, err := os.ReadFile(filepath.Join(dir, "comm")); err == nil {
					comm = printable(string(b), maxProcessName)
				}
			}
			if comm == "" {
				break
			}
			if cur, has := owners[inode]; !has || (cur == "systemd" && comm != "systemd") {
				owners[inode] = comm
			}
		}
	}
	return owners
}

// socketInode reads "socket:[12345]" as 12345.
func socketInode(link string) (uint64, bool) {
	rest, ok := strings.CutPrefix(link, "socket:[")
	if !ok {
		return 0, false
	}
	n, ok := strings.CutSuffix(rest, "]")
	if !ok {
		return 0, false
	}
	inode, err := strconv.ParseUint(n, 10, 64)
	return inode, err == nil
}

// socketsRead lists the sockets on public addresses and their owners. The interface is the default route's
// (State.PublicInterface, else the route table); without one only the wildcard sockets are kept. A file of
// /proc or the address list that can't be read says so in Error, and what could be read is still listed.
func (a *Agent) socketsRead(ctx context.Context, st State) SocketsSecurity {
	s := SocketsSecurity{Addresses: []string{}, List: []ListeningSocket{}}
	iface := st.PublicInterface
	if !interfaceRE.MatchString(iface) {
		iface = a.defaultRouteInterface(ctx)
	}
	s.Interface = iface
	var ifaceAddrs []netip.Addr
	var problems []string
	if iface != "" {
		if out, err := a.run(ctx, "ip", "-o", "addr", "show", "dev", iface); err != nil {
			problems = append(problems, partError(err))
		} else {
			ifaceAddrs = parseIPAddrShow(string(out), iface)
		}
	}
	for _, addr := range ifaceAddrs {
		s.Addresses = append(s.Addresses, addr.String())
	}

	var all []procSocket
	for _, f := range []struct{ file, protocol string }{{"tcp", "tcp"}, {"tcp6", "tcp"}, {"udp", "udp"}, {"udp6", "udp"}} {
		b, err := os.ReadFile(a.path("/proc/net/" + f.file))
		if err != nil {
			problems = append(problems, "can't read /proc/net/"+f.file)
			continue
		}
		all = append(all, parseProcNet(string(b), f.protocol)...)
	}
	public, truncated := publicSockets(all, ifaceAddrs)
	s.Truncated = truncated
	wanted := map[uint64]bool{}
	for _, p := range public {
		if p.Inode != 0 {
			wanted[p.Inode] = true
		}
	}
	owners := a.socketOwners(wanted)
	for _, p := range public {
		s.List = append(s.List, ListeningSocket{Protocol: p.Protocol, Address: p.Addr.String(), Port: p.Port, Process: owners[p.Inode]})
	}
	if len(problems) > 0 {
		s.Error = printable(strings.Join(problems, "; "), maxSecurityError)
	}
	return s
}

// ---- firewall -----------------------------------------------------------------------------------

var (
	// ufwRuleRE splits a rule's line into To, Action and From. ufw pads the columns to a width, so a long "to"
	// ("Anywhere (v6) on caravana-mesh") leaves one space before the action: the action is found by its words.
	ufwRuleRE = regexp.MustCompile(`^(\S.*?)\s+((?:ALLOW|DENY|REJECT|LIMIT)(?: (?:IN|OUT|FWD))?)\s+(\S.*)$`)
	// ufwParensRE matches a parenthesized part of a column, one level of nesting inside: "(v6)", "(OpenSSH)" and
	// "(OpenSSH (v6))".
	ufwParensRE = regexp.MustCompile(`\s*\((?:[^()]|\([^()]*\))*\)`)
	// ufwPortsRE is a rule's destination ports: "22", "22/tcp", "80,443/tcp", "60000:61000/udp".
	ufwPortsRE = regexp.MustCompile(`^([0-9:,]+)(?:/(tcp|udp))?$`)
	// ufwDefaultRE is "Default: deny (incoming), allow (outgoing), disabled (routed)".
	ufwDefaultRE = regexp.MustCompile(`^Default:\s*(\w+)\s*\(incoming\)`)
)

// parseUfwVerbose reads `ufw status verbose`. "Status: inactive" has nothing else. For an active firewall it
// reads the default for incoming traffic and the rules that let traffic in (ALLOW IN, ALLOW, LIMIT IN, which
// lets traffic in with a rate limit). Each rule's "to" column becomes ports, protocol and interface; the
// names of application profiles in parentheses are dropped, ufw prints their ports too; "(v6)" marks the
// IPv6 twin of a rule. An allowance the agent can't state in these words (one that names a destination
// address) is left out and marks the list Truncated, as do rules past maxFirewallRules: the console then calls
// a port no kept rule covers "unknown", never "blocked".
func parseUfwVerbose(out string) (FirewallSecurity, error) {
	f := FirewallSecurity{Allow: []FirewallRule{}}
	sawStatus := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if status, ok := strings.CutPrefix(line, "Status:"); ok {
			sawStatus = true
			f.Active = strings.TrimSpace(status) == "active"
			continue
		}
		if m := ufwDefaultRE.FindStringSubmatch(line); m != nil {
			switch m[1] {
			case "deny", "reject", "allow":
				f.DefaultIncoming = m[1]
			}
			continue
		}
		m := ufwRuleRE.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		rule, ok := parseUfwRule(m[1], m[2], m[3])
		if !ok {
			if ufwLetsIn(m[2]) {
				f.Truncated = true // an allowance the agent can't state: what it opens isn't known
			}
			continue
		}
		if len(f.Allow) >= maxFirewallRules {
			f.Truncated = true
			break
		}
		f.Allow = append(f.Allow, rule)
	}
	if !sawStatus {
		return FirewallSecurity{Allow: []FirewallRule{}}, errors.New("ufw status has no Status line")
	}
	return f, nil
}

// ufwLetsIn says a rule's action lets traffic in: ALLOW IN, ALLOW, LIMIT IN and LIMIT.
func ufwLetsIn(action string) bool {
	switch action {
	case "ALLOW IN", "ALLOW", "LIMIT IN", "LIMIT":
		return true
	}
	return false
}

// parseUfwRule reads the three columns of a rule line: To, Action, From.
func parseUfwRule(to, action, from string) (FirewallRule, bool) {
	if !ufwLetsIn(action) {
		return FirewallRule{}, false
	}
	r := FirewallRule{V6: strings.Contains(to, "(v6)") || strings.Contains(from, "(v6)")}
	to = strings.TrimSpace(ufwParensRE.ReplaceAllString(to, ""))
	from = strings.TrimSpace(ufwParensRE.ReplaceAllString(from, ""))

	dest, iface, hasIface := strings.Cut(to, " on ")
	if hasIface {
		if !interfaceRE.MatchString(strings.TrimSpace(iface)) {
			return FirewallRule{}, false
		}
		r.Interface = strings.TrimSpace(iface)
	}
	dest = strings.TrimSpace(dest)
	if dest != "Anywhere" {
		m := ufwPortsRE.FindStringSubmatch(dest)
		if m == nil {
			return FirewallRule{}, false
		}
		r.Ports, r.Protocol = m[1], m[2]
	}
	if from == "Anywhere" {
		r.From = from
	} else if s, ok := normalizeAddrOrPrefix(from); ok {
		r.From = s
	} else {
		return FirewallRule{}, false
	}
	return r, true
}

// firewallRead reads ufw. A host without ufw is installed: false, which isn't an error.
func (a *Agent) firewallRead(ctx context.Context) FirewallSecurity {
	if !fileExists(a.path(ufwProgram)) {
		return FirewallSecurity{Allow: []FirewallRule{}}
	}
	out, err := a.run(ctx, ufwProgram, "status", "verbose")
	if err != nil {
		return FirewallSecurity{Installed: true, Allow: []FirewallRule{}, Error: partError(err)}
	}
	f, err := parseUfwVerbose(string(out))
	f.Installed = true
	if err != nil {
		f.Error = partError(err)
	}
	return f
}

// ---- logins -------------------------------------------------------------------------------------

type loginKind int

const (
	loginAccepted loginKind = iota + 1
	loginFailed
)

// loginEvent is one line of sshd's messages that says a login was accepted, or that an attempt failed.
type loginEvent struct {
	at     time.Time
	kind   loginKind
	addr   string // the peer's address; "unknown" when sshd printed UNKNOWN
	port   int
	user   string // accepted logins only
	method string // accepted logins only
}

// journalLine is the part of one `journalctl -o json` line the parser reads. MESSAGE is a string, or an array
// of bytes when it isn't valid UTF-8, or null when it is too long for journald to print.
type journalLine struct {
	Message  json.RawMessage `json:"MESSAGE"`
	Realtime string          `json:"__REALTIME_TIMESTAMP"`
}

// message returns the line's text, or false when it has none.
func (l journalLine) message() (string, bool) {
	var s string
	if json.Unmarshal(l.Message, &s) == nil {
		return s, true
	}
	var b []byte // a JSON array of numbers decodes into bytes
	if json.Unmarshal(l.Message, &b) == nil && len(b) > 0 {
		return string(b), true
	}
	return "", false
}

// parseSSHMessage classifies one sshd message (research R3). It returns false for every message that is neither
// an accepted login nor a sign of a failed attempt:
//
//	Accepted publickey for ubuntu from 203.0.113.4 port 5022 ssh2: ED25519 SHA256:...      accepted
//	Invalid user admin from 203.0.113.7 port 53198                                          failed
//	Failed password for root from 203.0.113.7 port 53198 ssh2                               failed
//	Failed password for invalid user admin from 203.0.113.7 port 53198 ssh2                 failed
//	Connection closed by authenticating user root 203.0.113.7 port 53214 [preauth]          failed
//	Disconnected from invalid user admin 203.0.113.7 port 53198 [preauth]                   failed
//
// The peer is the word before the last "port <number>"; UNKNOWN (a connection over a socket with no address,
// such as Lima's vsock forward) is kept as "unknown".
func parseSSHMessage(msg string) (loginEvent, bool) {
	f := strings.Fields(msg)
	var ev loginEvent
	switch {
	case len(f) >= 6 && f[0] == "Accepted" && f[2] == "for" && f[4] == "from":
		ev.kind = loginAccepted
		ev.method = printable(f[1], maxMethodName)
		ev.user = printable(f[3], maxUserName)
	case len(f) >= 2 && f[0] == "Invalid" && f[1] == "user":
		ev.kind = loginFailed
	case len(f) >= 3 && f[0] == "Failed" && f[2] == "for":
		ev.kind = loginFailed
	case len(f) >= 5 && f[0] == "Connection" && f[1] == "closed" && f[2] == "by" && preauthUser(f[3:]):
		ev.kind = loginFailed
	case len(f) >= 4 && f[0] == "Disconnected" && f[1] == "from" && preauthUser(f[2:]):
		ev.kind = loginFailed
	default:
		return loginEvent{}, false
	}
	for i := len(f) - 2; i >= 1; i-- {
		if f[i] != "port" {
			continue
		}
		port, err := strconv.Atoi(f[i+1])
		if err != nil || port < 0 || port > 65535 {
			return loginEvent{}, false
		}
		ev.port = port
		if f[i-1] == "UNKNOWN" {
			ev.addr = "unknown"
			return ev, true
		}
		a, err := netip.ParseAddr(f[i-1])
		if err != nil {
			return loginEvent{}, false
		}
		ev.addr = a.Unmap().WithZone("").String()
		return ev, true
	}
	return loginEvent{}, false
}

// preauthUser says the words are "invalid user" or "authenticating user" and end with "[preauth]": the
// closes of a connection that never logged in.
func preauthUser(f []string) bool {
	return len(f) >= 3 && (f[0] == "invalid" || f[0] == "authenticating") && f[1] == "user" && f[len(f)-1] == "[preauth]"
}

// parseJournalLogins reads the journal's sshd messages (`journalctl -o json`, one object per line, newest
// first). It lists the newest maxAccepted accepted logins, and counts the failed connections of the last
// 24 hours before now (spec decision 4): the lines of one source address and port, no more than
// sameConnectionGap apart, are one connection, and it failed when one of them is a failure and none is an
// accepted login. Three lines of one bot connection count once. The five sources with most failed
// connections are named, ties by address. Lines that aren't JSON, have no usable time or no message are read
// (counted in LinesRead) but say nothing. Truncated says the read reached journalLines before the oldest line
// was older than journalDays days.
func parseJournalLogins(out []byte, now time.Time) LoginsSecurity {
	l := LoginsSecurity{Accepted: []AcceptedLogin{}, FailedTop: []FailedSource{}}
	var events []loginEvent
	var oldest time.Time
	for _, raw := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		l.LinesRead++
		var jl journalLine
		if json.Unmarshal([]byte(raw), &jl) != nil {
			continue
		}
		us, err := strconv.ParseInt(jl.Realtime, 10, 64)
		if err != nil || us <= 0 {
			continue
		}
		at := time.UnixMicro(us).UTC()
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		msg, ok := jl.message()
		if !ok || len(msg) > maxJournalMessage {
			continue
		}
		if ev, ok := parseSSHMessage(msg); ok {
			ev.at = at
			events = append(events, ev)
		}
	}
	l.Truncated = l.LinesRead >= journalLines && !oldest.IsZero() && oldest.After(now.AddDate(0, 0, -journalDays))

	sort.SliceStable(events, func(i, j int) bool { return events[i].at.Before(events[j].at) })

	type connection struct {
		addr             string
		last             time.Time
		failed, accepted bool
	}
	var conns []*connection
	open := map[string]*connection{} // the latest connection of each address and port
	cutoff := now.Add(-failedWindow)
	for _, ev := range events {
		if ev.kind == loginAccepted {
			l.Accepted = append(l.Accepted, AcceptedLogin{At: ev.at.Format(time.RFC3339), User: ev.user, Method: ev.method, From: ev.addr})
		}
		if ev.at.Before(cutoff) {
			continue
		}
		key := ev.addr + "|" + strconv.Itoa(ev.port)
		c := open[key]
		if c == nil || ev.at.Sub(c.last) > sameConnectionGap {
			c = &connection{addr: ev.addr}
			open[key] = c
			conns = append(conns, c)
		}
		c.last = ev.at
		if ev.kind == loginFailed {
			c.failed = true
		} else {
			c.accepted = true
		}
	}
	// Events were sorted oldest first; the list is newest first and keeps the newest ten.
	slices.Reverse(l.Accepted)
	if len(l.Accepted) > maxAccepted {
		l.Accepted = l.Accepted[:maxAccepted]
	}

	perAddr := map[string]int{}
	for _, c := range conns {
		if c.failed && !c.accepted {
			l.Failed++
			perAddr[c.addr]++
		}
	}
	for addr, n := range perAddr {
		l.FailedTop = append(l.FailedTop, FailedSource{From: addr, Count: n})
	}
	sort.Slice(l.FailedTop, func(i, j int) bool {
		a, b := l.FailedTop[i], l.FailedTop[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.From < b.From
	})
	if len(l.FailedTop) > maxFailedTop {
		l.FailedTop = l.FailedTop[:maxFailedTop]
	}
	return l
}

// loginsRead reads sshd's messages from the journal (research R3 and plan D6: by syslog identifier, since
// OpenSSH 9.8 logs as sshd-session and Ubuntu 26.04 runs a unit per connection). A host without sshd has no
// logins to read.
func (a *Agent) loginsRead(ctx context.Context) LoginsSecurity {
	if !fileExists(a.path(sshdProgram)) {
		return LoginsSecurity{Accepted: []AcceptedLogin{}, FailedTop: []FailedSource{}}
	}
	out, err := a.runLong(ctx, journalTimeout, "journalctl",
		"SYSLOG_IDENTIFIER=sshd", "SYSLOG_IDENTIFIER=sshd-session", "SYSLOG_IDENTIFIER=sshd-auth",
		"--since=-7d", "-r", "-n", strconv.Itoa(journalLines), "-o", "json", "--output-fields=MESSAGE", "--no-pager", "-q")
	if err != nil {
		return LoginsSecurity{Accepted: []AcceptedLogin{}, FailedTop: []FailedSource{}, Error: partError(err)}
	}
	return parseJournalLogins(out, a.now())
}

// ---- the read and its cadence -------------------------------------------------------------------

// securityFileContent is what security.json holds: the block and the version of the agent that read it, so an
// upgraded agent reads again rather than send a block in the old shape for five minutes.
type securityFileContent struct {
	Agent    string          `json:"agent"`
	Security *SecurityReport `json:"security"`
}

// securityRead reads the five parts, each on its own.
func (a *Agent) securityRead(ctx context.Context, st State) *SecurityReport {
	return &SecurityReport{
		ReadAt:   a.now().UTC().Format(time.RFC3339),
		SSH:      a.sshRead(ctx),
		Fail2ban: a.fail2banRead(ctx),
		Sockets:  a.socketsRead(ctx, st),
		Firewall: a.firewallRead(ctx),
		Logins:   a.loginsRead(ctx),
	}
}

// security is the block of this report. The read is kept in security.json and redone when the file is missing,
// unreadable, written by another version of the agent, older than securityReadEvery or dated in the future
// (a clock that went back); the other 30-second syncs send the kept block. A read that can't be kept still goes
// in this report. The agent prints nothing of the block.
func (a *Agent) security(ctx context.Context, st State) *SecurityReport {
	now := a.now()
	if b, ok, err := readIfExists(a.path(securityFile)); err == nil && ok {
		var kept securityFileContent
		if json.Unmarshal(b, &kept) == nil && kept.Security != nil && kept.Agent == a.Version {
			if at, err := time.Parse(time.RFC3339, kept.Security.ReadAt); err == nil && !at.After(now) && now.Sub(at) < securityReadEvery {
				return kept.Security
			}
		}
	}
	block := a.securityRead(ctx, st)
	b, err := json.Marshal(securityFileContent{Agent: a.Version, Security: block})
	if err == nil {
		err = a.ensureAgentDir()
	}
	if err == nil {
		err = writeFile(a.path(securityFile), b, 0o600)
	}
	if err != nil {
		a.warn("caravana node sync: the security read wasn't kept: %v", err)
	}
	return block
}
