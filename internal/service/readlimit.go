package service

import (
	"context"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
)

// NomadReadLimit is how long one request may wait for Nomad, in total, over every read it makes of
// Nomad: the console's pages and the API's GET reads. When Nomad stalls the page answers after this
// long, saying "Nomad didn't answer in time" (NomadTimedOutWords), instead of loading until the
// browser gives up.
//
// It is well under the server's 30 s write timeout, so that after it the page still has the time for
// the store, a turn at the Logs readers with their own 5 s budget for lines, and the rendering. A
// healthy Nomad answers these reads in well under a second and a loaded 2 GB VM in a few, so 10 s is
// several times that: it cuts a Nomad that stalls, not one that is slow.
//
// The clock is per request and counts only the time Nomad is being asked (deploy.WithReadLimit): a
// page with several reads waits at most one limit, and a request that waited for the store or a Logs
// turn has lost none of it.
const NomadReadLimit = 10 * time.Second

// LimitNomadReads marks a request's context so that the Nomad reads made under it have the read limit.
// The console's and the API's route tables mark every GET; a post, a background pass and a stream are
// not marked and keep waiting as they did.
func (s *Service) LimitNomadReads(ctx context.Context) context.Context {
	return deploy.WithReadLimit(ctx, s.nomadReadLimit)
}

// SetNomadReadLimitForTests sets the limit of LimitNomadReads (10 s), so a test of a stalled Nomad needs
// no ten seconds.
func (s *Service) SetNomadReadLimitForTests(d time.Duration) {
	s.nomadReadLimit = d
}

// HoldLogTurnsForTests takes every turn at the log readers (logSem), so that a Logs or Requests read waits for
// its turn until release is called: a busy installation, for a test of what a page says while it waits.
func (s *Service) HoldLogTurnsForTests() (release func()) {
	for range cap(s.logSem) {
		s.logSem <- struct{}{}
	}
	return func() {
		for range cap(s.logSem) {
			<-s.logSem
		}
	}
}
