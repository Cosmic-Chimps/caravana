package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/clusterca"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/mesh"
)

// Every route has the request's clock for Nomad unless writesNotLimited names it, and every name there is a route.
func TestEveryRouteTakesTheNomadClockUnlessNamed(t *testing.T) {
	e := newTestEnv(t, "")
	s := newServer(Deps{Service: e.Service, Auth: e.Auth, Store: e.Store, Log: e.log})
	var ran string
	var clocked bool
	var table []route
	keys := map[string]bool{}
	for _, rt := range append(s.routes(), s.webhookRoute()) {
		key := rt.method + " " + rt.path
		if keys[key] {
			continue
		}
		keys[key] = true
		rt.public = true // the probe is about the clock, not about who may call
		rt.handle = func(w http.ResponseWriter, r *http.Request) error {
			deploy.SpendReadLimit(r.Context()) // only a clock can be spent
			ran, clocked = key, deploy.NomadTimeUsed(r.Context()) > 0
			return nil
		}
		table = append(table, rt)
	}
	h := s.handler(table)
	for _, rt := range table {
		key := rt.method + " " + rt.path
		path := regexp.MustCompile(`\{[a-zA-Z.]+\}`).ReplaceAllString(strings.ReplaceAll(rt.path, "{$}", ""), "x")
		if sub, ok := serverSubRoutes[key]; ok {
			path = strings.Replace(serverSubPattern, "{name}", "x", 1)
			path = strings.Replace(path, "{sub}", sub, 1)
		}
		req := httptest.NewRequest(rt.method, path, nil)
		req.Header.Set("Content-Type", "application/json")
		ran = ""
		h.ServeHTTP(httptest.NewRecorder(), req)
		if ran != key {
			t.Errorf("%s %s reached %q, want %q", rt.method, path, ran, key)
			continue
		}
		if want := writesNotLimited[key] == ""; clocked != want {
			t.Errorf("%s: clock = %v, want %v", key, clocked, want)
		}
	}
	for key := range writesNotLimited {
		if !keys[key] {
			t.Errorf("writesNotLimited names %q, which is no route: remove the entry", key)
		}
	}
}

// wantStalled sends a request and wants the 502 nomad_unavailable of a Nomad that didn't answer in time. The
// client's bound makes a route that waits for the stalled Nomad fail the test.
func wantStalled(t *testing.T, auth, method, url, body string) {
	t.Helper()
	type answer struct {
		status int
		raw    []byte
	}
	done := make(chan answer, 1)
	go func() {
		status, _, raw := callWith(t, auth, method, url, "application/json", body)
		done <- answer{status, raw}
	}()
	select {
	case a := <-done:
		got := decodeAs[errorBody](t, a.raw)
		if a.status != http.StatusBadGateway || got.Error.Code != codeNomadUnavailable ||
			!strings.Contains(got.Error.Message, "didn't answer in time") {
			t.Errorf("%s %s = %d %s, want 502 nomad_unavailable with \"didn't answer in time\"", method, url, a.status, a.raw)
		}
		checkSchema(t, loadContract(t), a.raw, "Error")
	case <-time.After(60 * time.Second):
		t.Fatalf("%s %s never answered: it waits for a stalled Nomad", method, url)
	}
}

// The API's writes that read Nomad before they act, or write it briefly, answer within the limit as the
// console's do (task 7djc).
func TestStalledNomadWritesAnswerNomadUnavailable(t *testing.T) {
	const limit = 200 * time.Millisecond
	stall := func(t *testing.T, e *testEnv, prefixes ...string) {
		t.Helper()
		e.Service.SetNomadReadLimitForTests(limit)
		e.Nomad.StallReads(prefixes...)
		t.Cleanup(e.Nomad.ReleaseReads)
	}
	owner := func(e *testEnv) string { return "Bearer " + e.Token }
	keys := func(t *testing.T) (pub, csr string) {
		t.Helper()
		_, pub, err := mesh.NewKey()
		if err != nil {
			t.Fatal(err)
		}
		_, req, err := clusterca.NewKeyAndCSR()
		if err != nil {
			t.Fatal(err)
		}
		return pub, string(req)
	}
	// cluster is a console with a second server that has joined, and that server's node token.
	cluster := func(t *testing.T) (*testEnv, string, string) {
		t.Helper()
		e := newTestEnv(t, "")
		withCluster(t, e)
		join, err := e.Service.CreateJoin(context.Background(), "fsn-2", "", e.RawURL)
		if err != nil {
			t.Fatal(err)
		}
		pub, csr := keys(t)
		body, _ := json.Marshal(map[string]any{"token": join.Token, "publicKey": pub, "csr": csr, "address": "203.0.113.9"})
		status, _, raw := call(t, http.MethodPost, e.RawURL+"/v1/join", "application/json", string(body))
		if status != http.StatusOK && status != http.StatusCreated {
			t.Fatalf("join = %d %s", status, raw)
		}
		e.Nomad.AddNode("node-2", "fsn-2", "ready", "10.99.0.2")
		auth := "Bearer " + decodeAs[struct {
			NodeToken string `json:"nodeToken"`
		}](t, raw).NodeToken
		return e, auth, csr
	}
	report := func(role string) string {
		b, _ := json.Marshal(map[string]any{"agent": "0.0.1", "nomad": "2.0.7", "docker": "27.5.1", "dockerRunning": true,
			"diskFreeMb": 1, "diskTotalMb": 2, "memoryMb": 3, "kernel": "6", "role": role, "reach": []any{}})
		return string(b)
	}

	t.Run("Remove server and a join command", func(t *testing.T) {
		e, _, _ := cluster(t)
		stall(t, e, "/v1/nodes")
		wantStalled(t, owner(e), http.MethodDelete, e.RawURL+"/v1/servers/fsn-2", "")
		e.Nomad.ReleaseReads()
		stall(t, e, "/v1/var/")
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/servers", `{"name": "fsn-3"}`)
	})
	t.Run("the agent's calls", func(t *testing.T) {
		e, node, csr := cluster(t)
		join, err := e.Service.CreateJoin(context.Background(), "fsn-3", "", e.RawURL)
		if err != nil {
			t.Fatal(err)
		}
		pub, joinCSR := keys(t)
		joinBody, _ := json.Marshal(map[string]any{"token": join.Token, "publicKey": pub, "csr": joinCSR, "address": "203.0.113.10"})
		certBody, _ := json.Marshal(map[string]any{"csr": csr})
		stall(t, e, "/v1/var/")

		// A client's sync needs nothing that stalls: it is answered, and its report stored.
		if status, _, raw := callWith(t, node, http.MethodPost, e.RawURL+"/v1/node/sync", "application/json", report("client")); status != http.StatusOK {
			t.Fatalf("a client's sync = %d %s, want 200", status, raw)
		}
		row, err := e.Store.ServerByName(context.Background(), "fsn-2")
		if err != nil || row.Report == "" {
			t.Fatalf("the report isn't stored: %+v, %v", row.Report, err)
		}
		if err := e.Store.SetNomadServer(context.Background(), row.Index, true); err != nil {
			t.Fatal(err)
		}
		wantStalled(t, node, http.MethodPost, e.RawURL+"/v1/node/sync", report("server"))
		wantStalled(t, node, http.MethodPost, e.RawURL+"/v1/node/certificate", string(certBody))
		wantStalled(t, "", http.MethodPost, e.RawURL+"/v1/join", string(joinBody))
	})
	t.Run("restart", func(t *testing.T) {
		e := deployedWithCopies(t)
		stall(t, e)
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/apps/whoami/restart", "")
	})
	t.Run("a promotion's preview", func(t *testing.T) {
		e := newTestEnv(t, "")
		shopEnvs(t, e)
		// The preview checks the secrets the target keeps, which Nomad holds.
		withSecret := strings.Replace(webApp("production"), `"name": "web"`, `"name": "web", "secrets": [{"name": "TOKEN", "value": "s3cret-sentinel-preview"}]`, 1)
		waitHealthy(t, e, "shop--production--web", deployOK(t, e, "shop--production--web", withSecret).ID)
		stall(t, e)
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/apps/shop--staging--web/promote/preview", `{"to": "production"}`)
	})
	t.Run("a schedule's stop and delete", func(t *testing.T) {
		e := scheduleEnv(t)
		sc := createScheduleOK(t, e, `{"app": "whoami", "name": "report", "cron": "0 3 * * *", "command": ["true"]}`)
		run := runScheduleOK(t, e, sc.ID)
		e.Service.SetNomadReadLimitForTests(limit)
		e.Nomad.StallWrites()
		t.Cleanup(e.Nomad.ReleaseWrites)
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/schedules/"+sc.ID+"/runs/"+run.ID+"/stop", "")
		wantStalled(t, owner(e), http.MethodDelete, e.RawURL+"/v1/schedules/"+sc.ID, "")
	})
	t.Run("a secret provider's test", func(t *testing.T) {
		e, _ := providersEnv(t)
		if status, raw := putProvider(t, e, "bella-prod", providerBody); status != http.StatusCreated {
			t.Fatalf("putSecretProvider = %d %s", status, raw)
		}
		stall(t, e, "/v1/var/")
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/secret-providers/bella-prod/test", "")
	})
	t.Run("a DNS zone's test", func(t *testing.T) {
		e, _ := dnsEnv(t)
		if status, raw := putZone(t, e, "example.com", zoneBody); status != http.StatusCreated && status != http.StatusOK {
			t.Fatalf("putDNSZone = %d %s", status, raw)
		}
		stall(t, e, "/v1/var/")
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/dns/zones/example.com/test", "")
	})
	t.Run("a notification test", func(t *testing.T) {
		e := newTestEnv(t, "")
		url, hits := notifyReceiver(t, http.StatusOK)
		status, _, raw := call(t, http.MethodPost, e.URL+"/v1/notifications/channels", "application/json",
			jsonBody("kind", quote("webhook"), "name", quote("hook"), "url", quote(url), "events", `["problems"]`))
		if status != http.StatusCreated {
			t.Fatalf("createNotificationChannel = %d %s", status, raw)
		}
		id := decodeAs[struct {
			Channel struct{ ID string } `json:"channel"`
			ID      string
		}](t, raw)
		if id.ID == "" {
			id.ID = id.Channel.ID
		}
		before := hits()
		stall(t, e, "/v1/var/")
		wantStalled(t, owner(e), http.MethodPost, e.RawURL+"/v1/notifications/channels/"+id.ID+"/test", "")
		if hits() != before {
			t.Error("a message was sent")
		}
	})
	t.Run("a console address change", func(t *testing.T) {
		e := newConsoleAddressEnv(t)
		stall(t, e.testEnv)
		wantStalled(t, owner(e.testEnv), http.MethodPost, e.RawURL+"/v1/console-address/changes", `{"domain":"new.example.com"}`)
	})
}
