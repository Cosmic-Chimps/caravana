package ui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// Run now on a Nomad that stalls the register and the delete of the run's variable still answers before the
// server's write timeout (task tjrd): the run's job and variable are purged by the watcher, not on the request,
// so the answer's time is the run's budget and no more. The old cleanup (a delete of the variable on a context of
// its own, 5 s) ran past a write timeout of the budget and a second.
func TestConsoleRunNowStallAnswersBeforeTheWriteTimeout(t *testing.T) {
	const budget = time.Second // the budget covers the store and the secrets too: room for a loaded machine
	e := schedEnvWith(t, func(svc *service.Service, _ *deploytest.Nomad) {
		svc.SetDeployTimingForTests(budget, 100*time.Millisecond)
	})
	sc := e.schedule(t, "whoami", "nightly", "0 3 * * *", "true")
	// Every register and every delete of the run's variable stalls, and so does a purge by the watcher
	// the stall wakes: none of them may be on the request.
	e.Nomad.HoldJobRegisters(func() {})
	e.Nomad.HoldVariableDeletes(true)
	e.Nomad.HoldJobPurges(true)
	t.Cleanup(func() {
		e.Nomad.HoldJobRegisters(nil)
		e.Nomad.HoldVariableDeletes(false)
		e.Nomad.HoldJobPurges(false)
	})

	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.WriteTimeout = budget + time.Second
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL

	start := time.Now()
	resp, body := e.postForm(t, "/schedules/"+sc.ID+"/run", nil)
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("Run now = %d after %v, want 502:\n%s", resp.StatusCode, time.Since(start), text(body))
	}
	if want := "Caravana couldn't do that to nightly: Nomad didn't answer in time. Try again in a moment."; !strings.Contains(text(body), want) {
		t.Errorf("page = %s\nwant the alert %q", text(body), want)
	}
}
