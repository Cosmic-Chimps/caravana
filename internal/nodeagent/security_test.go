package nodeagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The security read (feature 069). The fixtures are what the programs and /proc printed on throwaway VMs of
// each supported system (testdata/security/<system>/): Debian 12 and 13, Ubuntu 24.04 and 26.04. The
// Ubuntu 26.04 one is the lab VM, which also runs Traefik and Nomad, so it has no ufw rules, Fail2ban or
// process list; its names and fingerprints are replaced.

// securityNow is after the newest line of every journal fixture and within a day of its failures.
var securityNow = time.Unix(1797094000, 0).UTC()

var securitySystems = []string{"debian-12", "debian-13", "ubuntu-24.04", "ubuntu-26.04", "ubuntu-26.04-lab"}

func securityFixture(t *testing.T, system, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "security", system, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// sockets reads the four /proc/net fixtures of a system and keeps the public ones, as the agent does.
func fixtureSockets(t *testing.T, system string, ifaceAddrs []netip.Addr) []procSocket {
	t.Helper()
	var all []procSocket
	for _, f := range []string{"tcp", "tcp6", "udp", "udp6"} {
		protocol := strings.TrimSuffix(strings.TrimSuffix(f, "6"), "")
		all = append(all, parseProcNet(securityFixture(t, system, "proc-net-"+f), protocol)...)
	}
	public, truncated := publicSockets(all, ifaceAddrs)
	if truncated {
		t.Fatalf("%s: the public sockets were cut", system)
	}
	return public
}

func socketLines(socks []procSocket) []string {
	var out []string
	for _, s := range socks {
		out = append(out, fmt.Sprintf("%s %s %d", s.Protocol, s.Addr, s.Port))
	}
	return out
}

// TestSecurityFixtures runs every parser on the output of every supported system. What each expects is what
// the same VM said at the time (`ss -tulpn`, `ufw status verbose`, the journal), read by hand.
func TestSecurityFixtures(t *testing.T) {
	lan := []netip.Addr{mustAddr("192.168.5.15")}
	type expect struct {
		rootLogin string
		sockets   []string // the public sockets, by port, as "protocol address port"
		ufwRules  int      // 0 for a firewall that is inactive
		accepted  int
		acceptor  string // the user the accepted logins are of
		from      string // where they came from
		failed    int
		failedTop []FailedSource
	}
	bare := func(rootLogin string, extra []string, accepted int, user, from string) expect {
		sockets := append([]string{"tcp 0.0.0.0 22", "tcp :: 22", "udp 192.168.5.15 68", "udp 0.0.0.0 5353", "udp :: 5353"}, extra...)
		return expect{rootLogin: rootLogin, sockets: sockets, ufwRules: 13, accepted: accepted, acceptor: user, from: from,
			failed: 6, failedTop: []FailedSource{{From: "192.168.5.15", Count: 6}}}
	}
	want := map[string]expect{
		// Debian also listens for LLMNR (5355) and the python listener the capture put on 5432.
		"debian-12": bare("without-password", []string{"tcp 0.0.0.0 5355", "tcp :: 5355", "udp 0.0.0.0 5355", "udp :: 5355", "tcp 0.0.0.0 5432"}, 3, "debian", "192.168.5.2"),
		"debian-13": bare("without-password", []string{"tcp 0.0.0.0 5355", "tcp :: 5355", "udp 0.0.0.0 5355", "udp :: 5355", "tcp 0.0.0.0 5432"}, 4, "debian", "unknown"),
		// Ubuntu 24.04: no LLMNR.
		"ubuntu-24.04": bare("without-password", []string{"tcp 0.0.0.0 5432"}, 3, "ubuntu", "192.168.5.2"),
		// Ubuntu 26.04 (OpenSSH 10.2): chrony listens on loopback only; sshd-session and sshd-auth log the logins.
		"ubuntu-26.04": bare("prohibit-password", []string{"tcp 0.0.0.0 5432"}, 4, "ubuntu", "unknown"),
		// The lab: Traefik on :80 and :443 and its own :8081, Nomad on :4646-4648, bound to the dual-stack wildcard.
		"ubuntu-26.04-lab": {
			rootLogin: "prohibit-password",
			sockets: []string{"tcp 0.0.0.0 22", "tcp :: 22", "udp 192.168.5.15 68", "tcp :: 80", "tcp :: 443", "tcp :: 4646", "tcp :: 4647",
				"tcp :: 4648", "udp :: 4648", "udp 0.0.0.0 5353", "udp :: 5353", "tcp :: 8081"},
			accepted: 6, acceptor: "ubuntu", from: "unknown", failed: 3,
			failedTop: []FailedSource{{From: "192.168.5.15", Count: 2}, {From: "unknown", Count: 1}},
		},
	}
	for _, system := range securitySystems {
		t.Run(system, func(t *testing.T) {
			w := want[system]

			ssh, err := parseSshdT(securityFixture(t, system, "sshd-T.txt"))
			if err != nil {
				t.Fatal(err)
			}
			wantSSH := SSHSecurity{Ports: []int{22}, PasswordAuthentication: "no", KbdInteractiveAuthentication: "no", UsePam: "yes",
				PubkeyAuthentication: "yes", PermitRootLogin: w.rootLogin, MaxAuthTries: 6}
			if !reflect.DeepEqual(ssh, wantSSH) {
				t.Errorf("sshd = %+v, want %+v", ssh, wantSSH)
			}

			if got := socketLines(fixtureSockets(t, system, lan)); !reflect.DeepEqual(got, w.sockets) {
				t.Errorf("sockets = %q\nwant      %q", got, w.sockets)
			}

			fw, err := parseUfwVerbose(securityFixture(t, system, "ufw-status-verbose.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if fw.Active != (w.ufwRules > 0) || len(fw.Allow) != w.ufwRules {
				t.Errorf("firewall active %v with %d rules, want %d rules", fw.Active, len(fw.Allow), w.ufwRules)
			}

			logins := parseJournalLogins([]byte(securityFixture(t, system, "journal-sshd.json")), securityNow)
			if len(logins.Accepted) != w.accepted || logins.Failed != w.failed || !reflect.DeepEqual(logins.FailedTop, w.failedTop) {
				t.Errorf("logins = %+v", logins)
			}
			for _, l := range logins.Accepted {
				if l.User != w.acceptor || l.From != w.from || l.Method != "publickey" {
					t.Errorf("accepted login = %+v, want %s from %s by publickey", l, w.acceptor, w.from)
				}
			}
			for i := 1; i < len(logins.Accepted); i++ {
				if logins.Accepted[i].At > logins.Accepted[i-1].At {
					t.Errorf("accepted logins aren't newest first: %v", logins.Accepted)
				}
			}
			if logins.Truncated || logins.LinesRead == 0 {
				t.Errorf("lines read %d, truncated %v", logins.LinesRead, logins.Truncated)
			}
		})
	}

	t.Run("password login is read as it is", func(t *testing.T) {
		ssh, err := parseSshdT(securityFixture(t, "debian-12", "sshd-T-password.txt"))
		if err != nil || ssh.PasswordAuthentication != "yes" || ssh.KbdInteractiveAuthentication != "no" {
			t.Errorf("sshd = %+v, %v", ssh, err)
		}
	})

	for _, system := range []string{"debian-12", "debian-13", "ubuntu-24.04", "ubuntu-26.04"} {
		t.Run(system+" fail2ban", func(t *testing.T) {
			if !parseFail2banPing(securityFixture(t, system, "fail2ban-ping.txt")) {
				t.Error("pong isn't running")
			}
			if parseFail2banPing(securityFixture(t, system, "fail2ban-ping-stopped.txt")) {
				t.Error("a stopped Fail2ban is running")
			}
			jails, err := parseFail2banStatus(securityFixture(t, system, "fail2ban-status.txt"))
			if err != nil || !reflect.DeepEqual(jails, []string{"sshd"}) {
				t.Errorf("jails = %v, %v", jails, err)
			}
			j, err := parseFail2banJail("sshd", securityFixture(t, system, "fail2ban-status-sshd.txt"))
			if want := (Fail2banJail{Name: "sshd", Banned: []string{}}); err != nil || !reflect.DeepEqual(j, want) {
				t.Errorf("jail with no bans = %+v, %v", j, err)
			}
			j, err = parseFail2banJail("sshd", securityFixture(t, system, "fail2ban-status-sshd-banned.txt"))
			want := Fail2banJail{Name: "sshd", CurrentlyBanned: 3, TotalBanned: 3, Banned: []string{"203.0.113.7", "198.51.100.9", "2001:db8::1"}}
			if err != nil || !reflect.DeepEqual(j, want) {
				t.Errorf("jail with bans = %+v, %v", j, err)
			}
		})
	}
}

func TestParseSshdT(t *testing.T) {
	for name, tc := range map[string]struct {
		in      string
		want    SSHSecurity
		wantErr bool
	}{
		"several ports, a repeated one once": {
			in: "port 22\nport 2222\nport 22\npasswordauthentication yes\nmaxauthtries 3\npermitrootlogin yes\nkbdinteractiveauthentication yes\nusepam no\npubkeyauthentication no\n",
			want: SSHSecurity{Ports: []int{22, 2222}, PasswordAuthentication: "yes", KbdInteractiveAuthentication: "yes", UsePam: "no",
				PubkeyAuthentication: "no", PermitRootLogin: "yes", MaxAuthTries: 3},
		},
		"the first of a repeated keyword wins": {
			in:   "passwordauthentication no\npasswordauthentication yes\n",
			want: SSHSecurity{Ports: []int{}, PasswordAuthentication: "no"},
		},
		"ports out of range or not numbers are left out": {
			in:   "port 0\nport 70000\nport x\nport 22\nusepam yes\n",
			want: SSHSecurity{Ports: []int{22}, UsePam: "yes"},
		},
		"a bad maxauthtries is left unset": {
			in:   "maxauthtries many\nusepam yes\n",
			want: SSHSecurity{Ports: []int{}, UsePam: "yes"},
		},
		"windows line ends and blank lines": {
			in:   "\r\nusepam yes\r\n\r\n",
			want: SSHSecurity{Ports: []int{}, UsePam: "yes"},
		},
		"not sshd's answer":     {in: "sshd: command not found\n", wantErr: true},
		"only ports":            {in: "port 22\n", wantErr: true},
		"empty":                 {in: "", wantErr: true},
		"a key with no value":   {in: "passwordauthentication\n", want: SSHSecurity{Ports: []int{}}, wantErr: false},
		"a long value is cut":   {in: "permitrootlogin " + strings.Repeat("x", 100) + "\n", want: SSHSecurity{Ports: []int{}, PermitRootLogin: strings.Repeat("x", 32)}},
		"sixteen ports at most": {in: portLines(20) + "usepam yes\n", want: SSHSecurity{Ports: seq(1000, 16), UsePam: "yes"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseSshdT(tc.in)
			if name == "a key with no value" {
				// Found counts the keyword even without a value: the console decides what an empty word means.
				if err != nil || got.PasswordAuthentication != "" {
					t.Fatalf("got %+v, %v", got, err)
				}
				return
			}
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parsed %+v", got)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v\nwant %+v", got, err, tc.want)
			}
		})
	}
}

func portLines(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "port %d\n", 1000+i)
	}
	return b.String()
}

func seq(start, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = start + i
	}
	return out
}

func TestParseFail2ban(t *testing.T) {
	t.Run("ping", func(t *testing.T) {
		for in, want := range map[string]bool{
			"Server replied: pong\n": true,
			"":                       false,
			"ERROR   Failed to access socket path: /var/run/fail2ban/fail2ban.sock. Is fail2ban running?": false,
		} {
			if got := parseFail2banPing(in); got != want {
				t.Errorf("parseFail2banPing(%q) = %v", in, got)
			}
		}
	})

	t.Run("status", func(t *testing.T) {
		manyNames := make([]string, 20)
		for i := range manyNames {
			manyNames[i] = "jail" + strconv.Itoa(i)
		}
		for name, tc := range map[string]struct {
			in      string
			want    []string
			wantErr bool
		}{
			"several, joined by commas": {in: "Status\n|- Number of jail:\t2\n`- Jail list:\tsshd, nginx-http-auth\n", want: []string{"sshd", "nginx-http-auth"}},
			"none":                      {in: "Status\n|- Number of jail:\t0\n`- Jail list:\t\n", want: []string{}},
			"a name that isn't a jail's is never an argument": {
				in: "`- Jail list:\tsshd, --help, a b/c, " + strings.Repeat("x", 65) + ", ok@1.2_3\n", want: []string{"sshd", "a", "ok@1.2_3"},
			},
			"a repeated name once": {in: "`- Jail list:\tsshd, sshd\n", want: []string{"sshd"}},
			"sixteen at most":      {in: "`- Jail list:\t" + strings.Join(manyNames, ", ") + "\n", want: manyNames[:16]},
			"no jail list":         {in: "Status\n", wantErr: true},
			"empty":                {in: "", wantErr: true},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := parseFail2banStatus(tc.in)
				if tc.wantErr != (err != nil) || (!tc.wantErr && !reflect.DeepEqual(got, tc.want)) {
					t.Fatalf("got %v, %v; want %v (error %v)", got, err, tc.want, tc.wantErr)
				}
			})
		}
	})

	t.Run("jail", func(t *testing.T) {
		jail := func(failed, total, banned, totalBanned, list string) string {
			return "Status for the jail: sshd\n|- Filter\n|  |- Currently failed:\t" + failed + "\n|  |- Total failed:\t" + total +
				"\n|  `- Journal matches:\t_SYSTEMD_UNIT=sshd.service + _COMM=sshd\n`- Actions\n   |- Currently banned:\t" + banned +
				"\n   |- Total banned:\t" + totalBanned + "\n   `- Banned IP list:\t" + list + "\n"
		}
		var sixty []string
		for i := 0; i < 60; i++ {
			sixty = append(sixty, fmt.Sprintf("203.0.113.%d", i))
		}
		for name, tc := range map[string]struct {
			in      string
			want    Fail2banJail
			wantErr bool
		}{
			"counters": {in: jail("2", "41", "1", "3", "203.0.113.7"),
				want: Fail2banJail{Name: "sshd", CurrentlyFailed: 2, TotalFailed: 41, CurrentlyBanned: 1, TotalBanned: 3, Banned: []string{"203.0.113.7"}}},
			"sixty bans, fifty named": {in: jail("0", "0", "60", "60", strings.Join(sixty, " ")),
				want: Fail2banJail{Name: "sshd", CurrentlyBanned: 60, TotalBanned: 60, Banned: sixty[:50]}},
			"addresses, a prefix and text that isn't one": {in: jail("0", "0", "4", "4", "2001:DB8::1 10.0.0.0/8 not-an-ip 1.2.3.4"),
				want: Fail2banJail{Name: "sshd", CurrentlyBanned: 4, TotalBanned: 4, Banned: []string{"2001:db8::1", "10.0.0.0/8", "1.2.3.4"}}},
			"a zone is dropped": {in: jail("0", "0", "1", "1", "fe80::1%eth0"),
				want: Fail2banJail{Name: "sshd", CurrentlyBanned: 1, TotalBanned: 1, Banned: []string{"fe80::1"}}},
			"spaces instead of tabs": {in: strings.ReplaceAll(jail("1", "2", "0", "0", ""), "\t", " "),
				want: Fail2banJail{Name: "sshd", CurrentlyFailed: 1, TotalFailed: 2, Banned: []string{}}},
			"a counter that isn't a number": {in: jail("x", "0", "0", "0", ""), wantErr: true},
			"a negative counter":            {in: jail("-1", "0", "0", "0", ""), wantErr: true},
			"a counter too big":             {in: jail("1099511627777", "0", "0", "0", ""), wantErr: true},
			"a counter missing":             {in: "Status for the jail: sshd\n|- Filter\n|  |- Currently failed:\t0\n", wantErr: true},
			"empty":                         {in: "", wantErr: true},
		} {
			t.Run(name, func(t *testing.T) {
				got, err := parseFail2banJail("sshd", tc.in)
				if tc.wantErr != (err != nil) || (!tc.wantErr && !reflect.DeepEqual(got, tc.want)) {
					t.Fatalf("got %+v, %v\nwant %+v (error %v)", got, err, tc.want, tc.wantErr)
				}
			})
		}
	})
}

func TestParseProcNet(t *testing.T) {
	const tcpHeader = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	const tcp6Header = "  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	for name, tc := range map[string]struct {
		in       string
		protocol string
		want     []procSocket
	}{
		"ipv4 listening, in the kernel's byte order": {
			in:       tcpHeader + "   2: 0F05A8C0:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 15799 1 0000000000000000 100 0 0 10 0\n",
			protocol: "tcp",
			want:     []procSocket{{Protocol: "tcp", Addr: mustAddr("192.168.5.15"), Port: 22, Inode: 15799}},
		},
		"the wildcard and loopback": {
			in: tcpHeader + "   0: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0\n" +
				"   1: 0100007F:0035 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1 0\n",
			protocol: "tcp",
			want: []procSocket{{Protocol: "tcp", Addr: mustAddr("0.0.0.0"), Port: 8080, Inode: 1},
				{Protocol: "tcp", Addr: mustAddr("127.0.0.1"), Port: 53, Inode: 2}},
		},
		"connections that aren't listening are skipped": {
			in: tcpHeader + "   4: 0F05A8C0:BC4A 0F05A8C0:1227 01 00000000:00000000 02:00000024 00000000     0        0 456564 2 0\n" +
				"   9: 0F05A8C0:A4E2 0F05A8C0:0016 06 00000000:00000000 03:00001500 00000000     0        0 0 3 0\n",
			protocol: "tcp",
		},
		"ipv6 wildcard": {
			in:       tcp6Header + "   4: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 23659 1 0\n",
			protocol: "tcp",
			want:     []procSocket{{Protocol: "tcp", Addr: mustAddr("::"), Port: 443, Inode: 23659}},
		},
		"ipv6 loopback and a global address": {
			in: tcp6Header + "   0: 00000000000000000000000001000000:0143 00000000000000000000000000000000:0000 0A 0 0 0 0 0 7 1 0\n" +
				"   1: 000080FE000000007772E6FF1DB5F9B0:0016 00000000000000000000000000000000:0000 0A 0 0 0 0 0 8 1 0\n",
			protocol: "tcp",
			want: []procSocket{{Protocol: "tcp", Addr: mustAddr("::1"), Port: 323, Inode: 7},
				{Protocol: "tcp", Addr: mustAddr("fe80::ffe6:7277:b0f9:b51d"), Port: 22, Inode: 8}},
		},
		"ipv4-mapped ipv6 is the ipv4 address": {
			in:       tcp6Header + "   8: 0000000000000000FFFF00000F05A8C0:1227 00000000000000000000000000000000:0000 0A 0 0 0 0 0 456568 1 0\n",
			protocol: "tcp",
			want:     []procSocket{{Protocol: "tcp", Addr: mustAddr("192.168.5.15"), Port: 0x1227, Inode: 456568}},
		},
		"udp bound, state 07": {
			in: "   sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n" +
				"  100: 00000000:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000   989        0 204285 2 0000000000000000 0\n" +
				" 881: 0100007F:8BF6 0100007F:14E9 01 00000000:00000000 00:00000000 00000000     0        0 461904 2 0000000000000000 0\n",
			protocol: "udp",
			want:     []procSocket{{Protocol: "udp", Addr: mustAddr("0.0.0.0"), Port: 5353, Inode: 204285}},
		},
		"a udp socket with no port": {
			in:       "  100: 00000000:0000 00000000:0000 07 00000000:00000000 00:00000000 00000000   989        0 5 2 0\n",
			protocol: "udp",
		},
		"a kernel socket has inode 0": {
			in:       "  100: 00000000:CA6C 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 0 2 0\n",
			protocol: "udp",
			want:     []procSocket{{Protocol: "udp", Addr: mustAddr("0.0.0.0"), Port: 0xCA6C, Inode: 0}},
		},
		"garbage": {
			in:       "hello\n\n0: zz:zz 00000000:0000 0A 0 0 0 0 0 0 1 1\n1: 0F05A8C0:0016 00000000:0000 0A 0 0 0 0 0 x 1\n2: 0F05A8C0:0016 00000000:0000 0A\n3: 0F05A8:0016 00000000:0000 0A 0 0 0 0 0 0 1 1\n",
			protocol: "tcp",
		},
		"empty": {in: "", protocol: "tcp"},
	} {
		t.Run(name, func(t *testing.T) {
			got := parseProcNet(tc.in, tc.protocol)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func TestParseIPAddrShow(t *testing.T) {
	const out = `1: lo    inet 127.0.0.1/8 scope host lo\       valid_lft forever preferred_lft forever
1: lo    inet6 ::1/128 scope host noprefixroute \       valid_lft forever preferred_lft forever
2: eth0    inet 192.168.5.15/24 metric 200 brd 192.168.5.255 scope global dynamic eth0\       valid_lft 3548sec preferred_lft 3548sec
2: eth0    inet 198.51.100.4/32 scope global secondary eth0\       valid_lft forever preferred_lft forever
2: eth0    inet6 2001:db8::5/64 scope global dynamic \       valid_lft 86000sec preferred_lft 14000sec
2: eth0    inet6 fe80::5055:55ff:fe85:a440/64 scope link \       valid_lft forever preferred_lft forever
3: eth1    inet 10.1.1.1/24 scope global eth1\       valid_lft forever preferred_lft forever
`
	got := parseIPAddrShow(out, "eth0")
	want := []netip.Addr{mustAddr("192.168.5.15"), mustAddr("198.51.100.4"), mustAddr("2001:db8::5"), mustAddr("fe80::5055:55ff:fe85:a440")}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("eth0 = %v, want %v", got, want)
	}
	if got := parseIPAddrShow(out, "eth9"); len(got) != 0 {
		t.Errorf("another interface = %v", got)
	}
	if got := parseIPAddrShow("2: eth0    inet nonsense/24 scope global\n2: eth0 inet\n\n", "eth0"); len(got) != 0 {
		t.Errorf("garbage = %v", got)
	}
	var many strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&many, "2: eth0    inet 10.0.0.%d/32 scope global eth0\\\n", i)
	}
	if got := parseIPAddrShow(many.String(), "eth0"); len(got) != maxInterfaceAddrs {
		t.Errorf("%d addresses, want %d at most", len(got), maxInterfaceAddrs)
	}
}

func TestPublicSockets(t *testing.T) {
	iface := []netip.Addr{mustAddr("192.168.5.15"), mustAddr("fe80::1")}
	sock := func(protocol, addr string, port int) procSocket {
		return procSocket{Protocol: protocol, Addr: mustAddr(addr), Port: port, Inode: uint64(port)}
	}
	all := []procSocket{
		sock("tcp", "127.0.0.1", 5432),    // loopback
		sock("tcp", "10.98.0.1", 4646),    // the mesh address: not the default route's
		sock("tcp", "172.17.0.1", 80),     // Docker's bridge
		sock("udp", "192.168.5.15", 68),   // the DHCP client, on the interface's address
		sock("tcp", "::", 22),             // wildcard
		sock("tcp", "0.0.0.0", 22),        // wildcard, the same port on the other family
		sock("tcp", "0.0.0.0", 22),        // a duplicate (an old kernel lists a socket twice)
		sock("tcp", "fe80::1", 8080),      // on the interface's link-local address
		sock("udp", "::1", 323),           // loopback
		sock("tcp", "192.168.5.99", 9000), // an address that isn't the interface's
	}
	got, truncated := publicSockets(all, iface)
	want := []string{"tcp 0.0.0.0 22", "tcp :: 22", "udp 192.168.5.15 68", "tcp fe80::1 8080"}
	if lines := socketLines(got); truncated || !reflect.DeepEqual(lines, want) {
		t.Errorf("got %q (truncated %v), want %q", lines, truncated, want)
	}

	t.Run("no interface address keeps only the wildcard", func(t *testing.T) {
		got, _ := publicSockets(all, nil)
		if lines, want := socketLines(got), []string{"tcp 0.0.0.0 22", "tcp :: 22"}; !reflect.DeepEqual(lines, want) {
			t.Errorf("got %q, want %q", lines, want)
		}
	})

	t.Run("sorted by port, then protocol, then address; cut at 64", func(t *testing.T) {
		var many []procSocket
		for p := 100; p > 0; p-- {
			many = append(many, sock("tcp", "0.0.0.0", p))
		}
		many = append(many, sock("udp", "0.0.0.0", 1), sock("tcp", "::", 1))
		got, truncated := publicSockets(many, nil)
		if !truncated || len(got) != maxSockets {
			t.Fatalf("%d sockets, truncated %v", len(got), truncated)
		}
		if lines := socketLines(got[:4]); !reflect.DeepEqual(lines, []string{"tcp 0.0.0.0 1", "tcp :: 1", "udp 0.0.0.0 1", "tcp 0.0.0.0 2"}) {
			t.Errorf("the first four = %q", lines)
		}
	})
}

// fakeProc builds /proc/<pid>/{comm,fd/<n>} under root the way the kernel shows it: each fd is a link
// "socket:[inode]" that points nowhere.
func fakeProc(t *testing.T, root string, procs map[int]struct {
	comm   string
	inodes []uint64
}) {
	t.Helper()
	for pid, p := range procs {
		dir := filepath.Join(root, "proc", strconv.Itoa(pid))
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if p.comm != "" {
			if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(p.comm+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for i, inode := range p.inodes {
			if err := os.Symlink(fmt.Sprintf("socket:[%d]", inode), filepath.Join(dir, "fd", strconv.Itoa(i+3))); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestSocketOwners(t *testing.T) {
	type proc = struct {
		comm   string
		inodes []uint64
	}
	root := t.TempDir()
	fakeProc(t, root, map[int]proc{
		1:   {"systemd", []uint64{100, 101}},                    // socket activation: systemd holds 100 and 101
		50:  {"sshd", []uint64{100}},                            // and sshd holds 100
		60:  {"traefik", []uint64{200, 201}},                    // two sockets of one process
		70:  {"systemd", []uint64{300}},                         // only systemd holds 300
		80:  {"python3", []uint64{400}},                         // held by two non-systemd processes: the lower pid wins
		90:  {"other", []uint64{400}},                           //
		95:  {"", []uint64{500}},                                // no comm to read: not an owner
		110: {"something-with-a-very-long-name", []uint64{600}}, // comm is cut at 15 bytes
	})
	// Things that aren't processes, and a process whose fd folder can't be read.
	for _, d := range []string{"proc/self", "proc/net", "proc/sys"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "proc/120"), 0o755); err != nil { // no fd folder
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "proc/130"), nil, 0o644); err != nil { // a file, not a folder
		t.Fatal(err)
	}
	fakeProc(t, root, map[int]proc{140: {"unrelated", []uint64{999}}})
	// A link that isn't a socket, and one that is malformed.
	if err := os.Symlink("/dev/null", filepath.Join(root, "proc/140/fd/90")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[abc]", filepath.Join(root, "proc/140/fd/91")); err != nil {
		t.Fatal(err)
	}

	a := &Agent{Root: root}
	wanted := map[uint64]bool{100: true, 101: true, 200: true, 201: true, 300: true, 400: true, 500: true, 600: true, 700: true}
	got := a.socketOwners(wanted)
	want := map[uint64]string{100: "sshd", 101: "systemd", 200: "traefik", 201: "traefik", 300: "systemd", 400: "python3", 600: "something-with-"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("owners = %v\nwant     %v", got, want)
	}
	if got := a.socketOwners(nil); len(got) != 0 {
		t.Errorf("owners of nothing = %v", got)
	}
	if got := (&Agent{Root: t.TempDir()}).socketOwners(wanted); len(got) != 0 {
		t.Errorf("owners with no /proc = %v", got)
	}
}

func TestParseUfwVerbose(t *testing.T) {
	const head = "Status: active\nLogging: on (low)\nDefault: deny (incoming), allow (outgoing), disabled (routed)\nNew profiles: skip\n\nTo                         Action      From\n--                         ------      ----\n"
	rules := func(lines ...string) string { return head + strings.Join(lines, "\n") + "\n\n" }
	for name, tc := range map[string]struct {
		in   string
		want FirewallSecurity
	}{
		"inactive": {in: "Status: inactive\n", want: FirewallSecurity{Allow: []FirewallRule{}}},
		"ports, protocols and a range": {
			in: rules("22/tcp                     ALLOW IN    Anywhere", "80,443/tcp                ALLOW IN    Anywhere", "60000:61000/udp           ALLOW IN    Anywhere",
				"8080                       ALLOW IN    Anywhere"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{
				{Ports: "22", Protocol: "tcp", From: "Anywhere"}, {Ports: "80,443", Protocol: "tcp", From: "Anywhere"},
				{Ports: "60000:61000", Protocol: "udp", From: "Anywhere"}, {Ports: "8080", From: "Anywhere"}}},
		},
		"an application profile's name is dropped, its ports are kept": {
			in: rules("22/tcp (OpenSSH)           ALLOW IN    Anywhere", "22/tcp (OpenSSH (v6))      ALLOW IN    Anywhere (v6)"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{
				{Ports: "22", Protocol: "tcp", From: "Anywhere"}, {Ports: "22", Protocol: "tcp", From: "Anywhere", V6: true}}},
		},
		"an interface, with and without ports": {
			in: rules("Anywhere on lo             ALLOW IN    Anywhere", "Anywhere (v6) on caravana-mesh ALLOW IN    Anywhere (v6)", "443/tcp on eth0            ALLOW IN    Anywhere"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{
				{Interface: "lo", From: "Anywhere"}, {Interface: "caravana-mesh", From: "Anywhere", V6: true},
				{Ports: "443", Protocol: "tcp", Interface: "eth0", From: "Anywhere"}}},
		},
		"from an address or a prefix": {
			in: rules("5432/tcp                   ALLOW IN    10.0.0.0/8", "22/tcp                     ALLOW IN    203.0.113.7", "22/tcp (v6)                ALLOW IN    2001:db8::/32"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{
				{Ports: "5432", Protocol: "tcp", From: "10.0.0.0/8"}, {Ports: "22", Protocol: "tcp", From: "203.0.113.7"},
				{Ports: "22", Protocol: "tcp", From: "2001:db8::/32", V6: true}}},
		},
		"a limit rule lets traffic in": {
			in:   rules("22/tcp                     LIMIT IN    Anywhere"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{{Ports: "22", Protocol: "tcp", From: "Anywhere"}}},
		},
		"deny, reject, out and routed rules aren't allowances": {
			in: rules("23/tcp                     DENY IN     Anywhere", "25/tcp                     REJECT IN   Anywhere", "53                         ALLOW OUT   Anywhere (out)",
				"80/tcp                     ALLOW FWD   Anywhere", "22/tcp                     ALLOW IN    Anywhere"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{{Ports: "22", Protocol: "tcp", From: "Anywhere"}}},
		},
		"an allowance the agent can't state is left out and marks the list cut": {
			in:   rules("192.0.2.5 80/tcp            ALLOW IN    Anywhere", "22/tcp                     ALLOW IN    not-an-address", "22/tcp                     ALLOW IN    Anywhere"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Truncated: true, Allow: []FirewallRule{{Ports: "22", Protocol: "tcp", From: "Anywhere"}}},
		},
		"a destination address on a deny rule changes nothing": {
			in:   rules("203.0.113.5 5432/tcp       DENY IN     Anywhere", "22/tcp                     ALLOW IN    Anywhere"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{{Ports: "22", Protocol: "tcp", From: "Anywhere"}}},
		},
		"default allow and reject": {
			in:   strings.Replace(head, "deny (incoming)", "allow (incoming)", 1),
			want: FirewallSecurity{Active: true, DefaultIncoming: "allow", Allow: []FirewallRule{}},
		},
		"a default that isn't one of the three": {
			in:   strings.Replace(head, "deny (incoming)", "disabled (incoming)", 1),
			want: FirewallSecurity{Active: true, Allow: []FirewallRule{}},
		},
		"windows line ends": {
			in:   strings.ReplaceAll(rules("22/tcp                     ALLOW IN    Anywhere"), "\n", "\r\n"),
			want: FirewallSecurity{Active: true, DefaultIncoming: "deny", Allow: []FirewallRule{{Ports: "22", Protocol: "tcp", From: "Anywhere"}}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseUfwVerbose(tc.in)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, %v\nwant %+v", got, err, tc.want)
			}
		})
	}

	t.Run("sixty-four rules at most", func(t *testing.T) {
		var lines []string
		for i := 0; i < 70; i++ {
			lines = append(lines, fmt.Sprintf("%d/tcp                    ALLOW IN    Anywhere", 1000+i))
		}
		got, err := parseUfwVerbose(rules(lines...))
		if err != nil || len(got.Allow) != maxFirewallRules || !got.Truncated || got.Allow[63].Ports != "1063" {
			t.Fatalf("%d rules, truncated %v, %v", len(got.Allow), got.Truncated, err)
		}
	})

	t.Run("not ufw's answer", func(t *testing.T) {
		for _, in := range []string{"", "ERROR: You need to be root to run this script\n", "ufw: command not found"} {
			if got, err := parseUfwVerbose(in); err == nil {
				t.Errorf("parseUfwVerbose(%q) = %+v", in, got)
			}
		}
	})
}

func TestParseSSHMessage(t *testing.T) {
	type want struct {
		kind         loginKind
		addr, user   string
		port         int
		method       string
		notRecognise bool
	}
	for msg, w := range map[string]want{
		"Accepted publickey for ubuntu from 203.0.113.4 port 5022 ssh2: ED25519 SHA256:FINGERPRINT": {kind: loginAccepted, addr: "203.0.113.4", port: 5022, user: "ubuntu", method: "publickey"},
		"Accepted password for root from 2001:db8::1 port 40000 ssh2":                               {kind: loginAccepted, addr: "2001:db8::1", port: 40000, user: "root", method: "password"},
		"Accepted keyboard-interactive/pam for debian from 192.0.2.9 port 1 ssh2":                   {kind: loginAccepted, addr: "192.0.2.9", port: 1, user: "debian", method: "keyboard-interactive/pam"},
		"Accepted publickey for ubuntu from UNKNOWN port 65535 ssh2: ED25519 SHA256:FINGERPRINT":    {kind: loginAccepted, addr: "unknown", port: 65535, user: "ubuntu", method: "publickey"},
		"Accepted publickey for ubuntu from ::ffff:192.0.2.9 port 22 ssh2":                          {kind: loginAccepted, addr: "192.0.2.9", port: 22, user: "ubuntu", method: "publickey"},
		"Invalid user admin from 203.0.113.7 port 53198":                                            {kind: loginFailed, addr: "203.0.113.7", port: 53198},
		"Invalid user admin from UNKNOWN port 65535":                                                {kind: loginFailed, addr: "unknown", port: 65535},
		"Failed password for root from 203.0.113.7 port 53198 ssh2":                                 {kind: loginFailed, addr: "203.0.113.7", port: 53198},
		"Failed password for invalid user admin from 203.0.113.7 port 53198 ssh2":                   {kind: loginFailed, addr: "203.0.113.7", port: 53198},
		"Failed publickey for root from 203.0.113.7 port 53198 ssh2: ED25519 SHA256:FINGERPRINT":    {kind: loginFailed, addr: "203.0.113.7", port: 53198},
		"Connection closed by authenticating user root 203.0.113.7 port 53214 [preauth]":            {kind: loginFailed, addr: "203.0.113.7", port: 53214},
		"Connection closed by invalid user baduser 203.0.113.7 port 53198 [preauth]":                {kind: loginFailed, addr: "203.0.113.7", port: 53198},
		"Disconnected from authenticating user root 203.0.113.7 port 53214 [preauth]":               {kind: loginFailed, addr: "203.0.113.7", port: 53214},
		"Disconnected from invalid user admin 2001:db8::7 port 53198 [preauth]":                     {kind: loginFailed, addr: "2001:db8::7", port: 53198},
		"Invalid user port from 203.0.113.7 port 53198":                                             {kind: loginFailed, addr: "203.0.113.7", port: 53198},
		"Connection closed by 192.168.5.2 port 34570":                                               {notRecognise: true},
		"Connection closed by authenticating user root 203.0.113.7 port 53214":                      {notRecognise: true}, // no [preauth]: a closed session
		"Disconnected from user ubuntu 203.0.113.7 port 49174":                                      {notRecognise: true},
		"Received disconnect from 203.0.113.7 port 22:11: disconnected by user":                     {notRecognise: true},
		"pam_unix(sshd:session): session opened for user ubuntu(uid=501) by ubuntu(uid=0)":          {notRecognise: true},
		"Server listening on 0.0.0.0 port 22.":                                                      {notRecognise: true},
		"banner exchange: Connection from UNKNOWN port 65535: Broken pipe":                          {notRecognise: true},
		"Accepted publickey for ubuntu":                                                             {notRecognise: true},
		"Accepted publickey for ubuntu from not-an-address port 22 ssh2":                            {notRecognise: true},
		"Invalid user admin from 203.0.113.7 port 99999":                                            {notRecognise: true},
		"Invalid user admin from 203.0.113.7 port x":                                                {notRecognise: true},
		"Invalid user admin from 203.0.113.7":                                                       {notRecognise: true},
		"":                                                                                          {notRecognise: true},
	} {
		t.Run(msg, func(t *testing.T) {
			ev, ok := parseSSHMessage(msg)
			if w.notRecognise {
				if ok {
					t.Fatalf("recognised %+v", ev)
				}
				return
			}
			if !ok || ev.kind != w.kind || ev.addr != w.addr || ev.port != w.port || ev.user != w.user || ev.method != w.method {
				t.Fatalf("got %+v, %v; want %+v", ev, ok, w)
			}
		})
	}

	t.Run("a long user and method are cut, control characters go", func(t *testing.T) {
		ev, ok := parseSSHMessage("Accepted pub\x1b[31mkey for " + strings.Repeat("u", 100) + " from 203.0.113.4 port 22 ssh2")
		if !ok || len(ev.user) != maxUserName || strings.ContainsAny(ev.method, "\x1b") {
			t.Fatalf("got %+v, %v", ev, ok)
		}
	})
}

// journalJSON is one line of `journalctl -o json`, with the fields journalctl always adds.
func journalJSON(at time.Time, message any) string {
	b, _ := json.Marshal(message)
	return fmt.Sprintf(`{"__CURSOR":"s=1","MESSAGE":%s,"__REALTIME_TIMESTAMP":"%d","_BOOT_ID":"b"}`, b, at.UnixMicro())
}

func journal(lines ...string) []byte { return []byte(strings.Join(lines, "\n") + "\n") }

func TestParseJournalLogins(t *testing.T) {
	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	failedLines := func(at time.Time, addr string, port int) []string {
		return []string{
			journalJSON(at, fmt.Sprintf("Invalid user admin from %s port %d", addr, port)),
			journalJSON(at.Add(time.Second), fmt.Sprintf("Failed password for invalid user admin from %s port %d ssh2", addr, port)),
			journalJSON(at.Add(2*time.Second), fmt.Sprintf("Connection closed by invalid user admin %s port %d [preauth]", addr, port)),
		}
	}

	t.Run("one connection that logs three lines fails once", func(t *testing.T) {
		got := parseJournalLogins(journal(failedLines(ago(time.Hour), "203.0.113.7", 5000)...), now)
		if got.Failed != 1 || !reflect.DeepEqual(got.FailedTop, []FailedSource{{From: "203.0.113.7", Count: 1}}) || got.LinesRead != 3 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("a connection that ended in a login didn't fail", func(t *testing.T) {
		got := parseJournalLogins(journal(
			journalJSON(ago(time.Hour), "Accepted publickey for ubuntu from 203.0.113.7 port 5000 ssh2: ED25519 SHA256:FINGERPRINT"),
			journalJSON(ago(time.Hour+time.Second), "Failed publickey for ubuntu from 203.0.113.7 port 5000 ssh2"),
		), now)
		if got.Failed != 0 || len(got.FailedTop) != 0 || len(got.Accepted) != 1 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("the same address and port much later is another connection", func(t *testing.T) {
		lines := append(failedLines(ago(10*time.Hour), "203.0.113.7", 5000), failedLines(ago(2*time.Hour), "203.0.113.7", 5000)...)
		got := parseJournalLogins(journal(lines...), now)
		if got.Failed != 2 {
			t.Errorf("failed = %d, want 2", got.Failed)
		}
		// And a login on the later one doesn't excuse the earlier one.
		lines = append(lines, journalJSON(ago(2*time.Hour-3*time.Second), "Accepted publickey for ubuntu from 203.0.113.7 port 5000 ssh2"))
		if got := parseJournalLogins(journal(lines...), now); got.Failed != 1 {
			t.Errorf("failed with a login on the later one = %d, want 1", got.Failed)
		}
	})

	t.Run("only the last 24 hours count", func(t *testing.T) {
		lines := append(failedLines(ago(25*time.Hour), "203.0.113.1", 1), failedLines(ago(23*time.Hour), "203.0.113.2", 2)...)
		got := parseJournalLogins(journal(lines...), now)
		if got.Failed != 1 || got.FailedTop[0].From != "203.0.113.2" {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("the top five by count, ties by address", func(t *testing.T) {
		var lines []string
		port := 1
		add := func(addr string, n int) {
			for i := 0; i < n; i++ {
				port++
				lines = append(lines, failedLines(ago(time.Duration(port)*time.Minute), addr, port)...)
			}
		}
		add("203.0.113.9", 3)
		add("203.0.113.30", 2)
		add("203.0.113.4", 2)
		add("2001:db8::1", 2)
		add("198.51.100.1", 1)
		add("198.51.100.2", 1)
		add("unknown", 1) // never an address: written as UNKNOWN by sshd
		lines = append(lines, journalJSON(ago(time.Minute), "Invalid user x from UNKNOWN port 65535"))
		got := parseJournalLogins(journal(lines...), now)
		want := []FailedSource{{"203.0.113.9", 3}, {"2001:db8::1", 2}, {"203.0.113.30", 2}, {"203.0.113.4", 2}, {"198.51.100.1", 1}}
		if got.Failed != 12 || !reflect.DeepEqual(got.FailedTop, want) {
			t.Errorf("failed %d, top %v\nwant top %v", got.Failed, got.FailedTop, want)
		}
	})

	t.Run("the newest ten logins, newest first, whatever the order of the lines", func(t *testing.T) {
		var lines []string
		for i := 0; i < 14; i++ { // oldest first, the opposite of journalctl -r
			lines = append(lines, journalJSON(ago(time.Duration(14-i)*time.Hour), fmt.Sprintf("Accepted publickey for user%d from 203.0.113.4 port 22 ssh2", i)))
		}
		got := parseJournalLogins(journal(lines...), now)
		if len(got.Accepted) != 10 || got.Accepted[0].User != "user13" || got.Accepted[9].User != "user4" {
			t.Errorf("accepted = %+v", got.Accepted)
		}
		if got.Accepted[0].At != ago(time.Hour).Format(time.RFC3339) {
			t.Errorf("at = %s", got.Accepted[0].At)
		}
	})

	t.Run("a message that is an array of bytes, one that is null, and lines that aren't JSON", func(t *testing.T) {
		bytes := []int{}
		for _, b := range []byte("Invalid user caf\xe9 from 203.0.113.7 port 53198") { // not UTF-8: journald prints bytes
			bytes = append(bytes, int(b))
		}
		got := parseJournalLogins(journal(
			journalJSON(ago(time.Hour), bytes),
			journalJSON(ago(time.Hour), nil),
			journalJSON(ago(time.Hour), []int{999}),
			`{"MESSAGE":"Invalid user a from 203.0.113.8 port 1","__REALTIME_TIMESTAMP":"soon"}`,
			`{"MESSAGE":"Invalid user a from 203.0.113.8 port 1"}`,
			`not json at all`,
			``,
			journalJSON(ago(time.Hour), strings.Repeat("a", maxJournalMessage+1)),
		), now)
		if got.Failed != 1 || got.LinesRead != 7 {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("UNKNOWN is kept as unknown", func(t *testing.T) {
		got := parseJournalLogins(journal(journalJSON(ago(time.Hour), "Accepted publickey for ubuntu from UNKNOWN port 65535 ssh2: ED25519 SHA256:FINGERPRINT")), now)
		if len(got.Accepted) != 1 || got.Accepted[0].From != "unknown" || got.Accepted[0].User != "ubuntu" {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("truncated says the read stopped before seven days", func(t *testing.T) {
		build := func(n int, oldest time.Duration) []byte {
			lines := make([]string, n)
			for i := range lines {
				lines[i] = journalJSON(ago(oldest/time.Duration(n)*time.Duration(i+1)), "Server listening on 0.0.0.0 port 22.")
			}
			return journal(lines...)
		}
		if got := parseJournalLogins(build(journalLines, 3*24*time.Hour), now); !got.Truncated || got.LinesRead != journalLines {
			t.Errorf("20000 lines reaching back 3 days: truncated %v, read %d", got.Truncated, got.LinesRead)
		}
		if got := parseJournalLogins(build(journalLines, 8*24*time.Hour), now); got.Truncated {
			t.Error("20000 lines reaching back 8 days is truncated")
		}
		if got := parseJournalLogins(build(100, time.Hour), now); got.Truncated {
			t.Error("100 lines is truncated")
		}
	})

	t.Run("nothing", func(t *testing.T) {
		got := parseJournalLogins(nil, now)
		if !reflect.DeepEqual(got, LoginsSecurity{Accepted: []AcceptedLogin{}, FailedTop: []FailedSource{}}) {
			t.Errorf("got %+v", got)
		}
	})
}

// ---- the read, with a fake root and the fake runner ----------------------------------------------------

const journalctlCall = "journalctl SYSLOG_IDENTIFIER=sshd SYSLOG_IDENTIFIER=sshd-session SYSLOG_IDENTIFIER=sshd-auth --since=-7d -r -n 20000 -o json --output-fields=MESSAGE --no-pager -q"

// installSecurity makes the test agent a server of this system: the programs exist, /proc has the sockets and
// the holders of the system's capture, and the programs print what they printed there. It is for the three
// systems captured with Fail2ban and ufw on.
func (a *testAgent) installSecurity(t *testing.T, system string) {
	t.Helper()
	for _, p := range []string{sshdProgram, fail2banProgram, ufwProgram} {
		a.writeFiles(t, map[string]string{strings.TrimPrefix(p, "/"): "#!/bin/sh\n"})
	}
	files := map[string]string{}
	for _, f := range []string{"tcp", "tcp6", "udp", "udp6"} {
		files["proc/net/"+f] = securityFixture(t, system, "proc-net-"+f)
	}
	a.writeFiles(t, files)
	// /proc/<pid>/comm and fd/<n>, from "<pid> <comm> socket:[<inode>]" lines.
	for i, line := range strings.Split(securityFixture(t, system, "proc-fd-sockets.txt"), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 {
			continue
		}
		dir := filepath.Join(a.root, "proc", f[0])
		if err := os.MkdirAll(filepath.Join(dir, "fd"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "comm"), []byte(f[1]+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(f[2], filepath.Join(dir, "fd", strconv.Itoa(i+3))); err != nil {
			t.Fatal(err)
		}
	}
	a.runner.programs = map[string]fakeProgram{
		"/usr/sbin/sshd -T":                    {out: securityFixture(t, system, "sshd-T.txt")},
		"/usr/bin/fail2ban-client ping":        {out: securityFixture(t, system, "fail2ban-ping.txt")},
		"/usr/bin/fail2ban-client status":      {out: securityFixture(t, system, "fail2ban-status.txt")},
		"/usr/bin/fail2ban-client status sshd": {out: securityFixture(t, system, "fail2ban-status-sshd-banned.txt")},
		"/usr/sbin/ufw status verbose":         {out: securityFixture(t, system, "ufw-status-verbose.txt")},
		"ip -o addr show dev eth0":             {out: securityFixture(t, system, "ip-addr.txt")},
		journalctlCall:                         {out: securityFixture(t, system, "journal-sshd.json")},
	}
}

// at moves the agent's clock.
func (a *testAgent) at(now time.Time) { a.Now = func() time.Time { return now } }

func newSecurityAgent(t *testing.T, system string) *testAgent {
	t.Helper()
	a := newTestAgent(t, newConsole(t))
	a.installSecurity(t, system)
	a.at(securityNow)
	return a
}

func TestSecurityRead(t *testing.T) {
	for _, system := range []string{"debian-12", "debian-13", "ubuntu-24.04", "ubuntu-26.04"} {
		t.Run(system, func(t *testing.T) {
			a := newSecurityAgent(t, system)
			s := a.securityRead(context.Background(), State{})

			if s.ReadAt != securityNow.Format(time.RFC3339) {
				t.Errorf("readAt = %s", s.ReadAt)
			}
			if !s.SSH.Installed || s.SSH.Error != "" || !reflect.DeepEqual(s.SSH.Ports, []int{22}) || s.SSH.PasswordAuthentication != "no" {
				t.Errorf("ssh = %+v", s.SSH)
			}
			if f := s.Fail2ban; !f.Installed || !f.Running || f.Error != "" || len(f.Jails) != 1 || f.Jails[0].Name != "sshd" ||
				!reflect.DeepEqual(f.Jails[0].Banned, []string{"203.0.113.7", "198.51.100.9", "2001:db8::1"}) {
				t.Errorf("fail2ban = %+v", f)
			}
			if fw := s.Firewall; !fw.Installed || !fw.Active || fw.Error != "" || fw.DefaultIncoming != "deny" || len(fw.Allow) != 13 {
				t.Errorf("firewall = %+v", fw)
			}
			if l := s.Logins; l.Error != "" || l.Failed != 6 || len(l.Accepted) == 0 {
				t.Errorf("logins = %+v", l)
			}

			// The sockets, with their owners: sshd rather than systemd (which holds the socket on Ubuntu).
			k := s.Sockets
			if k.Error != "" || k.Interface != "eth0" || k.Truncated || k.Addresses[0] != "192.168.5.15" {
				t.Errorf("sockets = %+v", k)
			}
			owners := map[string]string{}
			for _, sk := range k.List {
				owners[fmt.Sprintf("%s %s %d", sk.Protocol, sk.Address, sk.Port)] = sk.Process
			}
			for key, want := range map[string]string{
				"tcp 0.0.0.0 22": "sshd", "tcp :: 22": "sshd", "tcp 0.0.0.0 5432": "python3",
				"udp 192.168.5.15 68": "systemd-network", "udp 0.0.0.0 5353": "systemd-resolve",
			} {
				if owners[key] != want {
					t.Errorf("owner of %s = %q, want %q (all: %v)", key, owners[key], want, owners)
				}
			}

			// Nothing but the read programs, by their full names, with the arguments of the plan, and nothing printed.
			var ran []string
			for _, c := range a.runner.calls {
				ran = append(ran, c.String())
			}
			wantRan := []string{"ip -4 route show default", "ip -o addr show dev eth0", "/usr/sbin/sshd -T", "/usr/bin/fail2ban-client ping",
				"/usr/bin/fail2ban-client status", "/usr/bin/fail2ban-client status sshd", "/usr/sbin/ufw status verbose", journalctlCall}
			for _, w := range wantRan {
				found := false
				for _, r := range ran {
					found = found || r == w
				}
				if !found {
					t.Errorf("%q wasn't run; ran %q", w, ran)
				}
			}
			if len(ran) != len(wantRan) {
				t.Errorf("ran %d programs, want %d: %q", len(ran), len(wantRan), ran)
			}
			if a.stdout.Len() != 0 || a.stderr.Len() != 0 {
				t.Errorf("the agent printed %q %q", a.stdout.String(), a.stderr.String())
			}
		})
	}
}

func TestSecurityReadWithNothingInstalled(t *testing.T) {
	a := newTestAgent(t, newConsole(t))
	a.at(securityNow)
	a.writeFiles(t, map[string]string{"proc/net/tcp": "", "proc/net/tcp6": "", "proc/net/udp": "", "proc/net/udp6": ""})
	s := a.securityRead(context.Background(), State{})
	if s.SSH.Installed || s.Fail2ban.Installed || s.Firewall.Installed || s.SSH.Error != "" || s.Fail2ban.Error != "" || s.Firewall.Error != "" || s.Logins.Error != "" || s.Sockets.Error != "" {
		t.Errorf("a bare host = %+v", s)
	}
	for _, c := range a.runner.calls {
		if c.name != "ip" {
			t.Errorf("ran %s on a host without the programs", c)
		}
	}
	b, _ := json.Marshal(s)
	for _, list := range []string{`"ports":[]`, `"jails":[]`, `"list":[]`, `"addresses":[]`, `"allow":[]`, `"accepted":[]`, `"failedTop":[]`} {
		if !strings.Contains(string(b), list) {
			t.Errorf("%s is not in %s", list, b)
		}
	}
}

func TestSecurityReadParts(t *testing.T) {
	boom := errors.New("ufw status failed: exit status 1: ERROR: " + strings.Repeat("x", 500) + " s3cret-sentinel-out\x1b[31m")
	for name, tc := range map[string]struct {
		break_ func(a *testAgent)
		check  func(t *testing.T, s *SecurityReport)
	}{
		"sshd fails": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/sbin/sshd -T"] = fakeProgram{err: errors.New("sshd -T failed: exit status 255")}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if !s.SSH.Installed || !strings.Contains(s.SSH.Error, "sshd -T failed") || s.SSH.PasswordAuthentication != "" {
					t.Errorf("ssh = %+v", s.SSH)
				}
			},
		},
		"sshd prints something else": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/sbin/sshd -T"] = fakeProgram{out: "/etc/ssh/sshd_config line 4: Bad option\n"}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if !s.SSH.Installed || s.SSH.Error == "" || strings.Contains(s.SSH.Error, "Bad option") {
					t.Errorf("ssh = %+v (the program's output must not be copied into the error)", s.SSH)
				}
			},
		},
		"ufw fails with a long error": {
			break_: func(a *testAgent) { a.runner.programs["/usr/sbin/ufw status verbose"] = fakeProgram{err: boom} },
			check: func(t *testing.T, s *SecurityReport) {
				if !s.Firewall.Installed || s.Firewall.Active || len(s.Firewall.Error) > maxSecurityError || s.Firewall.Error == "" || strings.ContainsAny(s.Firewall.Error, "\x1b") {
					t.Errorf("firewall = %+v", s.Firewall)
				}
			},
		},
		"ufw prints something else": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/sbin/ufw status verbose"] = fakeProgram{out: "ERROR: You need to be root\n"}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if !s.Firewall.Installed || s.Firewall.Error == "" || len(s.Firewall.Allow) != 0 {
					t.Errorf("firewall = %+v", s.Firewall)
				}
			},
		},
		"fail2ban is stopped": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/bin/fail2ban-client ping"] = fakeProgram{err: errors.New("fail2ban-client ping failed: exit status 255")}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if f := s.Fail2ban; !f.Installed || f.Running || f.Error != "" || len(f.Jails) != 0 {
					t.Errorf("fail2ban = %+v", f)
				}
			},
		},
		"fail2ban can't give its status": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/bin/fail2ban-client status"] = fakeProgram{err: errors.New("fail2ban-client status failed: exit status 1")}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if f := s.Fail2ban; !f.Running || f.Error == "" || len(f.Jails) != 0 {
					t.Errorf("fail2ban = %+v", f)
				}
			},
		},
		"one jail can't be read, the others are": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/bin/fail2ban-client status"] = fakeProgram{out: "`- Jail list:\tsshd, nginx\n"}
				a.runner.programs["/usr/bin/fail2ban-client status nginx"] = fakeProgram{err: errors.New("fail2ban-client status failed: exit status 1")}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if f := s.Fail2ban; f.Error == "" || len(f.Jails) != 1 || f.Jails[0].Name != "sshd" {
					t.Errorf("fail2ban = %+v", f)
				}
			},
		},
		"a jail name that isn't one is never an argument": {
			break_: func(a *testAgent) {
				a.runner.programs["/usr/bin/fail2ban-client status"] = fakeProgram{out: "`- Jail list:\tsshd, --set, ;reboot\n"}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if f := s.Fail2ban; f.Error != "" || len(f.Jails) != 1 {
					t.Errorf("fail2ban = %+v", f)
				}
			},
		},
		"the journal can't be read": {
			break_: func(a *testAgent) {
				a.runner.programs[journalctlCall] = fakeProgram{err: errors.New("journalctl failed: exit status 1: no access")}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if s.Logins.Error == "" || s.Logins.Failed != 0 || len(s.Logins.Accepted) != 0 {
					t.Errorf("logins = %+v", s.Logins)
				}
			},
		},
		"the addresses of the interface can't be read": {
			break_: func(a *testAgent) {
				a.runner.programs["ip -o addr show dev eth0"] = fakeProgram{err: errors.New("ip addr failed: exit status 1")}
			},
			check: func(t *testing.T, s *SecurityReport) {
				// The wildcard sockets are still listed; the DHCP client's, on the interface's address, is not.
				if s.Sockets.Error == "" || len(s.Sockets.List) == 0 || len(s.Sockets.Addresses) != 0 {
					t.Errorf("sockets = %+v", s.Sockets)
				}
				for _, sk := range s.Sockets.List {
					if sk.Port == 68 {
						t.Errorf("the DHCP client is listed: %+v", sk)
					}
				}
			},
		},
		"a file of /proc/net is missing": {
			break_: func(a *testAgent) {
				if err := os.Remove(a.file("proc/net/udp6")); err != nil {
					panic(err)
				}
			},
			check: func(t *testing.T, s *SecurityReport) {
				if s.Sockets.Error == "" || !strings.Contains(s.Sockets.Error, "udp6") || len(s.Sockets.List) == 0 {
					t.Errorf("sockets = %+v", s.Sockets)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newSecurityAgent(t, "ubuntu-24.04")
			tc.break_(a)
			s := a.securityRead(context.Background(), State{})
			tc.check(t, s)
			// Whatever failed, the others filled.
			if s.Logins.Error == "" && s.Logins.Failed != 6 {
				t.Errorf("the logins = %+v", s.Logins)
			}
			if s.SSH.Error == "" && s.SSH.PermitRootLogin != "without-password" {
				t.Errorf("the ssh settings = %+v", s.SSH)
			}
			if s.Firewall.Error == "" && len(s.Firewall.Allow) != 13 {
				t.Errorf("the firewall = %+v", s.Firewall)
			}
			b, _ := json.Marshal(s)
			if strings.Contains(string(b), "s3cret-sentinel") && name != "ufw fails with a long error" {
				t.Errorf("a program's output is in the block: %s", b)
			}
			if strings.Contains(string(b), "s3cret-sentinel") {
				// The error is the runner's text cut at 200 bytes; the sentinel sits past the cut.
				t.Errorf("the error wasn't cut: %s", s.Firewall.Error)
			}
		})
	}
}

func TestSecurityInterfaceComesFromTheState(t *testing.T) {
	a := newSecurityAgent(t, "debian-12")
	a.runner.defaultRoute = "" // no default route to ask
	delete(a.runner.programs, "ip -o addr show dev eth0")
	a.runner.programs["ip -o addr show dev ens3"] = fakeProgram{out: "2: ens3    inet 192.168.5.15/24 scope global ens3\\\n"}
	s := a.securityRead(context.Background(), State{PublicInterface: "ens3"})
	if s.Sockets.Interface != "ens3" || s.Sockets.Error != "" || !reflect.DeepEqual(s.Sockets.Addresses, []string{"192.168.5.15"}) {
		t.Errorf("sockets = %+v", s.Sockets)
	}
	// With no interface at all only the wildcard is public.
	s = a.securityRead(context.Background(), State{})
	if s.Sockets.Interface != "" || s.Sockets.Error != "" {
		t.Errorf("sockets = %+v", s.Sockets)
	}
	for _, sk := range s.Sockets.List {
		if sk.Address != "0.0.0.0" && sk.Address != "::" {
			t.Errorf("listed %+v with no interface", sk)
		}
	}
}

func TestSecurityCadence(t *testing.T) {
	ctx := context.Background()
	runs := func(a *testAgent) int {
		n := 0
		for _, c := range a.runner.calls {
			if c.String() == "/usr/sbin/sshd -T" {
				n++
			}
		}
		return n
	}

	a := newSecurityAgent(t, "debian-12")
	first := a.security(ctx, State{})
	if runs(a) != 1 {
		t.Fatalf("the first call ran sshd %d times", runs(a))
	}
	if mode := a.mode(t, "etc/caravana-node/security.json"); mode != 0o600 {
		t.Errorf("security.json is %v, want 0600", mode)
	}
	if mode := a.mode(t, "etc/caravana-node"); mode != 0o700 {
		t.Errorf("the agent's folder is %v, want 0700", mode)
	}

	a.at(securityNow.Add(4*time.Minute + 59*time.Second))
	again := a.security(ctx, State{})
	if runs(a) != 1 || !reflect.DeepEqual(again, first) {
		t.Errorf("under five minutes: sshd ran %d times, same block %v", runs(a), reflect.DeepEqual(again, first))
	}

	a.at(securityNow.Add(5 * time.Minute))
	a.security(ctx, State{})
	if runs(a) != 2 {
		t.Errorf("at five minutes sshd ran %d times, want 2", runs(a))
	}

	// A new agent version reads again at once.
	a.Version = "0.19.0"
	a.security(ctx, State{})
	if runs(a) != 3 {
		t.Errorf("another version: sshd ran %d times, want 3", runs(a))
	}
	a.security(ctx, State{})
	if runs(a) != 3 {
		t.Errorf("the same version again: sshd ran %d times, want 3", runs(a))
	}

	// A clock that went back: a read from the future isn't kept.
	a.at(securityNow.Add(-time.Hour))
	a.security(ctx, State{})
	if runs(a) != 4 {
		t.Errorf("clock back: sshd ran %d times, want 4", runs(a))
	}

	// A file that can't be read as the block, or holds no block, is read again.
	for name, content := range map[string]string{"not json": "{", "empty": "", "no block": `{"agent":"0.19.0"}`, "bad time": `{"agent":"0.19.0","security":{"readAt":"yesterday"}}`} {
		before := runs(a)
		a.writeFiles(t, map[string]string{"etc/caravana-node/security.json": content})
		s := a.security(ctx, State{})
		if runs(a) != before+1 || s == nil || !s.SSH.Installed {
			t.Errorf("%s: sshd ran %d more times", name, runs(a)-before)
		}
	}

	t.Run("a read that can't be kept still goes in the report", func(t *testing.T) {
		a := newSecurityAgent(t, "debian-12")
		// A folder where the file goes: the rename fails.
		if err := os.MkdirAll(a.file("etc/caravana-node/security.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		s := a.security(ctx, State{})
		if s == nil || !s.SSH.Installed {
			t.Fatalf("block = %+v", s)
		}
		if !strings.Contains(a.stderr.String(), "wasn't kept") || strings.Contains(a.stderr.String(), "203.0.113") {
			t.Errorf("stderr = %q", a.stderr.String())
		}
	})
}

func TestReportCarriesTheSecurityBlock(t *testing.T) {
	a := newSecurityAgent(t, "ubuntu-24.04")
	st := State{Version: 1, Index: 3, Name: "fsn-2", Pool: "default", Role: RoleClient}
	r := a.Report(context.Background(), st)
	if r.Security == nil || !r.Security.SSH.Installed || r.Security.Logins.Failed != 6 {
		t.Fatalf("security = %+v", r.Security)
	}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(b, &wire); err != nil {
		t.Fatal(err)
	}
	var block map[string]json.RawMessage
	if err := json.Unmarshal(wire["security"], &block); err != nil {
		t.Fatalf("security isn't an object: %s", wire["security"])
	}
	for _, key := range []string{"readAt", "ssh", "fail2ban", "sockets", "firewall", "logins"} {
		if _, ok := block[key]; !ok {
			t.Errorf("the block has no %q: %s", key, wire["security"])
		}
	}
	var ssh map[string]any
	if err := json.Unmarshal(block["ssh"], &ssh); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"installed", "ports", "passwordAuthentication", "kbdInteractiveAuthentication", "usePam", "pubkeyAuthentication", "permitRootLogin", "maxAuthTries"} {
		if _, ok := ssh[key]; !ok {
			t.Errorf("ssh has no %q: %s", key, block["ssh"])
		}
	}

	// The second report of the same minute sends the kept read without reading again.
	calls := len(a.runner.calls)
	r2 := a.Report(context.Background(), st)
	again := 0
	for _, c := range a.runner.calls[calls:] {
		if strings.HasPrefix(c.String(), "/usr/") || c.name == "journalctl" {
			again++
		}
	}
	if again != 0 || !reflect.DeepEqual(r2.Security, r.Security) {
		t.Errorf("the second report ran %d security programs, same block %v", again, reflect.DeepEqual(r2.Security, r.Security))
	}

	// A report with no block (an old agent's) still decodes: the field is optional.
	var old Report
	if err := json.Unmarshal([]byte(`{"agent":"0.17.0"}`), &old); err != nil || old.Security != nil {
		t.Errorf("an old report = %+v, %v", old, err)
	}
	if b, _ := json.Marshal(Report{}); strings.Contains(string(b), `"security"`) {
		t.Errorf("a report with no block carries one: %s", b)
	}
}

func TestPrintable(t *testing.T) {
	for name, tc := range map[string]struct {
		in    string
		limit int
		want  string
	}{
		"plain":                   {"hello", 10, "hello"},
		"cut":                     {"hello world", 5, "hello"},
		"control characters":      {"a\x00b\x1b[0mc\td", 20, "a b [0mc d"},
		"invalid utf-8":           {"caf\xe9!", 10, "caf!"},
		"a character isn't split": {"aé", 2, "a"},
		"unprintable":             {"a\u200bb\u202eC", 10, "abC"},
		"trimmed":                 {"  x  ", 10, "x"},
		"empty":                   {"", 5, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := printable(tc.in, tc.limit); got != tc.want {
				t.Errorf("printable(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
			}
		})
	}
}

// A socket of the kernel (WireGuard's UDP port) has no process: its inode is 0 or no process holds it, and
// either way it is listed with an empty process rather than dropped or given another's name.
func TestSocketsWithNoOwner(t *testing.T) {
	a := newTestAgent(t, newConsole(t))
	a.writeFiles(t, map[string]string{
		"proc/net/tcp":  "",
		"proc/net/tcp6": "",
		"proc/net/udp": "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n" +
			"  100: 00000000:CA6C 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 0 2 0\n" +
			"  101: 00000000:CA6D 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 777 2 0\n",
		"proc/net/udp6": "",
	})
	s := a.socketsRead(context.Background(), State{PublicInterface: "eth0"})
	want := []ListeningSocket{{Protocol: "udp", Address: "0.0.0.0", Port: 0xCA6C}, {Protocol: "udp", Address: "0.0.0.0", Port: 0xCA6D}}
	if !reflect.DeepEqual(s.List, want) {
		t.Errorf("sockets = %+v, want %+v", s.List, want)
	}
}
