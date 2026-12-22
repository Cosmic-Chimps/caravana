package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/edge"
	"github.com/cosmic-chimps/caravana/internal/edge/edgetest"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The API's writes of Nomad Variables answer within the limit too (7vjm). Each request here meets a Nomad that
// takes no write, or only the writes under a prefix.

// writeStalled is writeStalledAs for the API's usual code of a Nomad that didn't answer.
func writeStalled(t *testing.T, e *testEnv, method, path, body string, prefixes ...string) {
	t.Helper()
	writeStalledAs(t, codeNomadUnavailable, e, method, path, body, prefixes...)
}

// writeStalledAs holds the request's Nomad time short, stalls the writes under prefixes (every write under
// /v1/var/ when there are none), wants a 502 of code that says so, and releases them.
func writeStalledAs(t *testing.T, code string, e *testEnv, method, path, body string, prefixes ...string) {
	t.Helper()
	if len(prefixes) == 0 {
		prefixes = []string{"/v1/var/"}
	}
	e.Service.SetKeepTryingForTests(time.Second, 10*time.Millisecond, time.Minute)
	e.Service.SetNomadReadLimitForTests(200 * time.Millisecond)
	e.Nomad.StallWrites(prefixes...)
	t.Cleanup(e.Nomad.ReleaseWrites)
	status, _, raw := callWith(t, "Bearer "+e.Token, method, e.RawURL+path, "application/json", body)
	got := decodeAs[errorBody](t, raw)
	if status != http.StatusBadGateway || got.Error.Code != code || !strings.Contains(got.Error.Message, "didn't answer in time") {
		t.Errorf("%s %s = %d %s, want 502 %s with \"didn't answer in time\"", method, path, status, raw, code)
	}
	if strings.Contains(string(raw), "s3cret") || strings.Contains(string(raw), "PRIVATE KEY") {
		t.Errorf("%s %s answered a secret: %s", method, path, raw)
	}
	checkSchema(t, loadContract(t), raw, "Error")
	e.Nomad.ReleaseWrites()
}

// wantStatus sends a request with Nomad well and fails the test unless it answers one of want.
func wantStatus(t *testing.T, e *testEnv, method, path, body string, want ...int) []byte {
	t.Helper()
	e.Service.SetNomadReadLimitForTests(10 * time.Second)
	status, _, raw := callWith(t, "Bearer "+e.Token, method, e.RawURL+path, "application/json", body)
	for _, w := range want {
		if status == w {
			return raw
		}
	}
	t.Fatalf("%s %s = %d %s, want %v", method, path, status, raw, want)
	return nil
}

func TestStalledNomadVariableWritesAnswerNomadUnavailable(t *testing.T) {
	const (
		ok      = http.StatusOK
		created = http.StatusCreated
	)
	t.Run("backup destinations", func(t *testing.T) {
		e := newTestEnv(t, "")
		putDest(t, e, "main", "backups", "s3cret-sentinel-main")
		putDest(t, e, "offsite", "offsite", "s3cret-sentinel-offsite")
		status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/shop/compose", "application/json", dbCompose)
		if status != http.StatusAccepted {
			t.Fatalf("deploy = %d %s", status, raw)
		}
		waitHealthy(t, e, "shop", decodeAs[deployment](t, raw).ID)

		writeStalled(t, e, http.MethodPut, "/v1/backups/destinations/third", destPut("third", "s3cret-sentinel-third"))
		// The repoint of the service's backup job, after the change is stored.
		const jobs = "/v1/var/nomad/jobs/"
		writeStalled(t, e, http.MethodPut, "/v1/backups/destinations/main", destPut("moved", ""), jobs)
		writeStalled(t, e, http.MethodPatch, "/v1/projects/default", `{"backupDestination": "offsite"}`, jobs)
		wantStatus(t, e, http.MethodPatch, "/v1/projects/default", `{"backupDestination": ""}`, ok)
		writeStalled(t, e, http.MethodPut, "/v1/backups/destination",
			`{"endpoint": "http://10.0.0.5:9000", "region": "us-east-1", "bucket": "again", "accessKeyId": "AK"}`, jobs)
		putDest(t, e, "spare", "spare", "s3cret-sentinel-spare")
		writeStalled(t, e, http.MethodDelete, "/v1/backups/destinations/spare", "")
	})

	t.Run("pin and unpin", func(t *testing.T) {
		e := newTestEnv(t, "")
		wantStatus(t, e, http.MethodPut, "/v1/backups/destination", destBody, ok)
		status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/shop/compose", "application/json", dbCompose)
		if status != http.StatusAccepted {
			t.Fatalf("deploy = %d %s", status, raw)
		}
		waitHealthy(t, e, "shop", decodeAs[deployment](t, raw).ID)
		started := time.Date(2026, 11, 13, 3, 0, 0, 0, time.UTC)
		done := started.Add(time.Second)
		if err := e.Store.SaveBackup(context.Background(), store.BackupRecord{AppID: "shop", ID: "db-1791990000", Service: "db",
			Engine: app.BackupPostgres, Status: store.BackupSucceeded, Object: "b/shop/db/1.dump", StartedAt: started, FinishedAt: &done}); err != nil {
			t.Fatal(err)
		}
		const path = "/v1/apps/shop/backups/db-1791990000/pin"
		writeStalled(t, e, http.MethodPut, path, `{"label": "golden"}`)
		wantStatus(t, e, http.MethodPut, path, `{"label": "golden"}`, ok)
		writeStalled(t, e, http.MethodDelete, path, "")
	})

	t.Run("a registry", func(t *testing.T) {
		e := newTestEnv(t, "")
		writeStalled(t, e, http.MethodPut, "/v1/registries/ghcr.io", registryBody("bot", "s3cret-sentinel-registry"))
		wantStatus(t, e, http.MethodPut, "/v1/registries/ghcr.io", registryBody("bot", "s3cret-sentinel-registry"), ok, created)
		writeStalled(t, e, http.MethodDelete, "/v1/registries/ghcr.io", "")
	})

	t.Run("a secret provider", func(t *testing.T) {
		e, _ := providersEnv(t)
		writeStalled(t, e, http.MethodPut, "/v1/secret-providers/bella-prod", providerBody)
		wantStatus(t, e, http.MethodPut, "/v1/secret-providers/bella-prod", providerBody, ok, created)
		writeStalled(t, e, http.MethodDelete, "/v1/secret-providers/bella-prod", "")
	})

	t.Run("a DNS zone", func(t *testing.T) {
		e, _ := dnsEnv(t)
		writeStalled(t, e, http.MethodPut, "/v1/dns/zones/example.com", zoneBody)
		wantStatus(t, e, http.MethodPut, "/v1/dns/zones/example.com", zoneBody, ok, created)
		writeStalled(t, e, http.MethodDelete, "/v1/dns/zones/example.com", "")
	})

	t.Run("notification channels", func(t *testing.T) {
		e := newTestEnv(t, "")
		add := jsonBody("kind", quote("ntfy"), "name", quote("phone"), "url", quote("https://ntfy.example.test/s3cret-sentinel-topic"), "events", `["problems"]`)
		writeStalled(t, e, http.MethodPost, "/v1/notifications/channels", add)
		hook := jsonBody("kind", quote("webhook"), "name", quote("hook"), "url", quote("https://hooks.example.test/x"), "events", `["problems"]`)
		ids := func(raw []byte) string {
			got := decodeAs[struct {
				Channel struct{ ID string } `json:"channel"`
				ID      string
			}](t, raw)
			if got.ID == "" {
				return got.Channel.ID
			}
			return got.ID
		}
		phone := ids(wantStatus(t, e, http.MethodPost, "/v1/notifications/channels", add, created))
		writeStalled(t, e, http.MethodPatch, "/v1/notifications/channels/"+phone, `{"url": "https://ntfy.example.test/s3cret-sentinel-other"}`)
		writeStalled(t, e, http.MethodDelete, "/v1/notifications/channels/"+phone, "")
		signed := ids(wantStatus(t, e, http.MethodPost, "/v1/notifications/channels", hook, created))
		writeStalled(t, e, http.MethodPost, "/v1/notifications/channels/"+signed+"/secret", "")
	})

	t.Run("certificates", func(t *testing.T) {
		e, _ := certsEnv(t, false)
		leaf := newBYO(t, 90*24*time.Hour, "*.byo.test")
		writeStalled(t, e, http.MethodPost, "/v1/certificates/uploaded", leaf.body(t))
		e.Nomad.ReleaseWrites()
		other := newBYO(t, 90*24*time.Hour, "*.other.test")
		raw := wantStatus(t, e, http.MethodPost, "/v1/certificates/uploaded", other.body(t), created)
		id := decodeAs[struct{ ID string }](t, raw).ID
		writeStalled(t, e, http.MethodDelete, "/v1/certificates/uploaded/"+id, "")
		writeStalled(t, e, http.MethodDelete, "/v1/settings/certificates/issuer", "")
	})

	t.Run("a team password", func(t *testing.T) {
		e := newTestEnv(t, "")
		body := strings.Replace(domainBody("admin.example.com"), `"port": "http"}`, `"port": "http", "teamOnly": true}`, 1)
		waitHealthy(t, e, "shop", deployOK(t, e, "shop", body).ID)
		writeStalled(t, e, http.MethodPost, "/v1/apps/shop/domains/admin.example.com/team-password", "")
	})

	t.Run("a preview password", func(t *testing.T) {
		e := newTestEnv(t, "")
		shopProject(t, e)
		const path = "/v1/projects/shop/previews/settings"
		wantStatus(t, e, http.MethodPut, path, `{"password": "s3cret-sentinel-preview-1"}`, ok)
		wantStatus(t, e, http.MethodPost, "/v1/projects/shop/environments", `{"name": "pr-7"}`, created)
		id := "shop--pr-7--web"
		waitHealthy(t, e, id, deployOK(t, e, id, previewBody("pr-7.example.test")).ID)
		writeStalled(t, e, http.MethodPut, path, `{"password": "s3cret-sentinel-preview-2"}`)
	})

	t.Run("a certificate order", func(t *testing.T) {
		e := newTestEnv(t, "")
		const host = "wait.example.com"
		waitHealthy(t, e, "shop", deployOK(t, e, "shop", domainBody(host)).ID)
		here := []string{"203.0.113.1"}
		e.Service.SetPublicURL("https://console.example.com")
		e.Service.SetEdge(edgetest.FakeResolver{Hosts: map[string][]string{"console.example.com": here, host: here}}, &edgetest.FakeDialer{})
		e.Service.SetCertResolver("letsencrypt")
		now := time.Now().UTC()
		if err := e.Store.UpsertDomainCheck(context.Background(), store.DomainCheckRecord{Host: host, AppID: "shop", State: string(edge.StateCertPending),
			DNSStatus: edge.DNSOK, DNSSeen: here, DNSExpected: here, CertStatus: edge.CertPending, CertIssuer: edge.TraefikOwn, CheckedAt: now}); err != nil {
			t.Fatal(err)
		}
		writeStalled(t, e, http.MethodPost, "/v1/domains/"+host+"/certificate/order", "")
	})

	t.Run("Git access", func(t *testing.T) {
		e := newTestEnv(t, "")
		if _, err := e.Service.CreateAppOnly(context.Background(), app.App{ID: "shop", Source: app.Source{Kind: app.SourceImage}, Services: []app.Service{{
			Name: "web", Image: "registry.example.test/shop", Ports: []app.Port{{Name: "http", ContainerPort: 8080}},
			Health: &app.HealthCheck{Path: "/"},
			Build:  &app.Build{Repository: "https://git.example.com/acme/web.git", Access: app.BuildAccessToken}}}}); err != nil {
			t.Fatal(err)
		}
		const path = "/v1/apps/shop/services/web/git-access"
		writeStalledAs(t, codeSecretStoreUnavail, e, http.MethodPut, path+"/token", `{"token": "s3cret-sentinel-token"}`)
		wantStatus(t, e, http.MethodPut, path+"/token", `{"token": "s3cret-sentinel-token"}`, ok)
		writeStalledAs(t, codeSecretStoreUnavail, e, http.MethodPost, path+"/deploy-key", "")
		writeStalledAs(t, codeSecretStoreUnavail, e, http.MethodDelete, path, "")
	})
}
