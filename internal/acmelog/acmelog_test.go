package acmelog

import (
	"fmt"
	"go/parser"
	"go/token"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	sentinel = "s3cret-sentinel-42f9-challenge-token"

	lineRejected = `2026-12-01T12:21:49Z ERR Unable to obtain ACME certificate for domains error="unable to generate a certificate for the domains [x42f9.invalid]: acme: error: 400 :: POST :: https://acme-staging-v02.api.letsencrypt.org/acme/new-order :: urn:ietf:params:acme:error:rejectedIdentifier :: Invalid identifiers requested :: Cannot issue for \"x42f9.invalid\": Domain name does not end with a valid public suffix (TLD)" ACME CA=https://acme-staging-v02.api.letsencrypt.org/directory acmeCA=https://acme-staging-v02.api.letsencrypt.org/directory domains=["x42f9.invalid"] providerName=letsencrypt.acme routerName=x42f9@nomad rule=Host(` + "`x42f9.invalid`" + `)`

	// Traefik 3.7.13 (lego v5), observed in the lab against Pebble: one line, one
	// " [<domain>: <err>]" per domain, brackets inside an <err> possible, and
	// the challenge token in a URL (the sentinel stands for it).
	linePebble = `2026-12-01T12:27:38Z ERR Unable to obtain ACME certificate for domains error="unable to generate a certificate for the domains [order.x42f9.localhost]: resolver: one or more domains had a problem: [order.x42f9.localhost: invalid authorization: acme: error: 400 :: urn:ietf:params:acme:error:connection :: Get \"http://order.x42f9.localhost:80/.well-known/acme-challenge/` + sentinel + `\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)]" ACME CA=https://localhost:14000/dir acmeCA=https://localhost:14000/dir domains=["order.x42f9.localhost"] providerName=letsencrypt.acme routerName=x42f9@nomad rule=Host(` + "`order.x42f9.localhost`" + `)`

	// Two domains in one order, Let's Encrypt's details: the first starts with
	// an address, the second has brackets of its own.
	lineTwo = `2026-12-01T13:00:00Z ERR Unable to obtain ACME certificate for domains error="unable to generate a certificate for the domains [a.example.com b.example.com]: resolver: one or more domains had a problem: [a.example.com: invalid authorization: acme: error: 400 :: urn:ietf:params:acme:error:connection :: 203.0.113.7: Timeout during connect (likely firewall problem)] [b.example.com: invalid authorization: acme: error: 403 :: urn:ietf:params:acme:error:unauthorized :: 203.0.113.7: Invalid response from http://b.example.com/.well-known/acme-challenge/` + sentinel + ` [203.0.113.7]: 404]" domains=["a.example.com","b.example.com"] providerName=letsencrypt.acme`

	lineConnection = `2026-11-30T14:00:01Z ERR Unable to obtain ACME certificate for domains error="error: one or more domains had a problem:\n[shop.example.com] acme: error: 400 :: urn:ietf:params:acme:error:connection :: 203.0.113.7: Timeout during connect (likely firewall problem)\n" ACME CA=https://acme-v02.api.letsencrypt.org/directory domains=["shop.example.com"] providerName=letsencrypt.acme routerName=demo@nomad`

	lineRate = `2026-11-30T14:05:00Z ERR Unable to obtain ACME certificate for domain error="unable to generate a certificate for the domains [a.example.com]: acme: error: 429 :: POST :: https://acme-v02.api.letsencrypt.org/acme/new-order :: urn:ietf:params:acme:error:rateLimited :: too many failed authorizations (5) for \"a.example.com\" in the last 1h0m0s, retry after 2026-11-30 15:12:41 UTC: see https://letsencrypt.org/docs/failed-validation-limit/" domains=["a.example.com"]`

	lineJSON = `{"level":"error","domains":["a.example.com","b.example.com"],"error":"error: one or more domains had a problem:\n[a.example.com] invalid authorization: acme: error: 403 :: urn:ietf:params:acme:error:unauthorized :: 203.0.113.7: Invalid response from http://a.example.com/.well-known/acme-challenge/` + sentinel + `: 404\n[b.example.com] acme: error: 400 :: urn:ietf:params:acme:error:dns :: DNS problem: NXDOMAIN looking up A for b.example.com\n","message":"Unable to obtain ACME certificate for domains","time":"2026-11-30T16:00:00Z"}`
)

func TestParse(t *testing.T) {
	ip := netip.MustParseAddr
	tests := []struct {
		name    string
		line    string
		at      time.Time
		domains []string
		whole   Problem
		per     map[string]Problem
	}{
		{"rejected identifier, the real line", lineRejected, time.Date(2026, 12, 1, 12, 21, 49, 0, time.UTC),
			[]string{"x42f9.invalid"}, Problem{Type: "rejectedIdentifier", Status: 400}, map[string]Problem{}},
		{"lego v5, Pebble: no address in the detail", linePebble, time.Date(2026, 12, 1, 12, 27, 38, 0, time.UTC),
			[]string{"order.x42f9.localhost"}, Problem{Type: "connection", Status: 400},
			map[string]Problem{"order.x42f9.localhost": {Type: "connection", Status: 400}}},
		{"lego v5, two domains, brackets inside an error", lineTwo, time.Date(2026, 12, 1, 13, 0, 0, 0, time.UTC),
			[]string{"a.example.com", "b.example.com"}, Problem{Type: "connection", Status: 400, Address: ip("203.0.113.7")},
			map[string]Problem{
				"a.example.com": {Type: "connection", Status: 400, Address: ip("203.0.113.7")},
				"b.example.com": {Type: "unauthorized", Status: 403, Address: ip("203.0.113.7")},
			}},
		{"older lego, one [host] per line, an address", lineConnection, time.Date(2026, 11, 30, 14, 0, 1, 0, time.UTC),
			[]string{"shop.example.com"}, Problem{Type: "connection", Status: 400, Address: ip("203.0.113.7")},
			map[string]Problem{"shop.example.com": {Type: "connection", Status: 400, Address: ip("203.0.113.7")}}},
		{"connection to an address, per host", lineConnection, time.Date(2026, 11, 30, 14, 0, 1, 0, time.UTC),
			[]string{"shop.example.com"}, Problem{Type: "connection", Status: 400, Address: ip("203.0.113.7")},
			map[string]Problem{"shop.example.com": {Type: "connection", Status: 400, Address: ip("203.0.113.7")}}},
		{"rate limit, singular message", lineRate, time.Date(2026, 11, 30, 14, 5, 0, 0, time.UTC),
			[]string{"a.example.com"}, Problem{Type: "rateLimited", Status: 429, RetryAfter: time.Date(2026, 11, 30, 15, 12, 41, 0, time.UTC)}, map[string]Problem{}},
		{"JSON, two domains with their own problems", lineJSON, time.Date(2026, 11, 30, 16, 0, 0, 0, time.UTC),
			[]string{"a.example.com", "b.example.com"}, Problem{Type: "unauthorized", Status: 403, Address: ip("203.0.113.7")},
			map[string]Problem{
				"a.example.com": {Type: "unauthorized", Status: 403, Address: ip("203.0.113.7")},
				"b.example.com": {Type: "dns", Status: 400},
			}},
		{"colour codes around the keys", "\x1b[90m2026-12-01T12:21:49Z\x1b[0m \x1b[1m\x1b[31mERR\x1b[0m \x1b[1mUnable to obtain ACME certificate for domains\x1b[0m \x1b[36merror=\x1b[0m\"acme: error: 400 :: urn:ietf:params:acme:error:caa :: CAA record\" \x1b[36mdomains=\x1b[0m[\"a.example.com\"]",
			time.Date(2026, 12, 1, 12, 21, 49, 0, time.UTC), []string{"a.example.com"}, Problem{Type: "caa", Status: 400}, map[string]Problem{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, ok := Parse(tt.line)
			if !ok {
				t.Fatal("Parse = false")
			}
			if !f.At.Equal(tt.at) {
				t.Errorf("At = %v, want %v", f.At, tt.at)
			}
			if !slices.Equal(f.Domains, tt.domains) {
				t.Errorf("Domains = %v, want %v", f.Domains, tt.domains)
			}
			if f.Whole != tt.whole {
				t.Errorf("Whole = %+v, want %+v", f.Whole, tt.whole)
			}
			if len(f.PerHost) != len(tt.per) {
				t.Errorf("PerHost = %+v, want %+v", f.PerHost, tt.per)
			}
			for h, want := range tt.per {
				if got := f.PerHost[h]; got != want {
					t.Errorf("PerHost[%s] = %+v, want %+v", h, got, want)
				}
			}
		})
	}
}

func TestParseIgnoresOtherLines(t *testing.T) {
	for _, line := range []string{
		"",
		`2026-12-01T12:21:49Z INF Configuration loaded from file: /secrets/traefik.yml`,
		`2026-12-01T12:21:49Z ERR Unable to renew something error="x" domains=["a.example.com"]`,
		`2026-12-01T12:21:49Z INF Unable to obtain ACME certificate for domains domains=["a.example.com"]`,
		`2026-12-01T12:21:49Z ERR Unable to obtain ACME certificate for domains error="x" domains=["not a host"]`,
		`{"level":"error","message":"something else","domains":["a.example.com"]}`,
		`{"message": "Unable to obtain ACME certificate for domains", broken`,
	} {
		if f, ok := Parse(line); ok {
			t.Errorf("Parse(%q) = %+v, true", line, f)
		}
	}
}

func TestFor(t *testing.T) {
	f, _ := Parse(lineJSON)
	if p, ok := f.For("B.example.com"); !ok || p.Type != "dns" {
		t.Errorf("For(b) = %+v, %v", p, ok)
	}
	if _, ok := f.For("c.example.com"); ok {
		t.Error("For(c) = ok for a domain the order wasn't for")
	}
	g, _ := Parse(lineRejected)
	if p, ok := g.For("x42f9.invalid"); !ok || p.Type != "rejectedIdentifier" {
		t.Errorf("For = %+v, %v: the whole error's problem for a host it doesn't name", p, ok)
	}
}

// The challenge token in a detail, the account URL and the sentence are read
// past and kept nowhere in what Parse returns.
func TestParseKeepsNoDetail(t *testing.T) {
	for _, line := range []string{lineJSON, linePebble, lineTwo} {
		f, ok := Parse(line)
		if !ok {
			t.Fatal("Parse = false")
		}
		for _, shown := range []string{fmt.Sprintf("%+v", f), fmt.Sprintf("%#v", f), Clause(f.Whole), Explain(f.Whole)} {
			if strings.Contains(shown, sentinel) || strings.Contains(shown, "Invalid response") || strings.Contains(shown, "Client.Timeout") {
				t.Errorf("the failure carries the detail: %s", shown)
			}
		}
	}
	// A type that isn't letters is not kept.
	g, _ := Parse(`2026-12-01T12:21:49Z ERR Unable to obtain ACME certificate for domains error="acme: error: 400 :: urn:ietf:params:acme:error:bad-type :: x" domains=["a.example.com"]`)
	if g.Whole.Type != "bad" {
		t.Errorf("type = %q: only letters are read", g.Whole.Type)
	}
}

func TestWording(t *testing.T) {
	ip := netip.MustParseAddr("203.0.113.7")
	tests := []struct {
		p       Problem
		clause  string
		explain string
	}{
		{Problem{}, "didn't issue a certificate, and the log doesn't say why", "it didn't issue a certificate, and the log doesn't say why"},
		{Problem{Type: "connection", Address: ip}, "couldn't connect to 203.0.113.7, the address DNS gave it", "it couldn't connect to 203.0.113.7, the address DNS gave it"},
		{Problem{Type: "connection"}, "couldn't connect to the address DNS gave it", "it couldn't connect to the address DNS gave it"},
		{Problem{Type: "dns"}, "couldn't look up the domain's DNS record", "it couldn't look up the domain's DNS record"},
		{Problem{Type: "unauthorized"}, "got its check answered by another server, or by a redirect of /.well-known/acme-challenge/", "another server, or a redirect of /.well-known/acme-challenge/, answered its check instead of Traefik"},
		{Problem{Type: "incorrectResponse"}, "got its check answered by another server, or by a redirect of /.well-known/acme-challenge/", "another server, or a redirect of /.well-known/acme-challenge/, answered its check instead of Traefik"},
		{Problem{Type: "tls"}, "couldn't finish its check: something redirects http to https in front of this host", "the connection for its check failed in TLS: something redirects http to https before Traefik"},
		{Problem{Type: "caa"}, "found a CAA record that doesn't allow it", "the domain's CAA record doesn't allow this issuer"},
		{Problem{Type: "rateLimited"}, "is limiting this domain after too many failed checks", "too many failed checks for this domain: it allows 5 an hour"},
		{Problem{Type: "rejectedIdentifier"}, "won't issue a certificate for this name", "it won't issue a certificate for this name"},
		{Problem{Type: "serverInternal"}, "had an error on its side", "it had an error on its side"},
		{Problem{Type: "badNonce"}, "answered with the ACME error badNonce", "it answered with the ACME error badNonce"},
	}
	for _, tt := range tests {
		if got := Clause(tt.p); got != tt.clause {
			t.Errorf("Clause(%q) = %q, want %q", tt.p.Type, got, tt.clause)
		}
		if got := Explain(tt.p); got != tt.explain {
			t.Errorf("Explain(%q) = %q, want %q", tt.p.Type, got, tt.explain)
		}
	}
}

// TestNoNetworkImports keeps the package pure.
func TestNoNetworkImports(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	forbidden := []string{"net/http", "os/exec", "github.com/hashicorp/nomad", "github.com/cosmic-chimps/caravana/internal/service",
		"github.com/cosmic-chimps/caravana/internal/store", "github.com/cosmic-chimps/caravana/internal/deploy"}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		if _, err := os.Stat(name); err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if path == bad {
					t.Errorf("%s imports %s", name, path)
				}
			}
		}
	}
}
