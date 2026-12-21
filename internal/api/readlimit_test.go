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

// The tail of an app's logs is a read like the others: when only Nomad's file reads of the copy stall (the list of
// its files, then its output), the answer is the 502 of "didn't answer in time" within the limit, not an
// empty list. A follow is not cut by the limit: it goes on past it and still sends a line written later.
func TestLogsTailIsLimitedAndFollowIsNot(t *testing.T) {
	const limit = 200 * time.Millisecond
	t.Run("the tail", func(t *testing.T) {
		e := logsEnv(t)
		e.Service.SetNomadReadLimitForTests(limit)
		arrived := e.Nomad.StallReads("/v1/client/fs/")
		t.Cleanup(e.Nomad.ReleaseReads)
		type answer struct {
			status int
			raw    []byte
		}
		done := make(chan answer, 1)
		go func() {
			status, _, raw := call(t, http.MethodGet, e.URL+"/v1/apps/whoami/logs", "", "")
			done <- answer{status, raw}
		}()
		var a answer
		select {
		case a = <-done:
		case <-time.After(60 * time.Second):
			t.Fatal("GET logs never answered: the tail ignored the limit")
		}
		body := decodeAs[errorBody](t, a.raw)
		if a.status != http.StatusBadGateway || body.Error.Code != codeNomadUnavailable ||
			!strings.Contains(body.Error.Message, "didn't answer in time") {
			t.Errorf("GET logs = %d %s, want 502 nomad_unavailable with \"didn't answer in time\"", a.status, a.raw)
		}
		select {
		case <-arrived:
		default:
			t.Error("the tail never asked Nomad for the copy's files")
		}
	})
	t.Run("the follow", func(t *testing.T) {
		e := logsEnv(t)
		e.Service.SetNomadReadLimitForTests(limit)
		// Every read of the copy's files answers after twice the limit: a tail on the request's clock would be cut.
		e.Nomad.DelayReads(2*limit, "/v1/client/fs/")
		c := openSSE(t, e.URL+"/v1/apps/whoami/logs?follow=true&stream=stdout", nil)
		for range 3 { // the tail
			c.nextLog()
		}
		waitLogStreams(t, e, 2)
		e.Nomad.WriteLog("w2", "stdout", "w2 out later\n")
		if l := c.nextLog(); l.Text != "w2 out later" {
			t.Errorf("a line written after the limit = %+v", l)
		}
		c.cancel()
		waitLogStreams(t, e, 0)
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
