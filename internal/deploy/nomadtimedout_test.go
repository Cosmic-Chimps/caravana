package deploy_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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
