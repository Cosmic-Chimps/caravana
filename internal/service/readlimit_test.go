package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
)

// errStalled is the error a Nomad read has when Caravana's own limit cut it (deploy's cutShort words).
var errStalled = fmt.Errorf("%w: list copies: Nomad at http://n:4646 didn't answer in time", deploy.ErrNomadUnavailable)

// errUnreachable is a Nomad that can't be reached at all.
var errUnreachable = fmt.Errorf("%w: Nomad is unreachable at http://n:4646 (list copies): connection refused", deploy.ErrNomadUnavailable)

// The needs-you list says "didn't answer in time" only when at least one read failed and every failed one was
// a stall.
func TestOnlyStalls(t *testing.T) {
	for _, tc := range []struct {
		name string
		errs []error
		want bool
	}{
		{"nothing failed", []error{nil, nil}, false},
		{"one stall", []error{errStalled, nil}, true},
		{"two stalls", []error{errStalled, errStalled}, true},
		{"the other read stalled", []error{nil, errStalled}, true},
		{"unreachable", []error{errUnreachable, nil}, false},
		{"a stall and an unreachable read", []error{errStalled, errUnreachable}, false},
		{"an unreachable read and a stall", []error{errUnreachable, errStalled}, false},
		{"a dial that timed out is unreachable", []error{fmt.Errorf("%w: Nomad is unreachable at x (list copies): dial tcp: i/o timeout", deploy.ErrNomadUnavailable)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := onlyStalls(tc.errs...); got != tc.want {
				t.Errorf("onlyStalls = %v, want %v", got, tc.want)
			}
		})
	}
}

// A marked request has the limit: a Nomad that stalls ends the needs-you list's read at the limit, and the list says
// that copies are unknown because Nomad didn't answer in time; an unreachable Nomad says only that they are unknown.
func TestAttentionSaysWhyCopiesAreUnknown(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	rec, err := e.svc.Deploy(ctx, whoami(), app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	waitFinal(t, e.store, rec.Deployment.ID)

	t.Run("stalled", func(t *testing.T) {
		e.svc.SetNomadReadLimitForTests(100 * time.Millisecond)
		e.nomad.StallReads()
		t.Cleanup(e.nomad.ReleaseReads)
		got, err := e.svc.Attention(e.svc.LimitNomadReads(ctx))
		if err != nil || !got.CopiesUnknown || !got.CopiesTimedOut {
			t.Errorf("Attention = %+v, %v; want copiesUnknown and copiesTimedOut", got, err)
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		e.nomad.ReleaseReads()
		e.nomad.Down()
		got, err := e.svc.Attention(e.svc.LimitNomadReads(ctx))
		if err != nil || !got.CopiesUnknown || got.CopiesTimedOut {
			t.Errorf("Attention = %+v, %v; want copiesUnknown and not copiesTimedOut", got, err)
		}
	})
}

// LimitNomadReads gives a context the limit, and the limit is the service's.
func TestLimitNomadReadsMarksTheContext(t *testing.T) {
	e := newEnv(t)
	if NomadReadLimit != 10*time.Second {
		t.Errorf("NomadReadLimit = %v: the limit sits well under the server's 30 s write timeout (cmd/caravana)", NomadReadLimit)
	}
	rec, err := e.svc.Deploy(context.Background(), whoami(), app.TriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	waitFinal(t, e.store, rec.Deployment.ID)
	e.nomad.StallReads()
	t.Cleanup(e.nomad.ReleaseReads)
	e.svc.SetNomadReadLimitForTests(100 * time.Millisecond)

	_, err = e.svc.Copies(e.svc.LimitNomadReads(context.Background()), "whoami")
	if !errors.Is(err, deploy.ErrNomadUnavailable) || !NomadTimedOut(err.Error()) {
		t.Errorf("Copies on a marked context against a stalled Nomad = %v, want a stall", err)
	}
}
