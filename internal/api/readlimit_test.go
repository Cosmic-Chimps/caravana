package api

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// The API's GET reads have the same limit as the console's pages (task 75bk): a Nomad that doesn't answer is a
// 502 nomad_unavailable that says "didn't answer in time", after the limit and not after the client gives up.
// The fake Nomad holds each GET until its caller ends it, so a read that ignored the limit would hang.
func TestGetReadsAnswerWithinTheLimitWhenNomadStalls(t *testing.T) {
	const limit = 200 * time.Millisecond
	stall := func(t *testing.T, e *testEnv) <-chan string {
		t.Helper()
		e.Service.SetNomadReadLimitForTests(limit)
		arrived := e.Nomad.StallReads()
		t.Cleanup(e.Nomad.ReleaseReads)
		return arrived
	}
	check := func(t *testing.T, e *testEnv, arrived <-chan string, path string) {
		t.Helper()
		type answer struct {
			status int
			raw    []byte
		}
		done := make(chan answer, 1)
		go func() {
			status, _, raw := call(t, http.MethodGet, e.URL+path, "", "")
			done <- answer{status, raw}
		}()
		var a answer
		select {
		case a = <-done:
		case <-time.After(60 * time.Second):
			t.Fatalf("GET %s never answered: a read of a stalled Nomad ignored the limit", path)
		}
		body := decodeAs[errorBody](t, a.raw)
		if a.status != http.StatusBadGateway || body.Error.Code != codeNomadUnavailable ||
			!strings.Contains(body.Error.Message, "didn't answer in time") {
			t.Errorf("GET %s = %d %s, want 502 nomad_unavailable with \"didn't answer in time\"", path, a.status, a.raw)
		}
		checkSchema(t, loadContract(t), a.raw, "Error")
		select {
		case <-arrived:
		default:
			t.Errorf("GET %s never asked Nomad", path)
		}
	}

	t.Run("copies, apps and files", func(t *testing.T) {
		e := deployedWithCopies(t)
		arrived := stall(t, e)
		for _, path := range []string{
			"/v1/apps/whoami/copies",
			"/v1/apps/whoami/copies?usage=true",
			"/v1/apps/whoami/copies/c1/files",
			"/v1/apps/whoami/copies/c1/files?path=web%2Flocal%2Fx",
			"/v1/apps/whoami/logs",
		} {
			t.Run(path, func(t *testing.T) { check(t, e, arrived, path) })
		}
	})
	t.Run("logs", func(t *testing.T) {
		f := newLogsFixture(t)
		arrived := stall(t, f.e)
		check(t, f.e, arrived, "/v1/logs")
	})
	t.Run("requests", func(t *testing.T) {
		f := newRequestsFixture(t)
		arrived := stall(t, f.e)
		check(t, f.e, arrived, "/v1/requests")
	})
}

// A Nomad that can't be reached is still "unreachable", and a request that has no clock waits as before: the
// limit marks GETs only.
func TestWritesAreNotMarkedWithTheReadLimit(t *testing.T) {
	e := newTestEnv(t, "")
	e.Service.SetNomadReadLimitForTests(time.Nanosecond) // a limit no read could meet
	// A deploy reads Nomad before it registers; with the limit on it, it would fail at once.
	d := deployOK(t, e, "whoami", whoamiBody)
	waitHealthy(t, e, "whoami", d.ID)
}
