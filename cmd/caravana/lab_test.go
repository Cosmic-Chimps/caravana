package main

// The lab test runs Caravana in-process against the local Nomad lab. It is
// opt-in, so CI never needs the lab:
//
//	deploy/dev/lab.sh up
//	eval "$(deploy/dev/lab.sh env)"
//	CARAVANA_LAB=1 go test ./cmd/caravana -run TestLab -v -timeout 20m
//
// It runs the console steps (console_lab_test.go), then the gate steps in
// gate_test.go. It takes about 12 minutes: the broken deploy only fails at
// Nomad's progress deadline (10 minutes), because Nomad keeps rescheduling
// the unhealthy allocation until then. TestConsoleLab runs the console steps
// alone, in a minute or two.

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/dns"
	"github.com/cosmic-chimps/caravana/internal/dns/dnstest"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
	"github.com/cosmic-chimps/caravana/internal/secrets/bella/bellatest"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// labRunLimit is how long a schedule's run may go in the lab before Caravana
// stops it (SetScheduleLimitForTests). The gate's run of sleep 20 must end on
// its own within it, Caravana's restart included; console-schedules' sleep 180
// is stopped at it.
const labRunLimit = 40 * time.Second

// labEdgeAddress is where the lab's Traefik answers HTTPS; the domain checks handshake with it.
const labEdgeAddress = "127.0.0.1:8443"

// labTraefikMetricsURL is where the lab's Traefik serves its Prometheus numbers
// (deploy/dev/traefik.nomad.hcl publishes its loopback entrypoint on 8088).
const labTraefikMetricsURL = "http://127.0.0.1:8088/metrics"

// labResolver is the DNS side of the domain checks in the lab: the name of the console's host
// (CARAVANA_PUBLIC_URL, when the test environment sets one) answers 203.0.113.1, elsewhere.test
// answers 203.0.113.9 (a domain that points somewhere else), every other name is not found
// (NXDOMAIN, so *.invalid is), and *.localhost never reaches it: the edge package answers
// loopback for it. The TLS side stays the real dialer, against the lab's real Traefik.
func labResolver() edgetest.FakeResolver {
	hosts := map[string][]string{"elsewhere.test": {"203.0.113.9"}}
	if u, err := url.Parse(os.Getenv("CARAVANA_PUBLIC_URL")); err == nil && u.Hostname() != "" {
		hosts[u.Hostname()] = []string{"203.0.113.1"}
	}
	return edgetest.FakeResolver{Hosts: hosts}
}

// labEnv is Caravana running in-process next to the lab.
type labEnv struct {
	target gateTarget // what the gate steps need
	nomad  *api.Client
}

// startLab skips unless CARAVANA_LAB=1, then starts Caravana in-process with
// the webhook-only listener, makes the admin and an API token, and returns
// where everything is.
func startLab(t *testing.T) labEnv {
	t.Helper()
	if os.Getenv("CARAVANA_LAB") != "1" {
		t.Skip("set CARAVANA_LAB=1 (and NOMAD_ADDR/NOMAD_TOKEN from deploy/dev/lab.sh env) to run against the lab")
	}
	nomadAddr, token := os.Getenv("NOMAD_ADDR"), os.Getenv("NOMAD_TOKEN")
	if nomadAddr == "" {
		t.Fatal("NOMAD_ADDR is empty; run: eval \"$(deploy/dev/lab.sh env)\"")
	}
	nomad, err := deploy.NewNomadClient(nomadAddr, token)
	if err != nil {
		t.Fatal(err)
	}

	// Caravana itself, in-process, with the webhook-only listener. It gets the
	// scoped token, as on the host; the test's own client keeps the lab's
	// management token for its checks.
	scoped := labCaravanaToken(t, nomad)
	// Caravana runs on the Mac here, not on the lab VM: the host's OS files (apt's history, the reboot
	// marker) come from a folder the console-ops steps write into (feature 027).
	hostRoot := labHostRoot(t)
	// The release check asks this stand-in for the releases API (feature 027 page 3), and pro is a recorded answer.
	release := newLabRelease(t)
	// A fake Bella Baxter on loopback, which the in-process Caravana reaches like a real one (feature 037).
	bella := bellatest.New()
	t.Cleanup(bella.Close)
	// A fake Cloudflare on loopback, which the in-process Caravana's DNS provider reaches like the real
	// one (feature 048). It accepts no token until a step sets one with SetToken.
	cloudflare := dnstest.NewServer(t, "lab-no-token")
	// envOverride holds what a step sets with gateTarget.SetEnv; Caravana reads it at its next start.
	var (
		envMu       sync.Mutex
		envOverride = map[string]string{}
	)
	// s3Routes sends an S3 endpoint's address (host:port) to another one for the in-process Caravana's own
	// bucket calls (feature 064): the gate's bucket listens at the node's address inside the lab VM, which
	// the copies reach and this process, on the Mac, doesn't (research R4). The request and its Host header
	// stay as they are, so the signature holds.
	var (
		s3Mu     sync.Mutex
		s3Routes = map[string]string{}
	)
	s3Client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			s3Mu.Lock()
			if to, ok := s3Routes[addr]; ok {
				addr = to
			}
			s3Mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		}},
	}
	getenv := func(key string) string {
		envMu.Lock()
		v, ok := envOverride[key]
		envMu.Unlock()
		if ok {
			return v
		}
		if key == "NOMAD_TOKEN" {
			return scoped
		}
		if key == "CARAVANA_NOTIFY_RESOLVE_AFTER" {
			// The console-notifications step waits for "resolved"; the default is 5 minutes.
			return "10s"
		}
		if key == "CARAVANA_HOST_ROOT" {
			return hostRoot
		}
		if key == "CARAVANA_EDGE_ADDRESS" {
			// Traefik's HTTPS entrypoint in the lab is published on 8443, not 443 (feature 023).
			return labEdgeAddress
		}
		if v := os.Getenv(key); v != "" {
			return v
		}
		switch key {
		case "CARAVANA_TRAEFIK_METRICS_URL":
			// The lab's Traefik serves its numbers on 8088, not the installer's 8081 (feature 025).
			return labTraefikMetricsURL
		case "CARAVANA_DOCKER_ROOT":
			// The lab VM's Docker root (docker info), the installer's default too.
			return "/var/lib/docker"
		}
		return ""
	}
	// The schedules' clock looks every 5 s instead of 10, the watcher every 2
	// s, and every run stops after labRunLimit instead of its schedule's 5
	// minutes or more, so the schedules steps take seconds (research R8).
	// current is the running service, for the steps that change a setting while
	// it runs (RestartCaravana makes a new one).
	var (
		currentMu sync.Mutex
		current   *service.Service
	)
	serviceHook = func(svc *service.Service) {
		currentMu.Lock()
		current = svc
		currentMu.Unlock()
		// The sampler ticks every 10 s instead of every minute, so the
		// monitoring steps see rows in seconds (feature 025).
		svc.SetMetricsSampleGap(10 * time.Second)
		svc.SetScheduleScanGap(5 * time.Second)
		// The backup and restore clock looks every 10 s instead of 30, so a scheduled
		// restore starts within seconds of its slot (feature 036).
		svc.SetBackupScanGap(10 * time.Second)
		svc.SetScheduleLimitForTests(labRunLimit)
		// The preview reaper looks every 10 s instead of every 5 minutes, so the previews step sees
		// an expired preview closed in seconds (feature 049); no preview expires by itself in a day.
		svc.SetPreviewReapGap(10 * time.Second)
		// The domain checks: fake DNS, the real handshake with Traefik, and the watcher's gaps
		// short enough for the steps (60 s while nobody looks, 10 s while a page is open).
		svc.SetEdge(labResolver(), edge.TLSDialer{})
		svc.SetDomainWatchGaps(60*time.Second, 10*time.Second)
		// A development build makes no release request: the lab runs a release's number, asks the
		// stand-in every 30 s and reads package names from a recorded pro answer (feature 027 page 3).
		svc.SetVersion(labCurrentVersion)
		svc.SetReleaseURL(release.URL + "/repos/x/releases/latest")
		svc.SetReleasePinURLs(release.URL+"/download", release.URL+"/raw")
		svc.SetReleaseCheckGap(labReleaseGap)
		svc.SetProRunner(labPro{})
		// DNS zones are Cloudflare's, and Cloudflare is the fake above (feature 048).
		svc.SetDNSProviders(dns.CloudflareFactory(cloudflare.URL))
		// The S3 calls of a static site's archive go through s3Routes (feature 064).
		svc.SetS3HTTPClientForTests(s3Client)
	}
	t.Cleanup(func() { serviceHook = nil })

	addr, hookAddr, dataDir := freeAddr(t), freeAddr(t), t.TempDir()
	args := []string{"-listen", addr, "-webhook-listen", hookAddr, "-data-dir", dataDir}
	stderr := &syncBuffer{} // kept across restarts: the steps search it for what must never be logged
	var (
		cancel context.CancelFunc
		exit   chan int
	)
	// start runs Caravana on the data directory; stop ends it and checks it
	// ended cleanly. RestartCaravana is the two.
	start := func(t *testing.T) {
		ctx, stopIt := context.WithCancel(context.Background())
		done := make(chan int, 1)
		cancel, exit = stopIt, done
		go func() { done <- runServer(ctx, args, getenv, stderr) }()
		waitHealthy(t, "http://"+addr)
	}
	stop := func(t *testing.T) {
		cancel()
		if code := <-exit; code != 0 {
			t.Errorf("caravana exited %d; stderr:\n%s", code, stderr.String())
		}
	}
	start(t)
	t.Cleanup(func() { stop(t) })
	ctx := context.Background()

	return labEnv{
		nomad: nomad,
		target: gateTarget{
			API:      "http://" + addr,
			APIToken: labAPIToken(t, ctx, dataDir),
			Webhook:  "http://" + hookAddr,
			// The lab runs Caravana with its webhook-only listener.
			WebhookOnly: true,
			AppHost:     "whoami.localhost",
			AppURL:      "https://whoami.localhost:8443/",
			App:         labClient,
			Nomad:       nomad,
			RestartNomad: func(t *testing.T) {
				t.Helper()
				out, err := exec.Command("limactl", "shell", "--workdir", "/", "caravana-lab",
					"sudo", "systemctl", "restart", "nomad").CombinedOutput()
				if err != nil {
					t.Fatalf("restart the lab's Nomad agent: %v: %s", err, out)
				}
				waitFor(t, "the lab's Nomad agent to answer again", 2*time.Minute, func() bool {
					_, err := nomad.Agent().Self()
					return err == nil
				})
				time.Sleep(10 * time.Second) // the client restores its allocations
			},
			RestartCaravana: func(t *testing.T) {
				t.Helper()
				stop(t)
				start(t)
			},
			WhileCaravanaStopped: func(t *testing.T, during func()) {
				t.Helper()
				stop(t)
				defer start(t)
				during()
			},
			RouteS3: func(from, to string) {
				s3Mu.Lock()
				defer s3Mu.Unlock()
				if to == "" {
					delete(s3Routes, from)
					return
				}
				s3Routes[from] = to
			},
			SetEnv: func(key, value string) {
				envMu.Lock()
				defer envMu.Unlock()
				if value == "" {
					delete(envOverride, key)
					return
				}
				envOverride[key] = value
			},
			ServerLog: stderr.String,
			DataDir:   dataDir,
			HostRoot:  hostRoot,
			Release:   release,
			Bella:     bella,
			DNS:       cloudflare,
			SetScheduleLimit: func(d time.Duration) {
				currentMu.Lock()
				defer currentMu.Unlock()
				current.SetScheduleLimitForTests(d)
			},
			RunDailyScans: func(ctx context.Context) error {
				currentMu.Lock()
				defer currentMu.Unlock()
				return current.RunDailyScansForTests(ctx)
			},
			SetPreviewExpiry: func(d time.Duration) {
				currentMu.Lock()
				defer currentMu.Unlock()
				current.SetPreviewExpiryForTests(d)
			},
			DropFinding: func(ctx context.Context, image, advisory string) (int, error) {
				currentMu.Lock()
				defer currentMu.Unlock()
				return current.DropFindingForTests(ctx, image, advisory)
			},
			SetTraefikMetricsURL: func(u string) {
				currentMu.Lock()
				defer currentMu.Unlock()
				current.SetTraefikMetricsURL(u)
			},
		},
	}
}

// TestLab runs the console steps (console_lab_test.go), then the gate steps,
// against the lab.
func TestLab(t *testing.T) {
	env := startLab(t)
	if !t.Run("console", func(t *testing.T) { runConsole(t, env.target, labEmail, labPassword) }) {
		return // the gate starts from a clean whoami; a broken console is worth knowing first
	}
	runGate(t, env.target)
}

// TestConsoleLab runs only the console steps, which take a minute or two
// instead of TestLab's twelve.
func TestConsoleLab(t *testing.T) {
	env := startLab(t)
	runConsole(t, env.target, labEmail, labPassword)
}

// labCaravanaToken does what deploy/install/install.sh does on the host: it applies
// the policy in deploy/install/caravana-policy.hcl as "caravana" and makes a client
// token with only that policy, deleted when the test ends. Every lab run thus
// checks the current policy file, so a missing capability fails here and not
// first on a real host.
func labCaravanaToken(t *testing.T, nomad *api.Client) string {
	t.Helper()
	rules, err := os.ReadFile("../../deploy/install/caravana-policy.hcl")
	if err != nil {
		t.Fatal(err)
	}
	policy := &api.ACLPolicy{
		Name:        "caravana",
		Description: "Caravana registers jobs and follows deployments",
		Rules:       string(rules),
	}
	if _, err := nomad.ACLPolicies().Upsert(policy, nil); err != nil {
		t.Fatalf("apply the caravana policy (does NOMAD_TOKEN hold the lab's management token?): %v", err)
	}
	token, _, err := nomad.ACLTokens().Create(&api.ACLToken{
		Name:     "caravana-lab-test",
		Type:     "client",
		Policies: []string{"caravana"},
	}, nil)
	if err != nil {
		t.Fatalf("create the scoped token: %v", err)
	}
	t.Cleanup(func() { _, _ = nomad.ACLTokens().Delete(token.AccessorID, nil) })
	return token.SecretID
}

// The admin the lab test creates, as the owner would on the host.
const (
	labEmail    = "lab@example.com"
	labPassword = "a lab password, long enough"
)

// labAPIToken does what the owner does on the host, in-process and while the
// server holds the data directory (which exercises the CLI's shared open):
// create the admin, with the password from a pipe, and an API token named lab.
// It returns the token.
func labAPIToken(t *testing.T, ctx context.Context, dataDir string) string {
	t.Helper()
	var out, errOut bytes.Buffer
	args := func(command ...string) []string { return append(command, "-data-dir", dataDir) }

	code := runAdmin(ctx, args("init", "--email", labEmail), os.Getenv,
		strings.NewReader(labPassword+"\n"), &out, &errOut)
	if code != 0 {
		t.Fatalf("caravana admin init exited %d: %s", code, errOut.String())
	}
	out.Reset()
	errOut.Reset()
	code = runAdmin(ctx, args("create-token", "--name", "lab"), os.Getenv, strings.NewReader(""), &out, &errOut)
	if code != 0 {
		t.Fatalf("caravana admin create-token exited %d: %s", code, errOut.String())
	}
	return strings.TrimSpace(out.String())
}

func waitHealthy(t *testing.T, base string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(base + "/v1/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("caravana not healthy: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// labClient reaches https://whoami.localhost:8443 through the lab's port on
// 127.0.0.1, with Traefik's self-signed certificate.
var labClient = &http.Client{
	Timeout: 3 * time.Second,
	Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, ServerName: "whoami.localhost"}, // the lab's cert is self-signed
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:8443")
		},
	},
}
