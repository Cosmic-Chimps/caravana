package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/nodeagent"
)

// Feature 069: getServerSecurity. A server whose agent sends a security block has facts (checked against the
// contract), one whose agent sends none says why, a block the console can't use never fails the sync, and
// the answer is for owners and admins only.

// securityAnswer is the part of schema ServerSecurity the tests read.
type securityAnswer struct {
	Server     string     `json:"server"`
	Managed    bool       `json:"managed"`
	Reason     string     `json:"reason"`
	LastReport *time.Time `json:"lastReport"`
	Stale      bool       `json:"stale"`
	ReadAt     *time.Time `json:"readAt"`
	SSH        *struct {
		Known         bool   `json:"known"`
		PasswordLogin bool   `json:"passwordLogin"`
		RootLogin     string `json:"rootLogin"`
		MaxAuthTries  int    `json:"maxAuthTries"`
		KeyLogin      bool   `json:"keyLogin"`
		Ports         []int  `json:"ports"`
	} `json:"ssh"`
	Fail2ban *struct {
		State string `json:"state"`
		Jails []struct {
			Name       string   `json:"name"`
			Banned     []string `json:"banned"`
			BannedMore int      `json:"bannedMore"`
		} `json:"jails"`
	} `json:"fail2ban"`
	Firewall *struct {
		State     string `json:"state"`
		Truncated bool   `json:"truncated"`
	} `json:"firewall"`
	Ports []struct {
		Protocol  string   `json:"protocol"`
		Port      int      `json:"port"`
		Addresses []string `json:"addresses"`
		Process   string   `json:"process"`
		Kind      string   `json:"kind"`
		Firewall  string   `json:"firewall"`
		Open      bool     `json:"open"`
		NeedsYou  bool     `json:"needsYou"`
	} `json:"ports"`
	PortsError     string `json:"portsError"`
	PortsTruncated bool   `json:"portsTruncated"`
	Logins         *struct {
		Accepted []struct {
			User string `json:"user"`
			From string `json:"from"`
		} `json:"accepted"`
		Failed    int `json:"failed"`
		FailedTop []struct {
			From  string `json:"from"`
			Count int    `json:"count"`
		} `json:"failedTop"`
	} `json:"logins"`
}

// getSecurity reads GET /v1/servers/{name}/security, checking its status, header and schema.
func getSecurity(t *testing.T, e *testEnv, name string) (securityAnswer, []byte) {
	t.Helper()
	status, hdr, raw := call(t, http.MethodGet, e.URL+"/v1/servers/"+name+"/security", "", "")
	if status != http.StatusOK || hdr.Get("Cache-Control") != "no-store" || hdr.Get("Content-Type") != "application/json" {
		t.Fatalf("getServerSecurity(%s) = %d (Cache-Control %q) %s", name, status, hdr.Get("Cache-Control"), raw)
	}
	checkSchema(t, loadContract(t), raw, "ServerSecurity")
	return decodeAs[securityAnswer](t, raw), raw
}

// securityBlock is a security block as an agent writes it: SSH, Traefik and WireGuard open and let in, a
// database on 0.0.0.0:5432 behind the firewall, and the sentinel address seen three ways.
func securityBlock(at time.Time) map[string]any {
	rule := func(ports, proto string) map[string]any {
		return map[string]any{"ports": ports, "protocol": proto, "from": "Anywhere"}
	}
	return map[string]any{
		"readAt": at.UTC().Format(time.RFC3339),
		"ssh": map[string]any{"installed": true, "ports": []int{22}, "passwordAuthentication": "no", "kbdInteractiveAuthentication": "no",
			"usePam": "yes", "pubkeyAuthentication": "yes", "permitRootLogin": "prohibit-password", "maxAuthTries": 6},
		"fail2ban": map[string]any{"installed": true, "running": true, "jails": []any{map[string]any{
			"name": "sshd", "currentlyFailed": 2, "totalFailed": 41, "currentlyBanned": 61, "totalBanned": 90, "banned": []string{"203.0.113.77"}}}},
		"sockets": map[string]any{"interface": "eth0", "addresses": []string{"192.168.5.15"}, "list": []any{
			map[string]any{"protocol": "tcp", "address": "0.0.0.0", "port": 22, "process": "sshd"},
			map[string]any{"protocol": "tcp", "address": "::", "port": 22, "process": "sshd"},
			map[string]any{"protocol": "tcp", "address": "0.0.0.0", "port": 80, "process": "traefik"},
			map[string]any{"protocol": "udp", "address": "0.0.0.0", "port": 51820, "process": ""},
			map[string]any{"protocol": "tcp", "address": "0.0.0.0", "port": 5432, "process": "postgres"},
		}},
		"firewall": map[string]any{"installed": true, "active": true, "defaultIncoming": "deny", "allow": []any{
			rule("22", "tcp"), rule("80,443", "tcp"), rule("51820", "udp")}},
		"logins": map[string]any{"accepted": []any{map[string]any{
			"at": at.Add(-time.Hour).UTC().Format(time.RFC3339), "user": "root", "method": "publickey", "from": "203.0.113.77"}},
			"failed": 318, "failedTop": []any{map[string]any{"from": "203.0.113.77", "count": 120}}, "linesRead": 2210},
	}
}

func TestGetServerSecurity(t *testing.T) {
	e := newTestEnv(t, "")
	withCluster(t, e)
	j := addServer(t, e, `{"name": "fsn-sec"}`)
	root := t.TempDir()
	var stderr bytes.Buffer
	agent := &nodeagent.Agent{
		Root: root, Runner: &fakeHost{hostname: "fsn-sec.example.com"}, HTTP: nodeagent.NewHTTPClient(false),
		Version: "0.0.1-sec", NomadAddr: localNomad(t).URL, Stderr: &stderr,
	}
	ctx := context.Background()
	if err := agent.Join(ctx, nodeagent.JoinOptions{URL: e.RawURL, Token: j.Token, Address: "203.0.113.9"}); err != nil {
		t.Fatal(err)
	}
	env, _ := os.ReadFile(filepath.Join(root, "etc/caravana-node/node.env"))
	auth := "Bearer " + regexp.MustCompile(`cvnd_[A-Za-z0-9_-]{43}`).FindString(string(env))

	sync := func(block any) int {
		report := map[string]any{
			"agent": "0.0.1", "nomad": "2.0.7", "docker": "27.5.1", "dockerRunning": true, "diskFreeMb": 1, "diskTotalMb": 2,
			"memoryMb": 3, "kernel": "6", "role": "client", "nomadLeader": true, "serverRunning": false, "reach": []any{},
		}
		if block != nil {
			report["security"] = block
		}
		b, _ := json.Marshal(report)
		if m, ok := block.(map[string]any); ok && m["logins"] != nil {
			checkSchema(t, loadContract(t), b, "NodeReport") // what an agent sends is what the contract says
		}
		status, _, _ := callWith(t, auth, http.MethodPost, e.RawURL+"/v1/node/sync", "application/json", string(b))
		return status
	}

	t.Run("an agent that sends no block: agent_too_old, no section, no ports", func(t *testing.T) {
		if status := sync(nil); status != http.StatusOK {
			t.Fatalf("sync = %d", status)
		}
		v, raw := getSecurity(t, e, "fsn-sec")
		if v.Reason != "agent_too_old" || !v.Managed || v.SSH != nil || v.Fail2ban != nil || v.Firewall != nil || v.Logins != nil || v.ReadAt != nil || v.LastReport == nil {
			t.Errorf("answer = %s", raw)
		}
		if !strings.Contains(string(raw), `"ports":[]`) || !strings.Contains(string(raw), `"ssh":null`) {
			t.Errorf("ports must be [] and the sections null: %s", raw)
		}
	})

	t.Run("a node Caravana doesn't manage has no agent", func(t *testing.T) {
		e.Nomad.AddNode("node-lab", "lab", "ready", "")
		v, _ := getSecurity(t, e, "lab")
		if v.Reason != "no_agent" || v.Managed || v.SSH != nil {
			t.Errorf("answer = %+v", v)
		}
	})

	t.Run("a block: the facts as the console reads them", func(t *testing.T) {
		if status := sync(securityBlock(time.Now())); status != http.StatusOK {
			t.Fatalf("sync = %d", status)
		}
		v, raw := getSecurity(t, e, "fsn-sec")
		if v.Reason != "" || v.Stale || v.ReadAt == nil || v.SSH == nil || !v.SSH.Known || v.SSH.PasswordLogin || v.SSH.RootLogin != "keys_only" ||
			!v.SSH.KeyLogin || v.SSH.MaxAuthTries != 6 || len(v.SSH.Ports) != 1 {
			t.Fatalf("answer = %s", raw)
		}
		if v.Fail2ban == nil || v.Fail2ban.State != "running" || len(v.Fail2ban.Jails) != 1 || v.Fail2ban.Jails[0].BannedMore != 60 {
			t.Errorf("fail2ban = %+v (61 banned, 1 listed: 60 more)", v.Fail2ban)
		}
		if v.Firewall == nil || v.Firewall.State != "active" {
			t.Errorf("firewall = %+v", v.Firewall)
		}
		if v.Logins == nil || v.Logins.Failed != 318 || len(v.Logins.Accepted) != 1 || v.Logins.FailedTop[0].Count != 120 {
			t.Errorf("logins = %+v", v.Logins)
		}
		type row struct {
			kind, firewall string
			open, needsYou bool
		}
		got := map[string]row{}
		var order []string
		for _, p := range v.Ports {
			k := p.Protocol + "/" + strconv.Itoa(p.Port)
			got[k] = row{p.Kind, p.Firewall, p.Open, p.NeedsYou}
			order = append(order, k)
		}
		want := map[string]row{
			"tcp/22":    {"ssh", "allowed", true, false},
			"tcp/80":    {"traefik", "allowed", true, false},
			"udp/51820": {"wireguard", "allowed", true, false},
			"tcp/5432":  {"other", "blocked", false, false},
		}
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%s = %+v, want %+v", k, got[k], w)
			}
		}
		if len(got) != len(want) {
			t.Errorf("ports = %v", order)
		}
		if v.Ports[0].Port != 22 || len(v.Ports[0].Addresses) != 2 || v.Ports[0].Addresses[0] != "0.0.0.0" || v.Ports[0].Addresses[1] != "::" {
			t.Errorf("ssh row = %+v: one row for 0.0.0.0 and ::", v.Ports[0])
		}
	})

	t.Run("a rule list the agent cut: a port no kept rule covers is unknown, and not open", func(t *testing.T) {
		block := securityBlock(time.Now())
		block["firewall"].(map[string]any)["truncated"] = true
		if status := sync(block); status != http.StatusOK {
			t.Fatalf("sync = %d", status)
		}
		v, raw := getSecurity(t, e, "fsn-sec")
		if v.Firewall == nil || !v.Firewall.Truncated {
			t.Fatalf("firewall.truncated isn't true: %s", raw)
		}
		for _, p := range v.Ports {
			switch p.Port {
			case 5432:
				if p.Firewall != "unknown" || p.Open || p.NeedsYou {
					t.Errorf("5432 = %+v, want unknown, not open", p)
				}
			case 22:
				if p.Firewall != "allowed" || !p.Open {
					t.Errorf("22 = %+v, want allowed by its kept rule", p)
				}
			}
		}
	})

	t.Run("a sockets list the agent cut says so", func(t *testing.T) {
		block := securityBlock(time.Now())
		block["sockets"].(map[string]any)["truncated"] = true
		if status := sync(block); status != http.StatusOK {
			t.Fatalf("sync = %d", status)
		}
		if v, raw := getSecurity(t, e, "fsn-sec"); !v.PortsTruncated {
			t.Fatalf("portsTruncated isn't true: %s", raw)
		}
	})

	t.Run("the firewall off: a database is open and needs the owner, and the needs-you list says so", func(t *testing.T) {
		block := securityBlock(time.Now())
		block["firewall"] = map[string]any{"installed": true, "active": false, "defaultIncoming": "deny", "allow": []any{}}
		ssh := block["ssh"].(map[string]any)
		ssh["passwordAuthentication"] = "yes"
		if status := sync(block); status != http.StatusOK {
			t.Fatalf("sync = %d", status)
		}
		v, _ := getSecurity(t, e, "fsn-sec")
		if !v.SSH.PasswordLogin || v.Firewall.State != "inactive" || v.Ports[0].Port != 5432 || !v.Ports[0].NeedsYou || v.Ports[0].Firewall != "no_firewall" {
			t.Errorf("answer = %+v", v)
		}
		att := getJSON(t, e, "/v1/attention", "Attention")
		var kinds []string
		for _, it := range att["items"].([]any) {
			m := it.(map[string]any)
			if k := m["kind"].(string); strings.HasPrefix(k, "server_ssh") || k == "server_port_open" {
				kinds = append(kinds, k+"|"+m["server"].(string)+"|"+m["level"].(string))
				if d, _ := m["detail"].(string); strings.Contains(d, "203.0.113.77") {
					t.Errorf("an address in %s's detail: %q", k, d)
				}
			}
		}
		if len(kinds) != 2 || kinds[0] != "server_ssh_password_login|fsn-sec|warning" && kinds[1] != "server_ssh_password_login|fsn-sec|warning" {
			t.Errorf("security items = %v", kinds)
		}
	})

	t.Run("a block the console can't use never fails the sync, and the last good one stays", func(t *testing.T) {
		bad := securityBlock(time.Now())
		bad["sockets"].(map[string]any)["list"] = []any{map[string]any{"protocol": "tcp", "address": "nowhere", "port": 22, "process": "sshd"}}
		if status := sync(bad); status != http.StatusOK {
			t.Fatalf("a bad block failed the sync: %d", status)
		}
		for _, b := range []any{map[string]any{"readAt": 7}, []any{1, 2}} {
			if status := sync(b); status != http.StatusOK {
				t.Errorf("a block of the wrong shape failed the sync: %d", status)
			}
		}
		if v, _ := getSecurity(t, e, "fsn-sec"); v.Reason != "" || v.SSH == nil {
			t.Errorf("after bad blocks: %+v", v)
		}
	})

	t.Run("an unknown server is 404", func(t *testing.T) {
		status, hdr, raw := call(t, http.MethodGet, e.URL+"/v1/servers/nobody/security", "", "")
		wantError(t, "security of nobody", status, raw, http.StatusNotFound, codeServerNotFound, "")
		if hdr.Get("Cache-Control") != "no-store" {
			t.Errorf("an error is cached: %q", hdr.Get("Cache-Control"))
		}
	})

	t.Run("a member and a deploy token are refused", func(t *testing.T) {
		_, member := memberOf(t, e, "dee@example.com", nil)
		status, _, raw := callWith(t, "Bearer "+member, http.MethodGet, e.RawURL+"/v1/servers/fsn-sec/security", "", "")
		wantError(t, "a member", status, raw, http.StatusForbidden, codeNotAllowed, "")
		if strings.Contains(string(raw), "203.0.113.77") {
			t.Errorf("the refusal holds an address: %s", raw)
		}
		scoped := scopedToken(t, e, "default", "")
		status, _, raw = callWith(t, scoped, http.MethodGet, e.RawURL+"/v1/servers/fsn-sec/security", "", "")
		wantError(t, "a deploy token", status, raw, http.StatusForbidden, codeTokenScope, "")
	})

	t.Run("no address is in the server's stored report", func(t *testing.T) {
		row, err := e.Store.ServerByName(ctx, "fsn-sec")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(row.Report, "203.0.113.77") || strings.Contains(row.Report, "postgres") {
			t.Errorf("the stored report holds the security block: %s", row.Report)
		}
	})
}

// The real agent's own report, built by its own code on a host with none of the programs (no sshd, no
// Fail2ban, no ufw, no /proc), is a block the console accepts: the console and the agent agree on the shape,
// and every part that couldn't be read says so on its own.
func TestRealAgentSecurityBlockIsAccepted(t *testing.T) {
	e := newTestEnv(t, "")
	withCluster(t, e)
	agent, _, _ := spaceAgent(t, e, "fsn-real")
	if err := agent.Sync(context.Background(), nodeagent.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	v, raw := getSecurity(t, e, "fsn-real")
	if v.Reason != "" || v.ReadAt == nil || v.SSH == nil || v.Fail2ban == nil || v.Firewall == nil || v.Logins == nil {
		t.Fatalf("the real agent's block wasn't taken: %s", raw)
	}
	if v.SSH.Known || v.Fail2ban.State != "not_installed" || v.Firewall.State != "not_installed" {
		t.Errorf("a host with none of the programs: ssh known %v, fail2ban %q, firewall %q", v.SSH.Known, v.Fail2ban.State, v.Firewall.State)
	}
}

// What the real agent builds is what the contract says: its report with the block validates against
// NodeReport (the same check as for the io block).
func TestAgentSecurityBlockMatchesTheContract(t *testing.T) {
	r := nodeagent.Report{Agent: "0.0.1", Nomad: "2.0.7", Docker: "27.5.1", DockerRunning: true, DiskFreeMB: 1, DiskTotalMB: 2, MemoryMB: 3,
		Kernel: "6", Role: "client", Reach: []nodeagent.Reach{},
		Security: &nodeagent.SecurityReport{
			ReadAt:   time.Now().UTC().Format(time.RFC3339),
			SSH:      nodeagent.SSHSecurity{Installed: true, Ports: []int{22}, PasswordAuthentication: "no", KbdInteractiveAuthentication: "no", UsePam: "yes", PubkeyAuthentication: "yes", PermitRootLogin: "prohibit-password", MaxAuthTries: 6},
			Fail2ban: nodeagent.Fail2banSecurity{Installed: true, Running: true, Jails: []nodeagent.Fail2banJail{{Name: "sshd", Banned: []string{"203.0.113.7"}}}},
			Sockets: nodeagent.SocketsSecurity{Interface: "eth0", Addresses: []string{"192.168.5.15"}, Truncated: true,
				List: []nodeagent.ListeningSocket{{Protocol: "tcp", Address: "0.0.0.0", Port: 22, Process: "sshd"}}},
			Firewall: nodeagent.FirewallSecurity{Installed: true, Active: true, DefaultIncoming: "deny", Error: "x", Truncated: true,
				Allow: []nodeagent.FirewallRule{{Ports: "22", Protocol: "tcp", From: "Anywhere"}, {Interface: "caravana-mesh", From: "Anywhere", V6: true}}},
			Logins: nodeagent.LoginsSecurity{Error: "x", Truncated: true, Failed: 3, LinesRead: 9,
				Accepted:  []nodeagent.AcceptedLogin{{At: "2026-12-12T15:02:11Z", User: "root", Method: "publickey", From: "198.51.100.4"}},
				FailedTop: []nodeagent.FailedSource{{From: "203.0.113.7", Count: 3}}},
		}}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	checkSchema(t, loadContract(t), b, "NodeReport")
	// An empty block (nothing readable) validates too.
	r.Security = &nodeagent.SecurityReport{ReadAt: time.Now().UTC().Format(time.RFC3339),
		SSH: nodeagent.SSHSecurity{Ports: []int{}}, Fail2ban: nodeagent.Fail2banSecurity{Jails: []nodeagent.Fail2banJail{}},
		Sockets:  nodeagent.SocketsSecurity{Addresses: []string{}, List: []nodeagent.ListeningSocket{}},
		Firewall: nodeagent.FirewallSecurity{Allow: []nodeagent.FirewallRule{}},
		Logins:   nodeagent.LoginsSecurity{Accepted: []nodeagent.AcceptedLogin{}, FailedTop: []nodeagent.FailedSource{}}}
	b, _ = json.Marshal(r)
	checkSchema(t, loadContract(t), b, "NodeReport")
}
