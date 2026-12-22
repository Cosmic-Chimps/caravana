package service

import (
	"context"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy"
)

// NomadReadLimit is how long one request may wait for Nomad, in total, over every call it makes to
// Nomad on the request's own context: the reads of a page or an API GET, and the reads and short writes of
// a post. When Nomad stalls the request answers after this long, saying "Nomad didn't answer in time"
// (NomadTimedOutWords), instead of loading until the browser gives up.
//
// It is well under the server's 30 s write timeout, so that after it the answer still has its time. A
// healthy Nomad answers these calls in well under a second and a loaded 2 GB VM in a few, so 10 s is
// several times that: it cuts a Nomad that stalls, not one that is slow. A request may wait for one
// other thing beside Nomad, and both fit in the 30 s: the Logs readers' 5 s for lines, a notification's
// delivery or a registry's test (10 s each), a secret provider's probe or a DNS zone's calls to its
// provider (15 s each). The server's agent gives up on its own requests after 20 s. An action that runs
// on a budget of its own gets that budget less what the request already waited (budgetAfter).
//
// The clock is per request and counts only the time Nomad is being asked (deploy.WithReadLimit): a
// request with several calls waits at most one limit, and one that waited for the store, a lock or a
// Logs turn has lost none of it.
const NomadReadLimit = 10 * time.Second

// LimitNomadReads puts a request's Nomad clock in its context. The console's and the API's route tables
// do it for every route that is not a stream, but for the posts that wait longer (each package's
// postlimit.go). A background pass has no clock.
func (s *Service) LimitNomadReads(ctx context.Context) context.Context {
	return deploy.WithReadLimit(ctx, s.nomadReadLimit)
}

// ownTime is ctx for work that outlives the request or has a budget of its own: not cancelled with it, and
// off its Nomad clock. (In Go a context's values follow it through context.WithoutCancel, the clock too.)
func ownTime(ctx context.Context) context.Context {
	return deploy.WithoutReadLimit(context.WithoutCancel(ctx))
}

// budgetAfter is the budget of an action a request asked for: the deploy budget less what the request
// already waited for Nomad, so that both fit before the write timeout. Read it from the request's
// context, before ownTime drops the clock.
func (s *Service) budgetAfter(req context.Context) time.Duration {
	return s.budget - deploy.NomadTimeUsed(req)
}

// spendIfStalled leaves the request's clock nothing when the work done for it on own, a budget of its
// own, waited out a Nomad that doesn't answer: the budget ran out, or err says so. The request has waited
// long enough, so the page it draws next asks Nomad nothing more and says it can't be read. Call it before
// own is cancelled.
func spendIfStalled(req, own context.Context, err error) {
	if own.Err() != nil || (err != nil && NomadTimedOut(err.Error())) {
		deploy.SpendReadLimit(req)
	}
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
