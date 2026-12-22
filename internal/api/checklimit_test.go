package api

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// The API's destination test and restore run a check job and wait for it (cd8x): their answers, outcome or
// error, come after the server's write timeout too.
func TestCheckAnswersOutlastTheServersWriteTimeout(t *testing.T) {
	e := newTestEnv(t, "")
	putDest(t, e, "main", "backups", "SK-main")
	putDest(t, e, "offsite", "offsite-bkt", "SK-off")
	if status, raw := deployShop(t, e, map[string]any{"keep": 2, "copyTo": []string{"offsite"}}); status != http.StatusAccepted {
		t.Fatalf("deploy = %d %s", status, raw)
	}
	b := seedShopBackup(t, e, 1, "offsite-bkt/shop/db/1700000001.dump")

	var verdict atomic.Value
	verdict.Store("caravana-check: unreachable 1\ncaravana-check: unreachable 2\n")
	e.Nomad.FinishOnRegisterPrefix("_backup-check-", true, "", func(*api.Job) (string, string) { return verdict.Load().(string), "" })
	e.Nomad.DelayReads(700*time.Millisecond, "/v1/job/_backup-check-")
	srv := httptest.NewUnstartedServer(e.Handler)
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	post := func(t *testing.T, path string, want int, holds string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+e.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v, want the answer to get out past the server's write timeout", path, err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("POST %s: read the answer: %v", path, err)
		}
		status := resp.StatusCode
		if status != want || !strings.Contains(string(raw), holds) {
			t.Errorf("POST %s = %d %s, want %d with %q", path, status, raw, want, holds)
		}
	}
	restore := "/v1/apps/shop/backups/" + b.ID + "/restore"
	test := "/v1/backups/destinations/main/test"

	post(t, restore, http.StatusBadGateway, `"code":"backup_destination_unreachable"`)
	verdict.Store("caravana-check: found 1\n")
	post(t, restore, http.StatusAccepted, `"status":"running"`)
	verdict.Store("caravana-check: ok\n")
	post(t, test, http.StatusOK, `"ok":true`)
	e.Nomad.FailVariables(http.StatusInternalServerError)
	post(t, test, http.StatusBadGateway, `"code":"nomad_rejected"`)
}

// A copy that goes away while a backup is starting is no_running_copy, without "deploy it first".
func TestCopyGoneWordsOfTheAPI(t *testing.T) {
	for did, run := range map[string]string{"the backup didn't start": "backup", "nothing was restored": "restore"} {
		var got *Error
		if !errors.As(copyGone(service.ErrCopyGone, did), &got) {
			t.Fatalf("%s: not an *Error", run)
		}
		if want := "The service's copy went away, so " + did + ". Try again when a copy is running."; got.Status != http.StatusConflict ||
			got.Code != codeNoRunningCopy || got.Message != want {
			t.Errorf("%s: %d %s %q, want 409 no_running_copy %q", run, got.Status, got.Code, got.Message, want)
		}
	}
}
