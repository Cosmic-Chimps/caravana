package service

import (
	"context"
	"fmt"
	"time"

	"github.com/cosmic-chimps/caravana/internal/metrics"
)

// The two security kinds of the needs-you list (feature 069), judged per server from the newest security
// block its agent sent and the console holds in memory:
//   - server_ssh_password_login: sshd lets a person log in with a password.
//   - server_port_open: a socket on a public address that is neither Caravana's own nor an app's published
//     port (Other or Docker, as classifySocket says) and that the firewall lets in, or Docker goes around.
//
// Both are warnings and carry the server, never an address. Their time is the reading's (readAt), not the
// moment the list is drawn, and never later than now (a server's clock may run up to 10 minutes fast). A block that is stale is still judged: the items stay until a fresh reading clears
// them. A server without a block in memory (the console just started, an older agent, a node Caravana doesn't
// manage) isn't judged: its items are neither opened nor resolved.
//
// The key of both is kind|||<name>: the server's name is the subject (problemSubject).

// maxNamedPorts is how many ports a server_port_open item names; the rest are counted.
const maxNamedPorts = 3

// securityItems reads the stored servers and the blocks held in memory. unjudged names the servers that have
// no block (see Attention.SecurityUnjudged).
func (s *Service) securityItems(ctx context.Context, now time.Time) (items []AttentionItem, unjudged []string, err error) {
	rows, err := s.store.ListServers(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, r := range rows {
		block, _ := s.serverSecurity.get(r.Index)
		if block == nil {
			unjudged = append(unjudged, r.Name)
			continue
		}
		items = append(items, securityItemsOf(r.Name, block, now)...)
	}
	return items, unjudged, nil
}

// securityItemsOf is the pure part: the items of one server's block, at the time of its reading. A block in
// memory passed checkSecurity, so its readAt is a time; one ahead of the console's clock counts as now.
func securityItemsOf(server string, sec *NodeSecurity, now time.Time) []AttentionItem {
	at, _ := parseSecurityTime(sec.ReadAt)
	if at.After(now) {
		at = now
	}
	var items []AttentionItem
	if passwordLogin(sec.SSH) {
		it := AttentionItem{Kind: AttentionSSHPasswordLogin, Server: server, Level: metrics.DiskWarning, When: at}
		it.Detail = plainText(ProblemParts(it, nil))
		items = append(items, it)
	}
	var open []SecurityPort
	for _, p := range securitySockets(sec) {
		if p.NeedsYou {
			open = append(open, p)
		}
	}
	if len(open) > 0 {
		sortSecurityPorts(open)
		it := AttentionItem{Kind: AttentionServerPortOpen, Server: server, Level: metrics.DiskWarning, When: at}
		for i, p := range open {
			if i == maxNamedPorts {
				it.PortsMore = len(open) - maxNamedPorts
				break
			}
			it.Ports = append(it.Ports, AttentionPort{Port: p.Port, Protocol: p.Protocol, Process: p.Process})
		}
		it.Detail = plainText(ProblemParts(it, nil))
		items = append(items, it)
	}
	return items
}

// sshPasswordParts is the password item's one wording: "SSH on fsn-1 accepts password logins."
func sshPasswordParts(it AttentionItem) []TextPart {
	return parts("SSH on ", mono(it.Server), " accepts password logins.")
}

// portOpenParts is the port item's one wording. One port: "Port 5432/tcp (postgres) on fsn-1 is open to the
// internet, and it isn't Caravana's or an app's." (no parenthesis when the program isn't known). Several:
// "3 ports on fsn-1 are open to the internet, and none of them is Caravana's or an app's: 5432/tcp, 6379/tcp
// and 8080/tcp." With more than three: "5 ports on …: 5432/tcp, 6379/tcp, 8080/tcp and 2 more." The program
// names are not in the several-port form; the item carries them.
func portOpenParts(it AttentionItem) []TextPart {
	total := len(it.Ports) + it.PortsMore
	if total == 1 && len(it.Ports) == 1 {
		p := it.Ports[0]
		if p.Process == "" {
			return parts("Port ", mono(p.Name()), " on ", mono(it.Server), " is open to the internet, and it isn't Caravana's or an app's.")
		}
		return parts("Port ", mono(p.Name()), " (", mono(p.Process), ") on ", mono(it.Server),
			" is open to the internet, and it isn't Caravana's or an app's.")
	}
	out := parts(plural(total, "port"), " on ", mono(it.Server), " are open to the internet, and none of them is Caravana's or an app's: ")
	for i, p := range it.Ports {
		switch {
		case i == 0:
		case i == len(it.Ports)-1 && it.PortsMore == 0:
			out = append(out, txt(" and "))
		default:
			out = append(out, txt(", "))
		}
		out = append(out, mono(p.Name()))
	}
	if it.PortsMore > 0 {
		out = append(out, txt(fmt.Sprintf(" and %d more", it.PortsMore)))
	}
	return append(out, txt("."))
}
