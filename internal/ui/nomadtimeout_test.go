package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// shortError is the shape of deploy's cutShort error: its words, and the context's error under them.
type shortError struct {
	words string
	ctx   error
}

func (e *shortError) Error() string { return e.words }
func (e *shortError) Unwrap() error { return e.ctx }

// A Nomad call that Caravana's own time limit cut short, as register.go wraps it.
func nomadDidntAnswer() error {
	short := &shortError{"register job x: Nomad at http://x didn't answer in time", context.DeadlineExceeded}
	return fmt.Errorf("%w: %w", deploy.ErrNomadUnavailable, short)
}

// A dial that timed out: errors.Is(err, context.DeadlineExceeded) is true for it too, but it is Nomad
// unreachable, and the refusals tell the two apart by the words, not by the context's error.
func nomadDialTimedOut() error {
	dial := &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}
	return fmt.Errorf("%w: Nomad is unreachable at http://x (register job x): %w", deploy.ErrNomadUnavailable, dial)
}

const (
	didntAnswerNotice  = "Nomad didn't answer in time, so the deploy didn't start."
	unreachableDeploy  = "Nomad couldn't be reached right now, so nothing was deployed."
	unreachableOnForms = "Nomad can't be reached, so nothing was deployed."
)

func TestRefusalsSayNomadDidntAnswerInTime(t *testing.T) {
	t.Run("the deploy form", func(t *testing.T) {
		recorded := func(err error) error { return &service.DeployError{AppID: "x", DeploymentID: "d1", Err: err} }
		for _, tc := range []struct {
			err  error
			want string
		}{
			{recorded(nomadDidntAnswer()), didntAnswerNotice + " The attempt is in the history below."},
			{recorded(nomadDialTimedOut()), unreachableDeploy + " The attempt is in the history below."},
			// Refused before the deploy was recorded.
			{nomadDidntAnswer(), didntAnswerNotice},
			{nomadDialTimedOut(), unreachableDeploy},
		} {
			status, notice, ok := refuseDeploy(&deployForm{}, tc.err)
			if !ok || status != http.StatusBadGateway || notice.String() != tc.want {
				t.Errorf("refuseDeploy = %d, %q, %v; want %q", status, notice.String(), ok, tc.want)
			}
		}
	})
	t.Run("the deploy form, a dial that timed out", func(t *testing.T) {
		err := nomadDialTimedOut()
		if !isDeadline(err) {
			t.Fatal("the test error doesn't wrap context.DeadlineExceeded")
		}
		status, notice, ok := refuseDeploy(&deployForm{}, err)
		if !ok || status != http.StatusBadGateway || notice.String() != unreachableDeploy {
			t.Errorf("refuseDeploy = %d, %q, %v", status, notice.String(), ok)
		}
	})
	t.Run("the new app form", func(t *testing.T) {
		f := &newAppForm{}
		if status, ok := refuseNewApp(f, "x", nomadDidntAnswer()); !ok || status != http.StatusBadGateway || f.Notice.String() != "Nomad didn't answer in time, so the deploy didn't start." {
			t.Errorf("refuseNewApp = %d, %v, %q", status, ok, f.Notice.String())
		}
	})
	t.Run("the new app form, a dial that timed out", func(t *testing.T) {
		f := &newAppForm{}
		if status, ok := refuseNewApp(f, "x", nomadDialTimedOut()); !ok || status != http.StatusBadGateway || f.Notice.String() != unreachableDeploy {
			t.Errorf("refuseNewApp = %d, %v, %q", status, ok, f.Notice.String())
		}
	})
	t.Run("the configure form", func(t *testing.T) {
		for _, tc := range []struct {
			err  error
			want string
		}{{nomadDidntAnswer(), didntAnswerNotice}, {nomadDialTimedOut(), unreachableOnForms}} {
			f := &editForm{}
			if status, ok := refuseEdit(f, app.App{}, tc.err); !ok || status != http.StatusBadGateway || f.Notice.String() != tc.want {
				t.Errorf("refuseEdit(%v) = %d, %v, %q; want %q", tc.err, status, ok, f.Notice.String(), tc.want)
			}
		}
	})
	t.Run("the compose form", func(t *testing.T) {
		for _, tc := range []struct {
			err  error
			want string
		}{{nomadDidntAnswer(), didntAnswerNotice}, {nomadDialTimedOut(), unreachableOnForms}} {
			v := &composeView{}
			if status, ok := v.refuseFailure(&composeDraft{}, app.App{}, "x", tc.err); !ok || status != http.StatusBadGateway || v.Notice.String() != tc.want {
				t.Errorf("refuseFailure(%v) = %d, %v, %q; want %q", tc.err, status, ok, v.Notice.String(), tc.want)
			}
		}
	})
}

func isDeadline(err error) bool { return err != nil && errors.Is(err, context.DeadlineExceeded) }
