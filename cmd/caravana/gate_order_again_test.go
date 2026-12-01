package main

// The certificate-order-again gate step (task 42f9). It runs only in the lab: it needs a Pebble ACME
// server that really validates, with its own DNS server, in the lab VM, and it restarts Caravana with
// a certificate resolver, as the certificates step does.
//
// Lab facts it relies on (2026-12-01): Pebble's validation asks pebble-challtestsrv for the host's
// address; challtestsrv's add-a adds to what a host already has, so clear-a comes first; Traefik's
// failed order shows up in its stderr about 18 s after the router appears (the time Pebble gives up
// on 192.0.2.1); and a new value of the unused middleware item caravana_order-auth makes Traefik order
// again within seconds, with no restart.

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/certs/certstest"
)

const (
	orderPebbleJob = "gate42f9-pebble"
	orderPebbleDir = "https://localhost:14000/dir"
	orderDNSAdmin  = "http://localhost:8055" // challtestsrv's management API, forwarded by Lima
	orderApp       = "gate42f9-order"
	// orderUnreachable is where the host points first: TEST-NET-1, which nothing answers, so Pebble's
	// validation times out as Let's Encrypt's does for a record that still names an old server.
	orderUnreachable = "192.0.2.1"
)

// orderPebble is a Pebble ACME server that validates HTTP-01 for real, on port 80 (Traefik's web
// entrypoint in the lab VM), asking the challtestsrv task beside it for addresses. Unknown names
// resolve to 127.0.0.1. No External Account Binding.
func orderPebble(serverCert, serverKey []byte) *api.Job {
	config := `{"pebble": {"listenAddress": "0.0.0.0:14000", "managementListenAddress": "0.0.0.0:15000",
  "certificate": "/local/cert.pem", "privateKey": "/local/key.pem", "httpPort": 80, "tlsPort": 5001,
  "ocspResponderURL": "", "externalAccountBindingRequired": false}}`
	return &api.Job{
		ID: new(orderPebbleJob), Name: new(orderPebbleJob), Type: new("service"),
		TaskGroups: []*api.TaskGroup{{
			Name:     new("pebble"),
			Networks: []*api.NetworkResource{{Mode: "host"}},
			Tasks: []*api.Task{{
				Name: "pebble", Driver: "docker",
				Env: map[string]string{"PEBBLE_VA_NOSLEEP": "1", "PEBBLE_WFE_NONCEREJECT": "0"},
				Config: map[string]any{
					"image": "ghcr.io/letsencrypt/pebble:latest", "network_mode": "host",
					"args": []string{"-config", "/local/pebble-config.json", "-dnsserver", "127.0.0.1:8053"},
				},
				Templates: []*api.Template{
					{DestPath: new("local/pebble-config.json"), EmbeddedTmpl: new(config)},
					{DestPath: new("local/cert.pem"), EmbeddedTmpl: new(string(serverCert))},
					{DestPath: new("local/key.pem"), EmbeddedTmpl: new(string(serverKey))},
				},
				Resources: &api.Resources{CPU: new(50), MemoryMB: new(64)},
			}, {
				Name: "dns", Driver: "docker",
				Config: map[string]any{
					"image": "ghcr.io/letsencrypt/pebble-challtestsrv:latest", "network_mode": "host",
					"args": []string{"-defaultIPv4", "127.0.0.1", "-defaultIPv6", "", "-dnsserver", ":8053",
						"-http01", "", "-https01", "", "-tlsalpn01", "", "-doh", "", "-management", ":8055"},
				},
				Resources: &api.Resources{CPU: new(20), MemoryMB: new(32)},
			}},
		}},
	}
}

// orderPoint makes challtestsrv answer host with addr alone.
func orderPoint(host, addr string) error {
	post := func(path string, body map[string]any) error {
		b, _ := json.Marshal(body)
		resp, err := http.Post(orderDNSAdmin+path, "application/json", bytes.NewReader(b))
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("challtestsrv %s: %s", path, resp.Status)
		}
		return nil
	}
	if err := post("/clear-a", map[string]any{"host": host + "."}); err != nil {
		return err
	}
	return post("/add-a", map[string]any{"host": host + ".", "addresses": []string{addr}})
}

// orderDomain is the part of a Domain the step reads.
type orderDomain struct {
	Host        string `json:"host"`
	State       string `json:"state"`
	Certificate struct {
		Status    string `json:"status"`
		Issuer    string `json:"issuer"`
		LastError *struct {
			Type    string    `json:"type"`
			Status  int       `json:"status"`
			Message string    `json:"message"`
			At      time.Time `json:"at"`
		} `json:"lastError"`
		OrderedAt *time.Time `json:"orderedAt"`
		OrderedBy *string    `json:"orderedBy"`
	} `json:"certificate"`
}

// refused says the newest thing the row knows is a refusal: an error, and no order after it.
func (d orderDomain) refused() bool {
	e := d.Certificate.LastError
	return e != nil && (d.Certificate.OrderedAt == nil || e.At.After(*d.Certificate.OrderedAt))
}

// certificateOrderAgainStep (task 42f9):
//
//  1. Pebble validates for real; the step's host points at 192.0.2.1 when the app is deployed, so
//     Traefik's first order fails with the ACME problem connection;
//  2. Caravana reads it from Traefik's log: getDomain's certificate.lastError says connection, the
//     needs-you list has domain_cert_refused, and no answer holds the challenge's URL;
//  3. DNS is fixed and Try again (orderCertificate) makes Traefik order again: Pebble's certificate
//     arrives without a Traefik restart, and the row forgets the refusal;
//  4. a second Try again is refused: Traefik already presents a certificate;
//  5. the challenge's token is in no answer, log line or data file of Caravana.
func (g *gate) certificateOrderAgainStep(t *testing.T) {
	if g.target.SetEnv == nil || g.target.RestartCaravana == nil || g.target.Public != nil {
		t.Skip("lab only: the step runs a Pebble ACME server in the lab VM and restarts Caravana")
	}
	nomad := g.target.Nomad
	var bodies []string
	send := func(method, path, body string, want int) []byte {
		t.Helper()
		status, raw := g.send(t, method, path, body)
		bodies = append(bodies, string(raw))
		if status != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, status, want, raw)
		}
		return raw
	}
	// A host of this run's own: Traefik keeps what Pebble issued in an earlier run in its store, and a
	// name it already holds is never ordered.
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	host := "order-" + hex.EncodeToString(suffix) + ".gate42f9.localhost"
	domain := func() orderDomain {
		t.Helper()
		var d orderDomain
		if err := json.Unmarshal(send(http.MethodGet, "/v1/domains/"+host, "", http.StatusOK), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}

	pebbleCA := certstest.NewCA(t, "Gate 42f9 Pebble server CA")
	pebbleLeaf := certstest.NewLeaf(t, pebbleCA, []string{"localhost"}, time.Now().Add(-time.Hour), time.Now().Add(48*time.Hour))

	cleanup := func() {
		if resp, err := g.apiRequest(http.MethodDelete, "/v1/apps/"+orderApp, "", ""); err == nil {
			resp.Body.Close()
		}
		if resp, err := g.apiRequest(http.MethodDelete, "/v1/settings/certificates/issuer", "", ""); err == nil {
			resp.Body.Close()
		}
		_, _, _ = nomad.Jobs().Deregister(orderPebbleJob, true, nil)
	}
	cleanup() // leftovers of an aborted run
	t.Cleanup(func() {
		cleanup()
		g.target.SetEnv("CARAVANA_CERT_RESOLVER", "")
		g.target.RestartCaravana(t)
	})

	// 1. Pebble and its DNS, the host pointing nowhere, Caravana with the resolver and Pebble as issuer.
	if _, _, err := nomad.Jobs().Register(orderPebble(pebbleLeaf.PEM(), pebbleLeaf.KeyPEM(t, certstest.PKCS8)), nil); err != nil {
		t.Fatalf("register Pebble: %v", err)
	}
	pebbleClient := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: certstest.Pool(pebbleCA)},
	}}
	waitFor(t, "Pebble's directory to answer on the Mac's localhost:14000", 2*time.Minute, func() bool {
		resp, err := pebbleClient.Get(orderPebbleDir)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	})
	waitFor(t, "challtestsrv to point "+host+" at "+orderUnreachable, 2*time.Minute, func() bool {
		return orderPoint(host, orderUnreachable) == nil
	})
	g.target.SetEnv("CARAVANA_CERT_RESOLVER", "letsencrypt")
	g.target.RestartCaravana(t)
	var settings certsSettings
	_ = json.Unmarshal(send(http.MethodGet, "/v1/settings/certificates", "", http.StatusOK), &settings)
	if settings.IssuerUnavailable == "traefik_outdated" {
		t.Fatal("the lab's Traefik job is older than feature 034: run deploy/dev/lab.sh up")
	}
	// Pebble forgets its accounts when it restarts, and with no key ID this issuer's store file in
	// Traefik (acme-<hash of the server>.json) is the same every run: an earlier run's account would be
	// refused with accountDoesNotExist. The lab's Traefik keeps its stores in /local; only issuers'
	// files are removed, and the new issuer below restarts Traefik's task, which reads none.
	g.removeIssuerStores(t)
	issuer, _ := json.Marshal(map[string]any{"server": orderPebbleDir, "email": "ops@gate42f9.test",
		"caCertificate": string(pebbleCA.PEM())})
	send(http.MethodPut, "/v1/settings/certificates/issuer", string(issuer), http.StatusOK)
	// The new issuer restarts Traefik's task; a router registered before it is back is ordered at its
	// start all the same.

	var d gateDeployment
	_ = json.Unmarshal(send(http.MethodPost, "/v1/apps/"+orderApp+"/deployments", certApp(host), http.StatusAccepted), &d)
	if fin := g.waitFinalOf(t, orderApp, d.ID, 3*time.Minute); fin.Status != "healthy" {
		t.Fatalf("%s: deployment %s", orderApp, fin.Status)
	}

	// 2. The refusal, read from Traefik's log. A pass of the watcher reads it (every 60 s in the lab);
	// listDomains with fresh=true runs one now.
	var row orderDomain
	waitFor(t, host+"'s certificate to say why it was refused", 3*time.Minute, func() bool {
		g.domainRows(t, orderApp, true)
		row = domain()
		return row.refused()
	})
	if e := row.Certificate.LastError; e.Type != "connection" || e.Status != http.StatusBadRequest || e.Message == "" {
		t.Errorf("lastError = %+v, want the ACME problem connection with status 400 and a sentence", *e)
	}
	if row.State != "cert_pending" || row.Certificate.Status != "pending" {
		t.Errorf("row = state %s, certificate %s; want cert_pending, pending", row.State, row.Certificate.Status)
	}
	waitFor(t, "the needs-you item domain_cert_refused", time.Minute, func() bool {
		return strings.Contains(string(send(http.MethodGet, "/v1/attention", "", http.StatusOK)), `"domain_cert_refused"`)
	})

	// 3. DNS fixed, Try again.
	if err := orderPoint(host, "127.0.0.1"); err != nil {
		t.Fatalf("point %s here: %v", host, err)
	}
	traefikBefore := g.traefikStarts(t)
	// An automatic order made while DNS was still wrong (a refusal older than DNS pointing here) holds
	// Try again back for five minutes: every order retries every waiting certificate.
	var ordered orderDomain
	waitFor(t, "Try again to be taken (orders are five minutes apart)", 6*time.Minute, func() bool {
		status, raw := g.send(t, http.MethodPost, "/v1/domains/"+host+"/certificate/order", "")
		bodies = append(bodies, string(raw))
		switch {
		case status == http.StatusAccepted:
			_ = json.Unmarshal(raw, &ordered)
			return true
		case status == http.StatusConflict && strings.Contains(string(raw), `"certificate_order_too_soon"`):
			return false
		}
		t.Fatalf("Try again = %d: %s", status, raw)
		return false
	})
	if ordered.Certificate.OrderedAt == nil || ordered.Certificate.OrderedBy == nil || *ordered.Certificate.OrderedBy != "owner" {
		t.Errorf("the order's answer = %+v, want orderedAt and orderedBy owner", ordered.Certificate)
	}
	isPebble := func(p presented) bool { return strings.Contains(p.Issuer, "Pebble") }
	g.waitPresented(t, host, "a certificate from Pebble after Try again", 2*time.Minute, isPebble)
	if after := g.traefikStarts(t); after != traefikBefore {
		t.Errorf("Traefik's task had restarted %d times before Try again and %d after: the order must not restart it", traefikBefore, after)
	}
	waitFor(t, host+"'s row to forget the refusal", 2*time.Minute, func() bool {
		g.domainRows(t, orderApp, true)
		row = domain()
		return row.Certificate.LastError == nil && row.Certificate.OrderedAt == nil
	})
	waitFor(t, "the needs-you item domain_cert_refused to go", time.Minute, func() bool {
		return !strings.Contains(string(send(http.MethodGet, "/v1/attention", "", http.StatusOK)), `"domain_cert_refused"`)
	})

	// 4. Nothing more to order.
	if raw := send(http.MethodPost, "/v1/domains/"+host+"/certificate/order", "", http.StatusConflict); !strings.Contains(string(raw), `"certificate_present"`) {
		t.Errorf("Try again with Pebble's certificate presented: want certificate_present, got %s", raw)
	}

	// 5. The challenge's token (in the URL of Pebble's error) is nowhere Caravana keeps or answers. A
	// sentence may name the path /.well-known/acme-challenge/, never a token after it.
	challenge := regexp.MustCompile(`acme-challenge/[A-Za-z0-9_-]{16,}`)
	for _, b := range bodies {
		if challenge.MatchString(b) {
			t.Fatalf("an answer holds the challenge's token: %.300s", b)
		}
	}
	if challenge.MatchString(g.target.ServerLog()) {
		t.Error("Caravana's log holds the challenge's token")
	}
	_ = filepath.Walk(g.target.DataDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		data, _ := os.ReadFile(path)
		if challenge.Match(data) {
			t.Errorf("%s holds the challenge's token", path)
		}
		return nil
	})
}

// traefikStarts is how many times Traefik's running task has restarted: a restart adds one.
func (g *gate) traefikStarts(t *testing.T) uint64 {
	t.Helper()
	allocs, _, err := g.target.Nomad.Jobs().Allocations("traefik", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range allocs {
		if a.ClientStatus != "running" {
			continue
		}
		alloc, _, err := g.target.Nomad.Allocations().Info(a.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		if st := alloc.TaskStates["traefik"]; st != nil {
			return st.Restarts
		}
		return 0
	}
	t.Fatal("Traefik has no running allocation")
	return 0
}

// removeIssuerStores deletes the store files of the issuers set in Settings (acme-<hash>.json) in the
// lab's Traefik, never the installer's acme.json.
func (g *gate) removeIssuerStores(t *testing.T) {
	t.Helper()
	allocs, _, err := g.target.Nomad.Jobs().Allocations("traefik", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range allocs {
		if a.ClientStatus != "running" {
			continue
		}
		alloc, _, err := g.target.Nomad.Allocations().Info(a.ID, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.execAlloc(alloc, "traefik", []string{"sh", "-c", "rm -f /local/acme-*.json"}); err != nil {
			t.Fatalf("remove the issuers' store files in Traefik: %v", err)
		}
		return
	}
	t.Fatal("Traefik has no running allocation")
}
