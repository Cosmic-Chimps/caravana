package deploy

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
)

// A register whose deadline ran out is told apart from every other failure (task tsc2): the
// service looks for the job Nomad may have taken, and needs what the call sent to follow it.
func TestRegisterUnanswered(t *testing.T) {
	tests := []struct {
		name string
		// run makes the failing Register and returns its error.
		run  func(t *testing.T, d *Deployer, n *deploytest.Nomad) error
		want bool
	}{
		{
			name: "the deadline runs out while Nomad holds the register",
			run: func(t *testing.T, d *Deployer, n *deploytest.Nomad) error {
				n.HoldJobRegisters(func() {})
				ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
				defer cancel()
				_, err := d.Register(ctx, whoami(), deployment("d1"), ownsIDs(), nil, nil)
				return err
			},
			want: true,
		},
		{
			name: "the deadline ran out before the register: an earlier call (reading the job) was cut short",
			run: func(t *testing.T, d *Deployer, n *deploytest.Nomad) error {
				ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
				defer cancel()
				_, err := d.Register(ctx, whoami(), deployment("d1"), ownsIDs(), nil, nil)
				return err
			},
		},
		{
			name: "the caller cancels while Nomad holds the register: no deadline",
			run: func(t *testing.T, d *Deployer, n *deploytest.Nomad) error {
				ctx, cancel := context.WithCancel(context.Background())
				n.HoldJobRegisters(cancel)
				_, err := d.Register(ctx, whoami(), deployment("d1"), ownsIDs(), nil, nil)
				return err
			},
		},
		{
			name: "Nomad answers with a refusal",
			run: func(t *testing.T, d *Deployer, n *deploytest.Nomad) error {
				n.RejectNext(http.StatusBadRequest, "missing driver")
				_, err := d.Register(context.Background(), whoami(), deployment("d1"), ownsIDs(), nil, nil)
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			err := tt.run(t, d, nomad)
			if err == nil {
				t.Fatal("Register succeeded")
			}
			sent, ok := RegisterUnanswered(err)
			if ok != tt.want {
				t.Fatalf("RegisterUnanswered(%v) = %v, want %v", err, ok, tt.want)
			}
			if !tt.want {
				return
			}
			// The words are the ones cutShort says, which the service and the console match on.
			if !errors.Is(err, ErrNomadUnavailable) || !errors.Is(err, context.DeadlineExceeded) ||
				!strings.HasPrefix(err.Error(), "nomad unavailable: register job whoami: Nomad at ") ||
				!strings.HasSuffix(err.Error(), " didn't answer in time") {
				t.Errorf("error = %q, want cutShort's words, wrapping ErrNomadUnavailable and DeadlineExceeded", err)
			}
			if sent.Markers["web"] != "d1" || sent.JobVersion != nil {
				t.Errorf("sent = %+v, want the markers the call sent (web: d1) and no version", sent)
			}
		})
	}
}
