package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
)

// Run now on a Nomad that stalls the register and the delete of the run's variable still answers before the
// server's write timeout (task tjrd): the run's job and variable are purged by the watcher, not on the request,
// so the answer's time is the run's budget and no more. The old cleanup (a delete of the variable on a context of
// its own, 5 s) ran past a write timeout of the budget and a second.
func TestRunScheduleNowStallAnswersBeforeTheWriteTimeout(t *testing.T) {
	const budget = time.Second // the budget covers the store and the secrets too: room for a loaded machine
	e := newTestEnvWith(t, "", func(svc *service.Service) {
		svc.SetScheduleWatchGap(5 * time.Millisecond)
		svc.SetDeployTimingForTests(budget, 100*time.Millisecond)
	})
	d := deployOK(t, e, "whoami", whoamiBody)
	waitHealthy(t, e, "whoami", d.ID)
	sc := createScheduleOK(t, e, `{"app": "whoami", "name": "nightly", "command": ["true"], "cron": "0 3 * * *"}`)

	// Every register and every delete of the run's variable stalls, and so does a purge by the watcher the
	// stall wakes: none of them may be on the request.
	e.Nomad.HoldJobRegisters(func() {})
	e.Nomad.HoldVariableDeletes(true)
	e.Nomad.HoldJobPurges(true)
	t.Cleanup(func() {
		e.Nomad.HoldJobRegisters(nil)
		e.Nomad.HoldVariableDeletes(false)
		e.Nomad.HoldJobPurges(false)
	})

	srv := httptest.NewUnstartedServer(e.Handler)
	srv.Config.WriteTimeout = budget + time.Second
	srv.Start()
	t.Cleanup(srv.Close)

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/v1/schedules/"+sc.ID+"/run", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+e.Token)
	start := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST run after %v: %v, want the answer to get out before the server's write timeout", time.Since(start), err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusBadGateway || decodeAs[errorBody](t, raw).Error.Code != codeNomadUnavailable {
		t.Fatalf("runSchedule = %d %s, want 502 nomad_unavailable", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), "didn't answer in time") {
		t.Errorf("the message doesn't say Nomad didn't answer in time: %s", raw)
	}
}
