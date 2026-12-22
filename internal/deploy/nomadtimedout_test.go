package deploy_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app/apptest"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// dialTimeout is a timeout as Go's net package makes one for a dial past its own limit: it matches
// context.DeadlineExceeded, though no context of the caller's ended.
type dialTimeout struct{}

func (dialTimeout) Error() string        { return "i/o timeout" }
func (dialTimeout) Timeout() bool        { return true }
func (dialTimeout) Is(target error) bool { return target == context.DeadlineExceeded }

// TestNomadTimedOutMatchesWhatDeployWords is the guard that ties deploy's cutShort words to
// service.NomadTimedOut. The service and the console decide "Nomad didn't answer in time" by that text
// test (never by errors.Is(err, context.DeadlineExceeded), which a dial timeout matches too), so
// rewording cutShort without the test would quietly turn every page back to "couldn't be reached".
// It takes the real error of Deployer.Register and of Variables.Replace against a Nomad that never
// answers, under a short deadline, and asks the test about both; a dial that timed out, through the
// same helpers, is Nomad unreachable and must not match.
func TestNomadTimedOutMatchesWhatDeployWords(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	client, err := deploy.NewNomadClient(srv.URL, "")
	if err != nil {
		t.Fatalf("NewNomadClient: %v", err)
	}
	d := deploy.New(client, &registry.Client{}, nomadjob.Settings{Entrypoint: "websecure", DefaultCPUMHz: 100, DefaultMemoryMB: 64, DefaultMemoryMaxMB: 256})
	v := deploy.NewVariables(client)
	w := apptest.Whoami()

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, registerErr := d.Register(ctx, w.App, w.Deployment, func(context.Context, string) (bool, error) { return true, nil }, nil, nil)

	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	replaceErr := v.Replace(ctx, w.App.ID, w.Deployment.ID, secrets.Sets{})

	for _, got := range []struct {
		call string
		err  error
	}{{"Deployer.Register", registerErr}, {"Variables.Replace", replaceErr}} {
		if got.err == nil {
			t.Errorf("%s against a Nomad that never answers succeeded", got.call)
			continue
		}
		if !service.NomadTimedOut(got.err.Error()) {
			t.Errorf("service.NomadTimedOut(%s's error %q) = false, want true: a deadline must read \"Nomad didn't answer in time\"", got.call, got.err)
		}
	}

	dial := &url.Error{Op: "Get", URL: srv.URL + "/v1/job/whoami",
		Err: &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeout{}}}
	if !errors.Is(dial, context.DeadlineExceeded) {
		t.Fatal("the test's dial timeout doesn't match context.DeadlineExceeded, as Go's does")
	}
	for _, got := range []struct {
		call string
		err  error
	}{{"callError", deploy.CallErrorForTest(d, "read job whoami", dial)}, {"Variables.error", deploy.VariablesErrorForTest(v, "read job whoami", dial)}} {
		if service.NomadTimedOut(got.err.Error()) {
			t.Errorf("service.NomadTimedOut(%s's dial timeout %q) = true, want false: a dial that timed out is Nomad unreachable", got.call, got.err)
		}
	}
}

// TestNomadCauseOfWhatDeployWords ties an action's three sentences to deploy's words: a stall
// (service.NomadTimedOut), a Nomad that wasn't reached (service.NomadNotReached: unreachable, or a cancelled
// call) and Nomad answering with an error, whose cause (service.NomadCause) has none of Caravana's wrappers.
func TestNomadCauseOfWhatDeployWords(t *testing.T) {
	const token = "s3cret-sentinel-cause"
	status := func(code int) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "boom", code)
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	deployer := func(address string) *deploy.Deployer {
		client, err := deploy.NewNomadClient(address, "")
		if err != nil {
			t.Fatalf("NewNomadClient: %v", err)
		}
		return deploy.New(client, &registry.Client{}, nomadjob.Settings{})
	}
	save := func(ctx context.Context, address string) error {
		return deployer(address).SaveDNSZoneToken(ctx, "example.com", token)
	}
	silent := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server only notices the caller leaving once the body is read
		<-r.Context().Done()
	}))
	t.Cleanup(silent.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	gone, leave := context.WithCancel(context.Background())
	leave()
	dial := &url.Error{Op: "Put", URL: closed.URL, Err: &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeout{}}}

	const (
		stalled = iota
		notReached
		answered
	)
	for _, tc := range []struct {
		name  string
		err   error
		kind  int
		cause string // what the cause starts with
	}{
		{"403", save(context.Background(), status(http.StatusForbidden).URL), answered, "Nomad refused the token (write caravana/dns/example~com)"},
		{"500", save(context.Background(), status(http.StatusInternalServerError).URL), answered, "write caravana/dns/example~com: Nomad answered 500: boom"},
		{"dial refused", save(context.Background(), closed.URL), notReached, "Nomad is unreachable at " + closed.URL},
		{"dial timeout", deploy.CallErrorForTest(deployer(closed.URL), "write x", dial), notReached, "Nomad is unreachable at " + closed.URL},
		{"stall", save(short, silent.URL), stalled, "write caravana/dns/example~com: Nomad at " + silent.URL + " didn't answer in time"},
		{"cancelled", save(gone, silent.URL), notReached, "write caravana/dns/example~com: cancelled before Nomad at " + silent.URL + " answered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatal("the call succeeded")
			}
			text := tc.err.Error()
			if got := service.NomadTimedOut(text); got != (tc.kind == stalled) {
				t.Errorf("NomadTimedOut(%q) = %v", text, got)
			}
			if got := service.NomadNotReached(text); got != (tc.kind == notReached) {
				t.Errorf("NomadNotReached(%q) = %v", text, got)
			}
			// As it comes from deploy, under a caller's context, and as Git access words it.
			git := "write the Git access: " + secrets.ErrUnavailable.Error() + " (" + text + ")"
			for _, wrapped := range []string{text, "order certificates: " + text, git} {
				got := service.NomadCause(wrapped)
				if !strings.HasPrefix(got, tc.cause) {
					t.Errorf("NomadCause(%q) = %q, want it to start %q", wrapped, got, tc.cause)
				}
				for _, not := range []string{"nomad unavailable:", "nomad rejected the job:", "Git access", token} {
					if strings.Contains(got, not) {
						t.Errorf("NomadCause(%q) = %q holds %q", wrapped, got, not)
					}
				}
				if tc.name == "500" && !strings.HasSuffix(got, "boom") {
					t.Errorf("NomadCause(%q) = %q, want it to end with what Nomad said", wrapped, got)
				}
			}
		})
	}
}
