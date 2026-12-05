package main

// The static-site gate step (feature 064, specs/064-static-sites/plan.md D1 and the research R1 to R4): an HTML
// file or an archive uploaded through the API becomes an app that Caddy serves, from an archive kept in the
// backup destination's bucket and fetched by the copy's own prestart task. It is in its own file only because
// gate_test.go is long; runGate lists it before the steps that start the bucket, so that its first check (no
// backup destination yet) still has the empty installation the lab starts with.

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

const (
	// siteForwardPort is where the forwarder listens in the lab VM: a socket the guest listens on, which
	// Lima forwards to the Mac's 127.0.0.1 (research R4).
	siteForwardPort = 19000
	siteBucketPort  = 9000
)

// gateSiteDeployment is a deployment as deploySite and deployApp answer it, with the site it serves and the Team-only
// passwords the answer carries once.
type gateSiteDeployment struct {
	gateDeployment
	Site *struct {
		Archive string `json:"archive"`
		Size    int64  `json:"size"`
		Files   int    `json:"files"`
	} `json:"site"`
	TeamPasswords map[string]string `json:"teamPasswords"`
}

// nodeIP is the first node's address, where the gate's bucket listens (the same address startBucket uses).
func (g *gate) nodeIP(t *testing.T) string {
	t.Helper()
	nodes, _, err := g.target.Nomad.Nodes().List(nil)
	if err != nil || len(nodes) == 0 {
		t.Fatalf("list nodes: %v", err)
	}
	node, _, err := g.target.Nomad.Nodes().Info(nodes[0].ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	return node.Attributes["unique.network.ip-address"]
}

// gateForwardJob is a host-network socat in the lab VM that listens on siteForwardPort and forwards to the bucket at
// the node's address. The bucket's port is a Nomad bridge mapping (a DNAT rule, no listening socket), which Lima
// doesn't forward to the Mac; this one is a plain listening socket, which it does.
func gateForwardJob(nodeIP string) *api.Job {
	return &api.Job{
		ID: new("gate-s3-forward"), Name: new("gate-s3-forward"), Type: new("service"), Datacenters: []string{"*"},
		TaskGroups: []*api.TaskGroup{{
			Name:     new("fwd"),
			Networks: []*api.NetworkResource{{Mode: "host", ReservedPorts: []api.Port{{Label: "fwd", Value: siteForwardPort}}}},
			Tasks: []*api.Task{{
				Name: "socat", Driver: "docker",
				Config: map[string]any{
					"image": "alpine/socat:latest",
					// The group's host mode alone leaves the container on Docker's bridge (044's research R5).
					"network_mode": "host",
					"args": []string{
						fmt.Sprintf("TCP-LISTEN:%d,fork,reuseaddr", siteForwardPort),
						fmt.Sprintf("TCP:%s:%d", nodeIP, siteBucketPort),
					},
				},
				Resources: &api.Resources{CPU: new(50), MemoryMB: new(32)},
			}},
		}},
	}
}

// routeBucketToTheMac makes the in-process Caravana reach the gate's bucket in the lab (research R4): it records what
// the Mac sees of the bucket's address (the observation R4 states), starts the forwarder and routes the node's
// bucket address to it. A real host's Caravana runs next to the bucket, so there RouteS3 is nil and nothing is done.
func (g *gate) routeBucketToTheMac(t *testing.T) {
	t.Helper()
	if g.target.RouteS3 == nil {
		return
	}
	nodeIP := g.nodeIP(t)
	t.Logf("R4: from the test process, %s:%d is open=%v and 127.0.0.1:%d is open=%v",
		nodeIP, siteBucketPort, portOpen(nodeIP, siteBucketPort), siteBucketPort, portOpen("127.0.0.1", siteBucketPort))

	nomad := g.target.Nomad
	if _, _, err := nomad.Jobs().Register(gateForwardJob(nodeIP), nil); err != nil {
		t.Fatalf("register the forwarder job: %v", err)
	}
	t.Cleanup(func() { _, _, _ = nomad.Jobs().Deregister("gate-s3-forward", true, nil) })
	if !waitUntil(3*time.Minute, func() bool {
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/", siteForwardPort))
		if err != nil {
			return false
		}
		resp.Body.Close()
		return true // any HTTP answer: the bucket refuses an unsigned request, and that comes through the forwarder
	}) {
		t.Fatalf("the forwarder didn't answer on 127.0.0.1:%d within 3 minutes; the job:\n%s", siteForwardPort, g.describeJob("gate-s3-forward"))
	}
	from := fmt.Sprintf("%s:%d", nodeIP, siteBucketPort)
	g.target.RouteS3(from, fmt.Sprintf("127.0.0.1:%d", siteForwardPort))
	t.Cleanup(func() { g.target.RouteS3(from, "") })
}

// describeJob says where each copy of a job stands and what its tasks reported, for a failure message.
func (g *gate) describeJob(jobID string) string {
	allocs, _, err := g.target.Nomad.Jobs().Allocations(jobID, true, nil)
	if err != nil {
		return err.Error()
	}
	var b strings.Builder
	for _, a := range allocs {
		fmt.Fprintf(&b, "alloc %s client=%s desired=%s\n", a.ID[:8], a.ClientStatus, a.DesiredStatus)
		full, _, err := g.target.Nomad.Allocations().Info(a.ID, nil)
		if err != nil {
			continue
		}
		for name, ts := range full.TaskStates {
			fmt.Fprintf(&b, "  task %s state=%s failed=%v\n", name, ts.State, ts.Failed)
			for _, e := range ts.Events {
				fmt.Fprintf(&b, "    %s: %s\n", e.Type, e.DisplayMessage)
			}
		}
	}
	return b.String()
}

// siteGet calls https://host<path> the way a browser would reach the node (hostStatus: the lab's port 8443 on
// 127.0.0.1, or the host's public IP on 443, with host as the server name), with optional basic-auth credentials and
// Accept-Encoding, and without following a redirect or decoding a compressed body. It never puts the credentials in
// its error.
func (g *gate) siteGet(host, path, user, pass, acceptEncoding string) (int, http.Header, string, error) {
	addr, base := "127.0.0.1:8443", "https://"+host+":8443"
	if g.target.Public != nil {
		addr, base = net.JoinHostPort(g.target.Public.IP, "443"), "https://"+host
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:    &tls.Config{InsecureSkipVerify: true, ServerName: host}, // routing only, as in hostStatus
			DisableCompression: true,
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, addr)
			},
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		return 0, nil, "", err
	}
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	if acceptEncoding != "" {
		req.Header.Set("Accept-Encoding", acceptEncoding)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, "", fmt.Errorf("GET https://%s%s: %w", host, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, resp.Header, string(raw), nil
}

// waitSite waits for GET path to answer want (and, when contains isn't empty, a body holding it) and returns the
// headers and the body. Credentials are optional.
func (g *gate) waitSite(t *testing.T, host, path, user, pass string, want int, contains string, within time.Duration) (http.Header, string) {
	t.Helper()
	var status int
	var header http.Header
	var body string
	var lastErr error
	if !waitUntil(within, func() bool {
		status, header, body, lastErr = g.siteGet(host, path, user, pass, "")
		return lastErr == nil && status == want && strings.Contains(body, contains)
	}) {
		t.Fatalf("GET https://%s%s didn't answer %d with %q within %v (last status %d, error %v, body %.200q)",
			host, path, want, contains, within, status, lastErr, body)
	}
	return header, body
}

// putSite sends the upload of a static site: PUT /v1/apps/{id}/site with the gate's token. query is "" or "k=v&..."
// and headers are name, value pairs. It returns the status and the body.
func (g *gate) putSite(t *testing.T, id, contentType string, body []byte, query string, headers ...string) (int, []byte) {
	t.Helper()
	path := "/v1/apps/" + id + "/site"
	if query != "" {
		path += "?" + query
	}
	req, err := http.NewRequest(http.MethodPut, g.target.API+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Authorization", "Bearer "+g.target.APIToken)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := g.client().Do(req)
	if err != nil {
		t.Fatalf("PUT %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// siteDeployment decodes a deployment answer. A refusal's body is not one: the caller checks the status first and
// gets a zero deployment.
func siteDeployment(t *testing.T, raw []byte) gateSiteDeployment {
	t.Helper()
	var d gateSiteDeployment
	_ = json.Unmarshal(raw, &d)
	return d
}

// siteZip makes a zip of name → content.
func siteZip(t *testing.T, files [][2]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// siteTarGz makes a tar.gz with one regular file and a symbolic link.
func siteTarGz(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	page := []byte("<html>x</html>")
	if err := tw.WriteHeader(&tar.Header{Name: "index.html", Mode: 0o644, Size: int64(len(page)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write(page)
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// siteRunning is the running copy of a job, with its tasks' states.
func (g *gate) siteRunning(jobID string) (*api.Allocation, bool) {
	allocs, _, err := g.target.Nomad.Jobs().Allocations(jobID, false, nil)
	if err != nil {
		return nil, false
	}
	for _, a := range allocs {
		if a.ClientStatus != "running" || a.DesiredStatus != "run" {
			continue
		}
		full, _, err := g.target.Nomad.Allocations().Info(a.ID, nil)
		if err == nil {
			return full, true
		}
	}
	return nil, false
}

// siteStderr is what the caravana-site task wrote on stderr, across every copy the job has had.
func (g *gate) siteStderr(jobID string) string {
	allocs, _, err := g.target.Nomad.Jobs().Allocations(jobID, true, nil)
	if err != nil {
		return ""
	}
	var out strings.Builder
	for _, a := range allocs {
		full, _, err := g.target.Nomad.Allocations().Info(a.ID, nil)
		if err != nil {
			continue
		}
		rc, err := g.target.Nomad.AllocFS().Cat(full, "alloc/logs/caravana-site.stderr.0", nil)
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 64<<10))
		rc.Close()
		out.Write(b)
	}
	return out.String()
}

// staticSiteStep, in the order it checks:
//  1. with no backup destination, an upload is 409 no_backup_destination and makes no app;
//  2. a single HTML file is uploaded to a new app (If-None-Match: *) with ?domain= (a value that isn't a host name is
//     400 on the field domain first), its archive is in the bucket under _sites/<app>/, it is healthy, and Traefik
//     serves the file at the domain, compressed with Accept-Encoding, 404 for a missing path, 200 on the health path
//     (R1);
//  3. a zip with a top folder, a subfolder, a stylesheet and a 404.html: the folder is unwrapped, /sub/ and the
//     stylesheet are served, a missing path is the 404.html with status 404;
//  4. the same files with ?singlePage=true: the archive is the same, an unknown path serves index.html and real
//     files still serve themselves;
//  5. a rollback to the deployment of step 2 serves the first page again;
//  6. refusals: a zip entry that climbs out, a tar.gz symlink, an upload over 50 MB (each leaves the deployments as
//     they were);
//  7. a copy restarted while Caravana is stopped runs the prestart task again and serves (R3);
//  8. Team only on the domain: 401 without the password, 200 with it;
//  9. a corrupted and then a missing archive fail the prestart task with a line naming the step and no key (R2);
//  10. the destination's key is in no job, export, answer, log or SQLite file; the app's delete empties its folder.
func (g *gate) staticSiteStep(t *testing.T) {
	const id = "gate064"
	host := g.extraHost("gate064")
	secret := "gate-" + g.run // startBucket's secret key
	nomad := g.target.Nomad
	folder := "/data/backups/gate/_sites/" + id + "/"
	var seen []string
	rec := func(raw []byte) { seen = append(seen, string(raw)) }

	remove := func() {
		if resp, err := g.apiRequest(http.MethodDelete, "/v1/apps/"+id, "", ""); err == nil {
			resp.Body.Close()
		}
	}
	remove() // a leftover from an aborted run, if any
	waitFor(t, id+"'s Nomad job to be gone", time.Minute, func() bool {
		_, _, err := nomad.Jobs().Info(id, nil)
		return err != nil && strings.Contains(err.Error(), "404")
	})
	t.Cleanup(remove)

	page := func(sentinel string) []byte {
		// Over Caddy's 512 bytes, so encode has something to compress.
		return []byte("<!doctype html><html><body><h1>" + sentinel + "</h1><!-- " + strings.Repeat("padding ", 400) + "--></body></html>")
	}
	one, two, sub, notFound := "site064-one-"+g.run, "site064-two-"+g.run, "site064-sub-"+g.run, "site064-notfound-"+g.run

	// 1. No backup destination: the refusal in the site's own words, and no app.
	var dests []struct{ Name string }
	g.getJSON(t, "/v1/backups/destinations", &dests)
	if len(dests) == 0 {
		status, raw := g.putSite(t, id, "text/html", page(one), "", "If-None-Match", "*")
		rec(raw)
		var e struct {
			Error struct{ Code, Message string }
		}
		_ = json.Unmarshal(raw, &e)
		if status != http.StatusConflict || e.Error.Code != "no_backup_destination" || !strings.Contains(e.Error.Message, "static site") {
			t.Fatalf("PUT site with no destination = %d %s, want 409 no_backup_destination naming the site", status, raw)
		}
		if status, _ := g.send(t, http.MethodGet, "/v1/apps/"+id, ""); status != http.StatusNotFound {
			t.Fatalf("the refused upload made app %s (GET = %d)", id, status)
		}
	} else {
		t.Logf("the installation already has %d backup destination(s): the no-destination refusal is not checked here", len(dests))
	}

	g.startBucket(t)
	g.routeBucketToTheMac(t)

	// 2. One HTML file, made with its address (?domain=). A value that isn't a host name is refused at the field first.
	status, raw := g.putSite(t, id, "text/html", page(one), "domain=not%20a%20host", "If-None-Match", "*")
	rec(raw)
	if status != http.StatusBadRequest || !strings.Contains(string(raw), `"field":"domain"`) {
		t.Fatalf("PUT site with a domain that isn't a host name = %d %s, want 400 on the field domain", status, raw)
	}
	status, raw = g.putSite(t, id, "text/html", page(one), "domain="+url.QueryEscape(host), "If-None-Match", "*")
	rec(raw)
	d1 := siteDeployment(t, raw)
	if status != http.StatusAccepted || d1.ID == "" || d1.Site == nil || d1.Site.Files != 1 {
		t.Fatalf("PUT site (one HTML file) = %d %s, want 202 with a deployment of a one-file site", status, raw)
	}
	if final := g.waitFinalOf(t, id, d1.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the first site deployment ended %s: %s", final.Status, final.Error)
	}
	if listed, err := g.bucketList(folder); err != nil || !strings.Contains(listed, d1.Site.Archive+".tar.gz") {
		t.Fatalf("the bucket's %s holds %q (%v), want %s.tar.gz", folder, listed, err, d1.Site.Archive)
	}

	// deployApp changes the domain's options later (step 8), carrying the stored app back (plan, phase B).
	type record struct {
		App      map[string]any `json:"app"`
		Revision string         `json:"revision"`
	}
	redeployWithDomain := func(teamOnly bool) gateSiteDeployment {
		t.Helper()
		var r record
		g.getJSON(t, "/v1/apps/"+id, &r)
		domain := map[string]any{"host": host, "port": "http"}
		if teamOnly {
			domain["teamOnly"] = true
		}
		services := r.App["services"].([]any)
		services[0].(map[string]any)["domains"] = []any{domain}
		body, _ := json.Marshal(r.App)
		st, raw := g.send(t, http.MethodPost, "/v1/apps/"+id+"/deployments", string(body), "If-Match", `"`+r.Revision+`"`)
		d := siteDeployment(t, raw)
		if st != http.StatusAccepted || d.ID == "" {
			t.Fatalf("deployApp with the domain = %d: %.300s", st, redact(string(raw), d.TeamPasswords))
		}
		rec([]byte(redact(string(raw), d.TeamPasswords)))
		if final := g.waitFinalOf(t, id, d.ID, 5*time.Minute); final.Status != "healthy" {
			t.Fatalf("deployment %s ended %s: %s", d.ID, final.Status, final.Error)
		}
		return d
	}

	header, _ := g.waitSite(t, host, "/", "", "", http.StatusOK, one, 90*time.Second)
	if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("GET / has Content-Type %q, want text/html", ct)
	}
	if _, h, _, err := g.siteGet(host, "/", "", "", "gzip"); err != nil || h.Get("Content-Encoding") != "gzip" {
		t.Errorf("GET / with Accept-Encoding: gzip has Content-Encoding %q (%v), want gzip", h.Get("Content-Encoding"), err)
	}
	if status, _, body, err := g.siteGet(host, "/nope", "", "", ""); err != nil || status != http.StatusNotFound {
		t.Errorf("GET /nope = %d (%v), want 404", status, err)
	} else if strings.Contains(body, one) {
		t.Errorf("GET /nope served the home page, want a bare 404")
	}
	if status, _, _, err := g.siteGet(host, "/.well-known/caravana-health", "", "", ""); err != nil || status != http.StatusOK {
		t.Errorf("GET the health path = %d (%v), want 200", status, err)
	}

	// 3. A zip: a top folder, a subfolder, a stylesheet and a 404.html.
	site2 := siteZip(t, [][2]string{
		{"dist/index.html", string(page(two))},
		{"dist/sub/index.html", "<html><body>" + sub + "</body></html>"},
		{"dist/assets/app.css", "body { color: #123456 }"},
		{"dist/404.html", "<html><body>" + notFound + "</body></html>"},
	})
	status, raw = g.putSite(t, id, "application/zip", site2, "")
	rec(raw)
	d2 := siteDeployment(t, raw)
	if status != http.StatusAccepted || d2.Site == nil || d2.Site.Files != 4 {
		t.Fatalf("PUT site (zip) = %d %s, want 202 with a four-file site (the top folder unwrapped)", status, raw)
	}
	if final := g.waitFinalOf(t, id, d2.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the zip's deployment ended %s: %s", final.Status, final.Error)
	}
	g.waitSite(t, host, "/", "", "", http.StatusOK, two, 90*time.Second)
	g.waitSite(t, host, "/sub/", "", "", http.StatusOK, sub, time.Minute)
	if header, _ := g.waitSite(t, host, "/assets/app.css", "", "", http.StatusOK, "#123456", time.Minute); !strings.HasPrefix(header.Get("Content-Type"), "text/css") {
		t.Errorf("GET /assets/app.css has Content-Type %q, want text/css", header.Get("Content-Type"))
	}
	g.waitSite(t, host, "/missing/page", "", "", http.StatusNotFound, notFound, time.Minute)
	if listed, err := g.bucketList(folder); err != nil || !strings.Contains(listed, d2.Site.Archive+".tar.gz") || !strings.Contains(listed, d1.Site.Archive+".tar.gz") {
		t.Errorf("the bucket's %s holds %q (%v), want both archives", folder, listed, err)
	}

	// 4. The same files as a single-page app: the same archive, a new Caddyfile.
	status, raw = g.putSite(t, id, "application/zip", site2, "singlePage=true")
	rec(raw)
	d3 := siteDeployment(t, raw)
	if status != http.StatusAccepted || d3.Site == nil || d3.Site.Archive != d2.Site.Archive {
		t.Fatalf("PUT site ?singlePage=true = %d %s, want 202 with the archive of step 3 (%s)", status, raw, d2.Site.Archive)
	}
	if final := g.waitFinalOf(t, id, d3.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the single-page deployment ended %s: %s", final.Status, final.Error)
	}
	g.waitSite(t, host, "/deep/unknown/path", "", "", http.StatusOK, two, time.Minute)
	g.waitSite(t, host, "/sub/", "", "", http.StatusOK, sub, time.Minute)
	g.waitSite(t, host, "/assets/app.css", "", "", http.StatusOK, "#123456", time.Minute)
	if status, _, _, err := g.siteGet(host, "/.well-known/caravana-health", "", "", ""); err != nil || status != http.StatusOK {
		t.Errorf("single-page: GET the health path = %d (%v), want 200", status, err)
	}

	// 5. Roll back to the deployment of step 2 (it has the domain): the first page, and no single-page fallback.
	st, raw := g.send(t, http.MethodPost, "/v1/apps/"+id+"/deployments/"+d1.ID+"/redeploy", "")
	rec(raw)
	rb := siteDeployment(t, raw)
	if st != http.StatusAccepted || rb.ID == "" {
		t.Fatalf("redeploy %s = %d %s, want 202", d1.ID, st, raw)
	}
	if final := g.waitFinalOf(t, id, rb.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the rollback ended %s: %s", final.Status, final.Error)
	}
	g.waitSite(t, host, "/", "", "", http.StatusOK, one, 90*time.Second)
	// Until the old copies are gone Traefik may still send a request to one of them.
	if _, body := g.waitSite(t, host, "/sub/", "", "", http.StatusNotFound, "", 90*time.Second); strings.Contains(body, one) {
		t.Errorf("after the rollback GET /sub/ served the home page, want a bare 404 (the first site has no sub/ and isn't single-page)")
	}

	// 6. Refusals, each leaving the deployments as they were.
	count := func() int {
		var list struct {
			Deployments []gateDeployment `json:"deployments"`
		}
		g.getJSON(t, "/v1/apps/"+id+"/deployments", &list)
		return len(list.Deployments)
	}
	before := count()
	refused := func(what, contentType string, body []byte, wantStatus int, wantCode, wantInMessage string) {
		t.Helper()
		status, raw := g.putSite(t, id, contentType, body, "")
		rec(raw)
		var e struct {
			Error struct{ Code, Message, Field string }
		}
		_ = json.Unmarshal(raw, &e)
		if status != wantStatus || e.Error.Code != wantCode || !strings.Contains(e.Error.Message, wantInMessage) {
			t.Errorf("%s: PUT site = %d %s, want %d %s naming %q", what, status, raw, wantStatus, wantCode, wantInMessage)
		}
		if wantCode == "site_refused" && e.Error.Field != "site" {
			t.Errorf("%s: the error's field is %q, want site", what, e.Error.Field)
		}
	}
	refused("a zip entry that climbs out", "application/zip",
		siteZip(t, [][2]string{{"index.html", "<html></html>"}, {"../evil.txt", "x"}}), http.StatusUnprocessableEntity, "site_refused", "../evil.txt")
	refused("a symlink in a tar.gz", "application/gzip", siteTarGz(t), http.StatusUnprocessableEntity, "site_refused", "link")
	refused("an upload over 50 MB", "application/octet-stream", bytes.Repeat([]byte{0}, 51<<20), http.StatusRequestEntityTooLarge, "site_too_large", "50 MB")
	if after := count(); after != before {
		t.Errorf("the refused uploads left %d deployments, want the %d there were", after, before)
	}

	// 7. A copy restarted while Caravana is stopped: the prestart task fetches the archive again and Caddy serves.
	if g.target.WhileCaravanaStopped != nil {
		g.target.WhileCaravanaStopped(t, func() {
			alloc, ok := g.siteRunning(id)
			if !ok {
				t.Fatal("the site has no running copy to restart")
			}
			started := func(a *api.Allocation, task string) int {
				n := 0
				if ts := a.TaskStates[task]; ts != nil {
					for _, e := range ts.Events {
						if e.Type == api.TaskStarted {
							n++
						}
					}
				}
				return n
			}
			prestartBefore, webBefore := started(alloc, nomadjob.SiteTaskName), started(alloc, "web")
			if err := nomad.Allocations().RestartAllTasks(alloc, nil); err != nil {
				t.Fatalf("restart the copy: %v", err)
			}
			if !waitUntil(3*time.Minute, func() bool {
				a, ok := g.siteRunning(id)
				if !ok || a.ID != alloc.ID {
					return false
				}
				prestart, web := a.TaskStates[nomadjob.SiteTaskName], a.TaskStates["web"]
				return prestart != nil && !prestart.Failed && started(a, nomadjob.SiteTaskName) > prestartBefore &&
					web != nil && web.State == "running" && started(a, "web") > webBefore
			}) {
				t.Fatalf("the copy didn't run its prestart task and then web again after the restart; the job:\n%s", g.describeJob(id))
			}
			g.waitSite(t, host, "/", "", "", http.StatusOK, one, 2*time.Minute)
		})
	} else {
		t.Log("Caravana can't be stopped here: the restart while it is down is not checked")
	}

	// 8. Team only.
	teamDeployment := redeployWithDomain(true)
	password := teamDeployment.TeamPasswords[host]
	if len(teamDeployment.TeamPasswords) != 1 || password == "" {
		t.Fatalf("the Team-only deploy answer has %d teamPasswords (for %s: %v), want exactly one", len(teamDeployment.TeamPasswords), host, password != "")
	}
	g.waitSite(t, host, "/", "", "", http.StatusUnauthorized, "", 90*time.Second)
	if status, _, _, err := g.siteGet(host, "/", "team", "wrong-"+password, ""); err != nil || status != http.StatusUnauthorized {
		t.Errorf("a wrong Team-only password = %d (%v), want 401", status, err)
	}
	g.waitSite(t, host, "/", "team", password, http.StatusOK, one, time.Minute)

	// 9. The archive corrupted, then gone: the prestart task fails with a line naming the step, never the key.
	alloc, ok := g.siteRunning(id)
	if !ok {
		t.Fatal("the site has no running copy for the failure check")
	}
	object := folder + d1.Site.Archive + ".tar.gz"
	if _, err := g.bucketExec("sh", "-c", "echo not-an-archive > "+object); err != nil {
		t.Fatalf("corrupt the archive in the bucket: %v", err)
	}
	if err := nomad.Allocations().RestartAllTasks(alloc, nil); err != nil {
		t.Fatalf("restart the copy: %v", err)
	}
	waitFor(t, "the prestart task to refuse the corrupted archive", 3*time.Minute, func() bool {
		return strings.Contains(g.siteStderr(id), "does not match its checksum")
	})
	if _, err := g.bucketExec("rm", "-f", object); err != nil {
		t.Fatalf("delete the archive from the bucket: %v", err)
	}
	waitFor(t, "the prestart task to fail on the missing archive", 4*time.Minute, func() bool {
		return strings.Contains(g.siteStderr(id), "the download of the site failed")
	})
	stderr := g.siteStderr(id)
	t.Logf("R2: the caravana-site task's stderr across the failed copies:\n%s", stderr)
	if strings.Contains(stderr, secret) || strings.Contains(stderr, "GATEKEY") {
		t.Errorf("the caravana-site task's stderr holds the destination's key")
	}

	// 10. The key is nowhere it must not be, and the delete empties the app's folder.
	job, _, err := nomad.Jobs().Info(id, nil)
	if err != nil {
		t.Fatalf("read the job: %v", err)
	}
	if b, err := json.Marshal(job); err == nil {
		seen = append(seen, "the Nomad job: "+string(b))
		if !strings.Contains(string(b), nomadjob.SiteTaskName) {
			t.Errorf("the Nomad job has no %s task", nomadjob.SiteTaskName)
		}
	}
	for _, p := range []string{"/v1/apps/" + id, "/v1/apps/" + id + "/deployments", "/v1/apps/" + id + "/jobspec", "/v1/apps/" + id + "/copies",
		"/v1/backups/destination", "/v1/backups/destinations", "/v1/attention", "/v1/apps"} {
		status, b := g.send(t, http.MethodGet, p, "")
		if status != http.StatusOK {
			t.Errorf("GET %s = %d: %s", p, status, b)
		}
		rec(b)
	}
	if g.target.ServerLog != nil {
		seen = append(seen, "Caravana's log: "+g.target.ServerLog())
	}
	if dir := g.target.DataDir; dir != "" {
		files, _ := filepath.Glob(filepath.Join(dir, "*"))
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil {
				seen = append(seen, "the data file "+filepath.Base(f)+": "+string(b))
			}
		}
	}
	for _, text := range seen {
		if strings.Contains(text, secret) {
			t.Errorf("the destination's secret key is in an answer, the job, the log or a data file: %.60q", text)
		}
		if password != "" && strings.Contains(text, password) {
			t.Errorf("the Team-only password is in a later answer, the job, the log or a data file: %.60q", text)
		}
	}

	g.sendWant(t, http.StatusNoContent, http.MethodDelete, "/v1/apps/"+id, "")
	waitFor(t, id+"'s Nomad job to be gone", time.Minute, func() bool {
		_, _, err := nomad.Jobs().Info(id, nil)
		return err != nil
	})
	waitFor(t, "the app's archives to be gone from the bucket", time.Minute, func() bool {
		listed, err := g.bucketExec("ls", folder)
		return err != nil || listed == "" // an empty or missing folder
	})

	g.siteFollowsCaravanasImage(t, page)
}

// siteFollowsCaravanasImage is the static-site step's last part (feature 065, plan D5; task rvvg): a site made under
// an earlier release's static image is moved to the current one by Caravana itself, a minute after it starts. An
// earlier release is played by CARAVANA_STATIC_IMAGE set to the previous pin, and the update by a restart without
// it. It runs after the step's own site is gone, so the pass made while the setting points back has nothing else
// to move.
func (g *gate) siteFollowsCaravanasImage(t *testing.T, page func(string) []byte) {
	if g.target.SetEnv == nil || g.target.RestartCaravana == nil {
		t.Log("no way to restart Caravana with another setting here: the move to Caravana's current image is not checked")
		return
	}
	var past string
	for _, o := range nomadjob.OwnImages() {
		if o.Role == nomadjob.OwnRoleStatic && len(o.Past) > 0 {
			past = o.Past[0]
		}
	}
	if past == "" || nomadjob.ImageDigest(past) == nomadjob.ImageDigest(nomadjob.DefaultStaticImage) {
		t.Fatalf("Caravana's static image has no earlier pin to start from (past %q)", past)
	}
	const id = "gate064old"
	host := g.extraHost(id)
	nomad := g.target.Nomad
	remove := func() {
		if resp, err := g.apiRequest(http.MethodDelete, "/v1/apps/"+id, "", ""); err == nil {
			resp.Body.Close()
		}
	}
	remove()
	waitFor(t, id+"'s Nomad job to be gone", time.Minute, func() bool {
		_, _, err := nomad.Jobs().Info(id, nil)
		return err != nil && strings.Contains(err.Error(), "404")
	})
	t.Cleanup(remove)
	defer func() { // the lab's Caravana never stays on the earlier image
		g.target.SetEnv("CARAVANA_STATIC_IMAGE", "")
	}()

	webImage := func() string {
		job, _, err := nomad.Jobs().Info(id, nil)
		if err != nil {
			t.Fatalf("read the job %s: %v", id, err)
		}
		for _, tg := range job.TaskGroups {
			for _, task := range tg.Tasks {
				if task.Name == "web" {
					image, _ := task.Config["image"].(string)
					return image
				}
			}
		}
		t.Fatalf("the job %s has no web task", id)
		return ""
	}

	// The earlier release: the site is made on the previous pin.
	g.target.SetEnv("CARAVANA_STATIC_IMAGE", past)
	g.target.RestartCaravana(t)
	text := "site065-old-" + g.run
	status, raw := g.putSite(t, id, "text/html", page(text), "", "If-None-Match", "*")
	d := siteDeployment(t, raw)
	if status != http.StatusAccepted || d.ID == "" {
		t.Fatalf("PUT site on the earlier image = %d %s, want 202", status, raw)
	}
	if final := g.waitFinalOf(t, id, d.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the site on the earlier image ended %s: %s", final.Status, final.Error)
	}
	// A domain, so the files can be read before and after the move.
	var r struct {
		App      map[string]any `json:"app"`
		Revision string         `json:"revision"`
	}
	g.getJSON(t, "/v1/apps/"+id, &r)
	r.App["services"].([]any)[0].(map[string]any)["domains"] = []any{map[string]any{"host": host, "port": "http"}}
	body, _ := json.Marshal(r.App)
	status, raw = g.send(t, http.MethodPost, "/v1/apps/"+id+"/deployments", string(body), "If-Match", `"`+r.Revision+`"`)
	withDomain := siteDeployment(t, raw)
	if status != http.StatusAccepted && status != http.StatusOK {
		t.Fatalf("deploy the site with a domain = %d %s", status, raw)
	}
	if final := g.waitFinalOf(t, id, withDomain.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("the site's deploy with a domain ended %s: %s", final.Status, final.Error)
	}
	if got := webImage(); nomadjob.ImageDigest(got) != nomadjob.ImageDigest(past) {
		t.Fatalf("the site runs %s, want the earlier pin %s", got, past)
	}
	g.waitSite(t, host, "/", "", "", http.StatusOK, text, 90*time.Second)

	// The update: Caravana starts on its current image, and a minute later redeploys the site by itself.
	g.target.SetEnv("CARAVANA_STATIC_IMAGE", "")
	g.target.RestartCaravana(t)
	started := time.Now()
	type listed struct {
		ID       string `json:"id"`
		Status   string `json:"status"`
		Trigger  string `json:"trigger"`
		Warnings []struct {
			Field, Message string
		} `json:"warnings"`
	}
	var moved listed
	waitFor(t, "Caravana to redeploy the site on its current image", 4*time.Minute, func() bool {
		var deps struct {
			Deployments []listed `json:"deployments"`
		}
		g.getJSON(t, "/v1/apps/"+id+"/deployments", &deps)
		for _, dep := range deps.Deployments {
			if dep.Trigger == "update" {
				moved = dep
				return true
			}
		}
		return false
	})
	t.Logf("Caravana redeployed the site %s after its start (deployment %s)", time.Since(started).Round(time.Second), moved.ID)
	if final := g.waitFinalOf(t, id, moved.ID, 5*time.Minute); final.Status != "healthy" {
		t.Fatalf("Caravana's redeploy of the site ended %s: %s", final.Status, final.Error)
	}
	if got := webImage(); nomadjob.ImageDigest(got) != nomadjob.ImageDigest(nomadjob.DefaultStaticImage) {
		t.Fatalf("after Caravana's redeploy the site runs %s, want %s", got, nomadjob.DefaultStaticImage)
	}
	// The deployment's warnings are stored when it starts running, after its record appears in the list, so they
	// are read again now that it has ended.
	g.getJSON(t, "/v1/apps/"+id+"/deployments/"+moved.ID, &moved)
	var said bool
	for _, w := range moved.Warnings {
		said = said || strings.Contains(w.Message, "Caravana moved the site to its updated image")
	}
	if !said {
		t.Errorf("Caravana's redeploy warns %+v, want it to say the site moved to Caravana's updated image", moved.Warnings)
	}
	// The site is the same: its files, served by the new image.
	g.waitSite(t, host, "/", "", "", http.StatusOK, text, 90*time.Second)

	g.sendWant(t, http.StatusNoContent, http.MethodDelete, "/v1/apps/"+id, "")
}
