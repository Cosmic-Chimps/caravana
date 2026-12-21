package ui

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The words Delete says, word for word (task km2t).
const (
	deleteUnreachable = "Nomad couldn't be reached or refused it, so the delete didn't finish. Its copies may already be gone. Delete it again to finish."
	deleteDidntAnswer = "Nomad didn't answer in time, so the delete didn't finish. Its copies may already be gone. Delete it again to finish."
	deleteSecrets     = "The app's job is stopped, but its secrets couldn't be deleted, so the app is still here. Try again."
	deleteBusy        = "A volume backup, a restore or another action of this app is running, so nothing was deleted. Wait for it to finish, then delete the app again."
)

var deleteNoticePattern = regexp.MustCompile(`<div role="alert" class="cv-error"><span class="cv-mark cv-mark-failed" aria-hidden="true"></span><span>(.*?)</span></div>`)

// deleteNoticeOf is the text of the notice in the page's Delete section, which sits in the error slot with the
// failed mark. It fails the test when there is none.
func deleteNoticeOf(t *testing.T, body string) string {
	t.Helper()
	i := strings.Index(body, `id="delete-title"`)
	if i < 0 {
		t.Fatalf("the page has no Delete section:\n%s", text(body))
	}
	m := deleteNoticePattern.FindStringSubmatch(body[i:])
	if m == nil {
		t.Fatalf("the Delete section has no notice in the error slot:\n%s", text(body[i:]))
	}
	return text(m[1])
}

// stillListed checks the app is stored and the Apps page still links to it.
func (e *consoleEnv) stillListed(t *testing.T, id string) {
	t.Helper()
	if _, err := e.Store.GetApp(context.Background(), id); err != nil {
		t.Errorf("the app is gone from the store: %v", err)
	}
	if _, apps := e.get(t, "/apps"); !strings.Contains(apps, `href="/apps/`+id+`"`) {
		t.Errorf("the Apps page doesn't list %s:\n%s", id, text(apps))
	}
}

func (e *consoleEnv) postDelete(t *testing.T) (*http.Response, string) {
	t.Helper()
	return e.postForm(t, "/apps/shop/delete", url.Values{"confirm": {"shop"}})
}

// wantDeleteNotice checks a refused delete: the status, the sentence in the error slot, the app kept.
func (e *consoleEnv) wantDeleteNotice(t *testing.T, resp *http.Response, body string, status int, sentence string) {
	t.Helper()
	if resp.StatusCode != status {
		t.Fatalf("delete = %d, want %d:\n%s", resp.StatusCode, status, text(body))
	}
	if got := deleteNoticeOf(t, body); got != sentence {
		t.Errorf("notice = %q, want %q", got, sentence)
	}
	e.stillListed(t, "shop")
}

func TestConsoleDeleteSaysWhatHappened(t *testing.T) {
	t.Run("Nomad can't be dialled before the purge", func(t *testing.T) {
		e := configureEnv(t)
		e.Nomad.Close()
		resp, body := e.postDelete(t)
		e.wantDeleteNotice(t, resp, body, http.StatusBadGateway, deleteUnreachable)
	})

	t.Run("the job is purged and a later step is refused: the same words, and a second Delete finishes it", func(t *testing.T) {
		e := configureEnv(t)
		e.Nomad.FailVolumes(http.StatusConflict)
		resp, body := e.postDelete(t)
		e.wantDeleteNotice(t, resp, body, http.StatusBadGateway, deleteUnreachable)
		if !e.Nomad.Purged("shop") {
			t.Fatal("the job wasn't purged before the refused step")
		}

		e.Nomad.FailVolumes(0)
		resp, body = e.postDelete(t)
		if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps?deleted=shop" {
			t.Fatalf("second delete = %d to %q, want 303 to /apps?deleted=shop:\n%s", resp.StatusCode, location(t, resp), text(body))
		}
		if _, err := e.Store.GetApp(context.Background(), "shop"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("GetApp = %v, want the app gone", err)
		}
	})

	t.Run("the secret store's error wraps ErrNomadUnavailable: the same words", func(t *testing.T) {
		e := configureEnv(t)
		e.Nomad.DropVariableList("nomad/jobs/shop/") // the app's secrets, listed by the secret store alone
		resp, body := e.postDelete(t)
		e.wantDeleteNotice(t, resp, body, http.StatusBadGateway, deleteUnreachable)
		if !e.Nomad.Purged("shop") {
			t.Error("the job wasn't purged before the secret store failed")
		}
	})

	t.Run("the secret store refuses without Nomad being out of reach: the secrets' words", func(t *testing.T) {
		e := configureEnv(t)
		e.Nomad.FailVariableList("nomad/jobs/shop/", http.StatusForbidden)
		resp, body := e.postDelete(t)
		e.wantDeleteNotice(t, resp, body, http.StatusBadGateway, deleteSecrets)
	})

	t.Run("a Nomad that stalls ends the delete at its limit with its own words", func(t *testing.T) {
		const lockWait, budget = 300 * time.Millisecond, 400 * time.Millisecond
		e := configureEnvWith(t, func(svc *service.Service, _ *deploytest.Nomad) {
			svc.SetDeleteTimingForTests(lockWait, budget, time.Second)
		})
		e.Nomad.HoldJobPurges(true)
		start := time.Now()
		resp, body := e.postDelete(t)
		elapsed := time.Since(start)
		e.wantDeleteNotice(t, resp, body, http.StatusBadGateway, deleteDidntAnswer)
		// The margin is a loaded machine's: a delete without its limit would wait on the held purge for good.
		if elapsed > lockWait+budget+5*time.Second {
			t.Errorf("the answer took %v, want within the lock wait and the budget (%v)", elapsed, lockWait+budget)
		}
		if n := e.Nomad.PurgeRequests("shop"); n != 1 {
			t.Errorf("purge requests = %d, want the one that stalled", n)
		}

		e.Nomad.HoldJobPurges(false)
		if resp, _ := e.postDelete(t); resp.StatusCode != http.StatusSeeOther {
			t.Errorf("delete again = %d, want 303", resp.StatusCode)
		}
	})

	t.Run("an app that stays busy past the wait: 409, nothing asked of Nomad", func(t *testing.T) {
		e := configureEnvWith(t, func(svc *service.Service, _ *deploytest.Nomad) {
			svc.SetDeleteTimingForTests(100*time.Millisecond, time.Second, time.Second)
		})
		unlock := e.Svc.HoldAppLockForTests("shop")
		resp, body := e.postDelete(t)
		unlock()
		e.wantDeleteNotice(t, resp, body, http.StatusConflict, deleteBusy)
		if n := e.Nomad.PurgeRequests("shop"); n != 0 {
			t.Errorf("Nomad was asked to purge %d times", n)
		}
	})
}

// Files says apart a Nomad whose policy refuses to read a copy's files and one that can't be reached.
func TestConsoleFilesSaysWhyNomadFailed(t *testing.T) {
	t.Run("read-fs refused", func(t *testing.T) {
		e := filesEnv(t)
		e.Nomad.FailFS(http.StatusForbidden)
		resp, body := e.get(t, filesURL(actCopy1, ""))
		got := text(body)
		if resp.StatusCode != http.StatusBadGateway ||
			!strings.Contains(got, "Nomad refused to read the copy's files.") ||
			!strings.Contains(got, "Caravana's policy needs the read-fs capability. Run the installer again to update it.") ||
			strings.Contains(got, "Nomad can't be reached.") {
			t.Errorf("403 = %d: %s", resp.StatusCode, got)
		}
	})
	t.Run("Nomad unreachable", func(t *testing.T) {
		e := filesEnv(t)
		e.Nomad.Close()
		resp, body := e.get(t, filesURL(actCopy1, ""))
		got := text(body)
		if resp.StatusCode != http.StatusBadGateway ||
			!strings.Contains(got, "Nomad can't be reached.") ||
			!strings.Contains(got, "The files come from Nomad, and it didn't answer. Try again in a moment.") ||
			strings.Contains(got, "read-fs") {
			t.Errorf("unreachable = %d: %s", resp.StatusCode, got)
		}
	})
}

// Stop and Start say a Nomad that didn't answer in time apart from one that can't be reached.
func TestActionRefusalSaysNomadDidntAnswerInTime(t *testing.T) {
	stalled := fmt.Errorf("%w: %w", deploy.ErrNomadUnavailable,
		&shortError{"stop job whoami: Nomad at http://127.0.0.1:4646 didn't answer in time", context.DeadlineExceeded})
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"cut short by Caravana's limit", stalled,
			"Nomad didn't answer in time, so the app may not have changed. The attempt is in Recent actions."},
		{"a dial that timed out", nomadDialTimedOut(),
			"Nomad couldn't be reached or refused it, so the app may not have changed. The attempt is in Recent actions."},
		{"refused", fmt.Errorf("%w: stop job whoami: Nomad answered 500: boom", deploy.ErrNomadUnavailable),
			"Nomad couldn't be reached or refused it, so the app may not have changed. The attempt is in Recent actions."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, verb := range []string{"stop", "start"} {
				status, got, ok := actionRefusal(tc.err, verb)
				if !ok || status != http.StatusBadGateway || got.String() != tc.want {
					t.Errorf("actionRefusal(%s) = %d, %q, %v; want 502, %q", verb, status, got.String(), ok, tc.want)
				}
			}
		})
	}
}

// The live reads keep their words (task km2t, K1): a stall can't reach them until they have a limit of their own,
// so none of them may tell a stalled Nomad apart yet.
func TestLiveReadsDontTellAStallApart(t *testing.T) {
	fset := gotoken.NewFileSet()
	files := map[string][]string{
		"app.go":       {"loadCopies"},
		"home.go":      {"deployingCardOf"},
		"copyfiles.go": {"filesRefusal"},
	}
	for file, funcs := range files {
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range funcs {
			found := false
			for _, d := range f.Decls {
				fn, ok := d.(*ast.FuncDecl)
				if !ok || fn.Name.Name != name {
					continue
				}
				found = true
				ast.Inspect(fn, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "NomadTimedOut" {
						t.Errorf("%s in %s calls NomadTimedOut", name, file)
					}
					return true
				})
			}
			if !found {
				t.Errorf("%s not found in %s", name, file)
			}
		}
	}
}

// A delete that takes longer than the server's write timeout still gets its answer out: the handler moves the
// response's write deadline, through the writers the route's middleware wraps it in (task km2t).
func TestConsoleDeleteOutlastsTheServersWriteTimeout(t *testing.T) {
	e := configureEnvWith(t, func(_ *service.Service, n *deploytest.Nomad) { n.DelayJobPurges(700 * time.Millisecond) })
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL

	resp, body := e.postDelete(t)
	if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/apps?deleted=shop" {
		t.Fatalf("delete = %d to %q, want 303 to the Apps page:\n%s", resp.StatusCode, resp.Header.Get("Location"), text(body))
	}
}

// Caravana stopping while a delete waits for the app's lock: the server cancels the request's context with
// service.ErrStopping, and the page still answers 503 with the stopping words and a Retry-After; nothing was purged.
func TestConsoleDeleteWhileCaravanaStops(t *testing.T) {
	e := configureEnv(t)
	base, stopping := context.WithCancelCause(context.Background())
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.BaseContext = func(net.Listener) context.Context { return base }
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	unlock := e.Svc.HoldAppLockForTests("shop")
	defer unlock()
	go func() {
		time.Sleep(200 * time.Millisecond) // the delete is waiting for the lock
		stopping(service.ErrStopping)
	}()

	resp, body := e.postDelete(t)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("delete = %d, want 503:\n%s", resp.StatusCode, text(body))
	}
	if got := deleteNoticeOf(t, body); got != service.DeleteStoppingWords {
		t.Errorf("notice = %q, want %q", got, service.DeleteStoppingWords)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "30" {
		t.Errorf("Retry-After = %q, want 30", ra)
	}
	if n := e.Nomad.PurgeRequests("shop"); n != 0 {
		t.Errorf("Nomad was asked to purge %d times", n)
	}
	if _, err := e.Store.GetApp(context.Background(), "shop"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
}

// Caravana stopping under the delete's first read of the app, before it waits for the lock (task 55c9): the page
// answers 503 with the stopping words and a Retry-After, never a server error page; nothing was purged.
func TestConsoleDeleteStoppingAtItsFirstRead(t *testing.T) {
	e := configureEnv(t)
	base, stopping := context.WithCancelCause(context.Background())
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.BaseContext = func(net.Listener) context.Context { return base }
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	e.Svc.SetBeforeDeleteReadForTests(func() { stopping(service.ErrStopping) })

	resp, body := e.postDelete(t)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("delete = %d, want 503:\n%s", resp.StatusCode, text(body))
	}
	if got := deleteNoticeOf(t, body); got != service.DeleteStoppingWords {
		t.Errorf("notice = %q, want %q", got, service.DeleteStoppingWords)
	}
	if ra := resp.Header.Get("Retry-After"); ra != "30" {
		t.Errorf("Retry-After = %q, want 30", ra)
	}
	if n := e.Nomad.PurgeRequests("shop"); n != 0 {
		t.Errorf("Nomad was asked to purge %d times", n)
	}
	if _, err := e.Store.GetApp(context.Background(), "shop"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
}

// previewWithAnApp is a console whose project shop has an open preview, pr-3, with one deployed app.
func previewWithAnApp(t *testing.T) *consoleEnv {
	t.Helper()
	e := newConsoleEnv(t)
	ctx := context.Background()
	if _, err := e.Svc.CreateProject(ctx, "shop", "Shop Floor"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Svc.CreateEnvironment(ctx, "shop", "pr-3"); err != nil {
		t.Fatal(err)
	}
	e.deploy(t, shopWeb("pr-3", "latest"))
	return e
}

// A close of a preview whose app takes longer to delete than the server's write timeout still gets its answer
// out: the handler moves the response's write deadline (task km2t).
func TestConsoleClosePreviewOutlastsTheServersWriteTimeout(t *testing.T) {
	e := previewWithAnApp(t)
	e.Nomad.DelayJobPurges(700 * time.Millisecond)
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL

	resp, body := e.postForm(t, "/projects/shop/previews/pr-3/close", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close = %d, want 303 back to the settings:\n%s", resp.StatusCode, text(body))
	}
}

// Caravana stopping while a close waits for an app's lock (K17, K17b): the page answers 503 with the stopping
// words, the real environment named, a Retry-After and no Close button; nothing was purged.
func TestConsoleClosePreviewWhileCaravanaStops(t *testing.T) {
	e := previewWithAnApp(t)
	base, stopping := context.WithCancelCause(context.Background())
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.BaseContext = func(net.Listener) context.Context { return base }
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	unlock := e.Svc.HoldAppLockForTests("shop--pr-3--web")
	defer unlock()
	go func() {
		time.Sleep(200 * time.Millisecond) // the close is waiting for the lock
		stopping(service.ErrStopping)
	}()

	resp, body := e.postForm(t, "/projects/shop/previews/pr-3/close", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("close = %d, want 503:\n%s", resp.StatusCode, text(body))
	}
	const want = "Caravana is stopping, so not every app in pr-3 was deleted and the environment stays. Close it again once Caravana is back."
	if !strings.Contains(text(body), want) {
		t.Errorf("the page doesn't say %q:\n%s", want, text(body))
	}
	if strings.Contains(body, `<button type="submit" class="cv-btn cv-btn-danger">`) {
		t.Errorf("the answer still has the Close button:\n%s", text(body))
	}
	if ra := resp.Header.Get("Retry-After"); ra != "30" {
		t.Errorf("Retry-After = %q, want 30", ra)
	}
	if n := e.Nomad.PurgeRequests("shop--pr-3--web"); n != 0 {
		t.Errorf("Nomad was asked to purge %d times", n)
	}
	if _, err := e.Svc.GetApp(context.Background(), "shop--pr-3--web"); err != nil {
		t.Errorf("the app is gone: %v", err)
	}
}

// Caravana stopping while a close is inside an app's delete (the usual case, not a lock wait): that delete finishes
// on its own context, and the close then stops with the same 503 and K17's words, never a 500 or 502. The first
// app is gone; the second and the environment stay.
func TestConsoleClosePreviewStoppedMidDelete(t *testing.T) {
	e := previewWithAnApp(t)
	first := shopWeb("pr-3", "latest") // shop--pr-3--api sorts before shop--pr-3--web
	first.ID = app.Place{Project: "shop", Environment: "pr-3", Name: "api"}.ID()
	first.Services[0].Domains[0].Host = "api.pr-3.shop.example.com"
	e.deploy(t, first)
	e.Nomad.DelayJobPurges(500 * time.Millisecond)
	stopDuringPurge(t, e, "shop--pr-3--api")

	resp, body := e.postForm(t, "/projects/shop/previews/pr-3/close", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("close = %d, want 503:\n%s", resp.StatusCode, text(body))
	}
	const want = "Caravana is stopping, so not every app in pr-3 was deleted and the environment stays. Close it again once Caravana is back."
	if !strings.Contains(text(body), want) {
		t.Errorf("the page doesn't say %q:\n%s", want, text(body))
	}
	if ra := resp.Header.Get("Retry-After"); ra != "30" {
		t.Errorf("Retry-After = %q, want 30", ra)
	}
	ctx := context.Background()
	if _, err := e.Svc.GetApp(ctx, "shop--pr-3--api"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the first app = %v, want it deleted", err)
	}
	if _, err := e.Svc.GetApp(ctx, "shop--pr-3--web"); err != nil {
		t.Errorf("the second app is gone: %v", err)
	}
	if ok, err := e.Store.EnvironmentExists(ctx, "shop", "pr-3"); err != nil || !ok {
		t.Errorf("the environment = %v, %v, want it kept", ok, err)
	}
}

// stopDuringPurge serves the console on a server whose base context Caravana's stop cancels, the moment Nomad
// gets the purge of job id (that app's delete is under way), and points e at it.
func stopDuringPurge(t *testing.T, e *consoleEnv, id string) {
	t.Helper()
	base, stopping := context.WithCancelCause(context.Background())
	srv := httptest.NewUnstartedServer(e.Server.routes())
	srv.Config.BaseContext = func(net.Listener) context.Context { return base }
	srv.Start()
	t.Cleanup(srv.Close)
	e.URL = srv.URL
	arrivals := e.Nomad.PurgeArrivals()
	go func() {
		for got := range arrivals {
			if got == id {
				stopping(service.ErrStopping)
				return
			}
		}
	}()
}

// Caravana stopping while a close is inside the delete of its last app: that delete and the environment's finish
// on their own contexts, so the close ends as usual (303) and the preview is closed, never K17's "not every app
// was deleted".
func TestConsoleClosePreviewStoppedDuringItsLastApp(t *testing.T) {
	e := previewWithAnApp(t)
	e.Nomad.DelayJobPurges(300 * time.Millisecond)
	stopDuringPurge(t, e, "shop--pr-3--web")

	resp, body := e.postForm(t, "/projects/shop/previews/pr-3/close", nil)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("close = %d, want 303:\n%s", resp.StatusCode, text(body))
	}
	ctx := context.Background()
	if _, err := e.Svc.GetApp(ctx, "shop--pr-3--web"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the app = %v, want it deleted", err)
	}
	if ok, err := e.Store.EnvironmentExists(ctx, "shop", "pr-3"); err != nil || ok {
		t.Errorf("the environment = %v, %v, want it deleted", ok, err)
	}
}
