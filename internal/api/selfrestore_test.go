package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/store"
)

// Feature 063: what a restore left, and the data step, through the API. An installation that was never restored
// says so; one that was shows its items, and the data step has its refusals.
func TestSelfRestoreThroughTheAPI(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t, "")
	doc := loadContract(t)

	status, hdr, raw := call(t, http.MethodGet, e.URL+"/v1/self-restores/latest", "application/json", "")
	wantError(t, "never restored", status, raw, http.StatusNotFound, codeSelfRestoreNotFound, "id")
	if hdr.Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", hdr.Get("Cache-Control"))
	}
	status, _, raw = call(t, http.MethodPost, e.URL+"/v1/self-restores/"+strings.Repeat("0", 32)+"/data", "application/json", "")
	wantError(t, "data of a restore that isn't", status, raw, http.StatusNotFound, codeSelfRestoreNotFound, "id")

	// A restore with its items, as `caravana admin restore` and Start leave them.
	const id = "0123456789abcdef0123456789abcdef"
	at := time.Date(2026, 11, 30, 3, 0, 0, 0, time.UTC)
	if _, err := e.Store.InsertSelfRestore(ctx, store.SelfRestore{ID: id, Status: store.SelfRestoreRunning, Object: "caravana/_caravana/1/caravana-1.cvbackup",
		BackupCreatedAt: at, BackupVersion: "0.24.0", RestoredAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.AddSelfRestoreItems(ctx, id, []store.SelfRestoreItem{
		{Kind: store.RestoreItemRedeploy, App: "alpha", Status: store.RestoreItemDone, Ref: "dep1", StartedAt: at, EndedAt: at.Add(time.Minute)},
		{Kind: store.RestoreItemRedeploy, App: "beta", Status: store.RestoreItemSkipped, Reason: "stopped: Start redeploys it"},
	}); err != nil {
		t.Fatal(err)
	}
	status, _, raw = call(t, http.MethodGet, e.URL+"/v1/self-restores/latest", "application/json", "")
	if status != http.StatusOK {
		t.Fatalf("getSelfRestore = %d %s", status, raw)
	}
	checkSchema(t, doc, raw, "SelfRestore")
	got := decodeAs[struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Items  []struct {
			App, Status, Reason string
			StartedAt           *time.Time
		} `json:"items"`
		Data []any `json:"data"`
	}](t, raw)
	if got.ID != id || got.Status != "running" || len(got.Items) != 2 || got.Items[0].Status != "done" || got.Items[1].Reason == "" || got.Items[1].StartedAt != nil || got.Data == nil {
		t.Errorf("restore = %+v", got)
	}

	// No service has a backup here: nothing to ask for. Another restore's ID is not found.
	status, _, raw = call(t, http.MethodPost, e.URL+"/v1/self-restores/"+id+"/data", "application/json", "")
	wantError(t, "no data", status, raw, http.StatusConflict, codeNoRestorableData, "")
	status, _, raw = call(t, http.MethodPost, e.URL+"/v1/self-restores/"+strings.Repeat("f", 32)+"/data", "application/json", "")
	wantError(t, "another restore", status, raw, http.StatusNotFound, codeSelfRestoreNotFound, "id")
}
