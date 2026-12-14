package deploy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/secrets"
)

// TestNomadCallErrors walks the two helpers that turn a failed Nomad call into an error
// (Deployer.callError and Variables.error) through each way a call fails: a context that ended keeps
// its error and never says that Nomad is unreachable, and every failure still matches
// ErrNomadUnavailable as the callers expect.
func TestNomadCallErrors(t *testing.T) {
	const token = "s3cret-sentinel-token"
	hang := func(context.CancelFunc) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	}
	tests := []struct {
		name string
		// serve is Nomad's side; nil is a Nomad that can't be reached. cancel ends the call's context.
		serve          func(cancel context.CancelFunc) http.Handler
		timeout        time.Duration // the call's deadline, or 0 for none
		ctxErr         error         // the context error the result must wrap, or nil for none
		nomadDown      bool          // Variables.error matches ErrNomadUnavailable too
		wantWords      string        // in both messages
		sayUnreachable bool          // the messages say "Nomad is unreachable"
	}{
		{name: "network error", nomadDown: true, wantWords: "Nomad is unreachable at", sayUnreachable: true},
		{
			name:      "403",
			serve:     func(context.CancelFunc) http.Handler { return answer(http.StatusForbidden, "Permission denied") },
			wantWords: "Nomad refused the token",
		},
		{
			name:      "another status",
			serve:     func(context.CancelFunc) http.Handler { return answer(http.StatusInternalServerError, "boom") },
			wantWords: "Nomad answered 500: boom",
		},
		{
			name: "context cancelled while Nomad hasn't answered",
			serve: func(cancel context.CancelFunc) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					cancel() // the request has arrived: the caller goes away
					<-r.Context().Done()
				})
			},
			ctxErr: context.Canceled, nomadDown: true, wantWords: "read node n1: cancelled before Nomad at",
		},
		{
			name: "deadline while Nomad hasn't answered", serve: hang, timeout: 20 * time.Millisecond,
			ctxErr: context.DeadlineExceeded, nomadDown: true, wantWords: "didn't answer in time",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			if tt.timeout > 0 {
				ctx, cancel = context.WithTimeout(context.Background(), tt.timeout)
			}
			defer cancel()
			var srv *httptest.Server
			if tt.serve == nil {
				srv = httptest.NewServer(http.NotFoundHandler())
				srv.Close()
			} else {
				srv = httptest.NewServer(tt.serve(cancel))
				defer srv.Close()
			}
			client, err := NewNomadClient(srv.URL, token)
			if err != nil {
				t.Fatalf("NewNomadClient: %v", err)
			}
			_, _, raw := client.Nodes().Info("n1", (&api.QueryOptions{}).WithContext(ctx))
			if raw == nil {
				t.Fatal("the call didn't fail")
			}
			d := New(client, &registry.Client{}, labSettings)
			v := NewVariables(client)
			for _, got := range []struct {
				helper string
				err    error
				kinds  []error
			}{
				{"callError", d.callError("read node n1", raw), []error{ErrNomadUnavailable}},
				{"Variables.error", v.error("read node n1", raw), []error{secrets.ErrUnavailable}},
			} {
				if got.helper == "Variables.error" && tt.nomadDown {
					got.kinds = append(got.kinds, ErrNomadUnavailable)
				}
				for _, kind := range got.kinds {
					if !errors.Is(got.err, kind) {
						t.Errorf("%s = %v, want it to match %v", got.helper, got.err, kind)
					}
				}
				for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
					if want := ctxErr == tt.ctxErr; errors.Is(got.err, ctxErr) != want {
						t.Errorf("%s = %v: errors.Is(%v) = %t, want %t", got.helper, got.err, ctxErr, !want, want)
					}
				}
				msg := got.err.Error()
				if !strings.Contains(msg, tt.wantWords) {
					t.Errorf("%s = %q, want it to say %q", got.helper, msg, tt.wantWords)
				}
				if strings.Contains(msg, "unreachable") != tt.sayUnreachable {
					t.Errorf("%s = %q: says unreachable = %t, want %t", got.helper, msg, !tt.sayUnreachable, tt.sayUnreachable)
				}
				if strings.Contains(msg, token) {
					t.Errorf("%s = %q holds the token", got.helper, msg)
				}
				if strings.Contains(msg, "context canceled") || strings.Contains(msg, "context deadline exceeded") {
					t.Errorf("%s = %q repeats Go's words for the context", got.helper, msg)
				}
			}
		})
	}
}

// TestNomadCallErrorsDialTimeout: a connect that ran out of the transport's own time matches
// context.DeadlineExceeded in Go's net package while the caller's context is live; it is a Nomad that
// can't be reached, and must read as one. A dial its caller cancelled is a cancellation.
func TestNomadCallErrorsDialTimeout(t *testing.T) {
	client, err := NewNomadClient("http://10.255.255.1:4646", "")
	if err != nil {
		t.Fatalf("NewNomadClient: %v", err)
	}
	d, v := New(client, &registry.Client{}, labSettings), NewVariables(client)
	dial := func(cause error) error {
		return &url.Error{Op: "Get", URL: "http://10.255.255.1:4646/v1/node/n1",
			Err: &net.OpError{Op: "dial", Net: "tcp", Err: cause}}
	}
	timedOut := dial(timeoutError{})
	if !errors.Is(timedOut, context.DeadlineExceeded) {
		t.Fatal("the test's dial timeout doesn't match context.DeadlineExceeded, as Go's does")
	}
	for _, got := range []error{d.callError("read node n1", timedOut), v.error("read node n1", timedOut)} {
		if !errors.Is(got, ErrNomadUnavailable) || errors.Is(got, context.DeadlineExceeded) || !strings.Contains(got.Error(), "Nomad is unreachable at") {
			t.Errorf("dial timeout: %v, want Nomad unreachable and not the context's deadline", got)
		}
	}
	// Go's transport returns the request context's bare error when the caller goes away (the
	// httptest cases above); this case guards cutShort's dial check, not a path the transport takes.
	for _, got := range []error{d.callError("read node n1", dial(context.Canceled)), v.error("read node n1", dial(context.Canceled))} {
		if !errors.Is(got, ErrNomadUnavailable) || !errors.Is(got, context.Canceled) || strings.Contains(got.Error(), "unreachable") {
			t.Errorf("cancelled dial: %v, want the cancellation", got)
		}
	}
}

// timeoutError is a timeout as Go's net package makes one for a dial past its own limit.
type timeoutError struct{}

func (timeoutError) Error() string        { return "i/o timeout" }
func (timeoutError) Timeout() bool        { return true }
func (timeoutError) Is(target error) bool { return target == context.DeadlineExceeded }

// answer is a handler that answers every request status and body.
func answer(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, body, status) })
}
