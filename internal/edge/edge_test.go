package edge

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
)

func TestCheck(t *testing.T) {
	const host = "shop.example.com"
	now := time.Now().UTC().Truncate(time.Second)
	ca := edgetest.NewCA(t, "Let's Encrypt")
	leaf := ca.Issue(t, []string{host}, now.Add(-day), now.Add(60*day))

	r := Set{
		edgetest.FakeResolver{Hosts: map[string][]string{host: {"203.0.113.7"}}},
		edgetest.FakeResolver{Hosts: map[string][]string{host: {"203.0.113.7"}}},
	}
	d := &edgetest.FakeDialer{Chains: map[string][]*x509.Certificate{host: {leaf}}, RootCAs: ca.Pool()}

	f := Check(context.Background(), r, d, "127.0.0.1:443", host, addrs("203.0.113.7"), true, 14*day, now)
	if f.DNS.Status != DNSOK || f.Certificate.Status != CertIssued || !f.CheckedAt.Equal(now) {
		t.Fatalf("facts = %+v", f)
	}
	if got := StateOf(f, true, false); got != StateLive {
		t.Errorf("state = %q, want live", got)
	}
	if dialed := d.Dialed(); len(dialed) != 1 || dialed[0] != "127.0.0.1:443 "+host {
		t.Errorf("dialed = %v, want the edge with the host as server name", dialed)
	}

	// A host Traefik doesn't know: its own certificate, and no DNS record.
	d = &edgetest.FakeDialer{Default: []*x509.Certificate{edgetest.TraefikDefault(t)}}
	f = Check(context.Background(), edgetest.FakeResolver{}, d, "127.0.0.1:443", host, addrs("203.0.113.7"), true, 14*day, now)
	if got := StateOf(f, true, false); got != StateCertPending {
		t.Errorf("state = %q, want cert_pending (%+v)", got, f)
	}
}

// Both checks fail without Check returning anything but facts.
func TestCheckFailures(t *testing.T) {
	d := &edgetest.FakeDialer{} // refuses every connection
	f := Check(context.Background(), Set{}, d, "127.0.0.1:443", "a.example.com", nil, false, 14*day, time.Now())
	if f.DNS.Status != DNSUnknown || f.Certificate.Status != CertError {
		t.Errorf("facts = %+v, want unknown and error", f)
	}
	if got := StateOf(f, true, false); got != StateUnknown {
		t.Errorf("state = %q, want unknown", got)
	}
}

func TestTLSDialer(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	d := TLSDialer{Timeout: time.Second}
	state, err := d.DialTLS(context.Background(), srv.Listener.Addr().String(), "shop.example.com")
	if err != nil {
		t.Fatal(err)
	}
	if len(state.PeerCertificates) == 0 {
		t.Fatal("no certificate presented")
	}
	// The name doesn't match and the CA isn't trusted, and the handshake still
	// finished: Check judges that, not the dialer.
	got := classifyCertificate(state.PeerCertificates, d.Roots(), "shop.example.com", true, 14*day, time.Now())
	if got.Status != CertError {
		t.Errorf("status = %q, want error", got.Status)
	}

	// A port nobody listens on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	if _, err := d.DialTLS(context.Background(), addr, "shop.example.com"); err == nil {
		t.Error("dial of a closed port succeeded")
	}
}

func TestSystemAndPublicResolvers(t *testing.T) {
	set := SystemAndPublicResolvers()
	if len(set) != 3 {
		t.Errorf("%d resolvers, want the system one and two public ones", len(set))
	}
}

func TestSystemAnd(t *testing.T) {
	if set := SystemAnd(nil); len(set) != 1 {
		t.Errorf("SystemAnd(nil): %d resolvers, want only the system one", len(set))
	}
	servers := []netip.AddrPort{netip.MustParseAddrPort("10.0.0.53:53"), netip.MustParseAddrPort("[fd00::53]:5353")}
	if set := SystemAnd(servers); len(set) != 3 {
		t.Errorf("SystemAnd(two): %d resolvers, want the system one and two", len(set))
	}
}

// TestSystemAndAsksTheGivenServer proves a listed resolver is the one asked:
// a fake DNS server on loopback answers 192.0.2.7 for every A question.
func TestSystemAndAsksTheGivenServer(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Skip("no UDP on loopback:", err)
	}
	defer pc.Close()
	go serveFakeDNS(pc, [4]byte{192, 0, 2, 7})

	server := netip.MustParseAddrPort(pc.LocalAddr().String())
	set := SystemAnd([]netip.AddrPort{server})
	answers := set.LookupEach(context.Background(), "shop.example.invalid")
	if len(answers) != 2 {
		t.Fatalf("%d answers, want 2", len(answers))
	}
	got := answers[1]
	if got.Err != nil {
		t.Fatalf("the listed resolver: %v", got.Err)
	}
	if len(got.Addrs) == 0 || !got.Addrs[0].IP.Equal(net.IPv4(192, 0, 2, 7)) {
		t.Errorf("the listed resolver answered %v, want 192.0.2.7", got.Addrs)
	}
}

// serveFakeDNS answers each query on pc with one A record of ip, and AAAA
// questions with no records.
func serveFakeDNS(pc net.PacketConn, ip [4]byte) {
	buf := make([]byte, 512)
	for {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		q := buf[:n]
		if len(q) < 12 {
			continue
		}
		// The question ends after its name (labels up to a zero byte) and four bytes of type and class.
		end := 12
		for end < len(q) && q[end] != 0 {
			end += int(q[end]) + 1
		}
		end += 5
		if end > len(q) {
			continue
		}
		qtype := uint16(q[end-4])<<8 | uint16(q[end-3])
		resp := append([]byte{}, q[:end]...)
		resp[2] = 0x81 // a response, recursion desired
		resp[3] = 0x80 // recursion available, no error
		resp[6], resp[7] = 0, 0
		resp[8], resp[9], resp[10], resp[11] = 0, 0, 0, 0
		if qtype == 1 {
			resp[7] = 1
			resp = append(resp, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, ip[0], ip[1], ip[2], ip[3])
		}
		pc.WriteTo(resp, from)
	}
}
