package deploy

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// The request's Nomad limit: a page or a post that asks Nomad must answer even when Nomad stalls
// (75bk). The clock is kept here, not in the Nomad client's transport, because only Deployer knows when
// one of its calls starts and ends, and because the Nomad client type-asserts *http.Transport for its
// node clients and websockets, so a wrapping transport would break them (constitution VI: Nomad-specific
// code stays in this package).
//
// WithReadLimit puts one clock in a request's context. Each method of Deployer and Variables that only
// reads Nomad asks it for a deadline (limitRead), and each short write (a variable, a purge, a stop) asks
// the same clock (limitWrite). When the deadline runs out the Nomad call fails with
// context.DeadlineExceeded while the request itself is still alive, which callError words "Nomad at
// <address> didn't answer in time": the words service.NomadTimedOut tests for. Work with a limit of
// its own (a deploy, a delete, a follow) hides the clock (WithoutReadLimit).

// errReadLimit is the cause (context.Cause) of a read that the clock's deadline ended, so a read can tell
// the request's limit from a deadline of its caller's own (endedRead). It wraps context.DeadlineExceeded:
// net/http reports a context's cause in place of its error, and cutShort must still see a deadline.
var errReadLimit = fmt.Errorf("the request's time for Nomad ran out: %w", context.DeadlineExceeded)

// readClockKey is the context key of a request's readClock.
type readClockKey struct{}

// readClock is one request's allowance of Nomad time. It counts only the time during which at least
// one limited call of the request is going: the store, a wait for a read turn and rendering between
// calls cost nothing, and calls that run at once share one deadline, so a request waits at most limit
// for Nomad in total (not once per call).
type readClock struct {
	limit time.Duration
	now   func() time.Time

	mu    sync.Mutex
	used  time.Duration // Nomad time of the busy spells that ended
	busy  int           // reads going now
	since time.Time     // start of the current busy spell, while busy > 0
}

// WithReadLimit returns ctx with a new clock that allows limit of Nomad time to the limited calls
// made under it. A limit of 0 or less sets none.
func WithReadLimit(ctx context.Context, limit time.Duration) context.Context {
	if limit <= 0 {
		return ctx
	}
	return context.WithValue(ctx, readClockKey{}, &readClock{limit: limit, now: time.Now})
}

// WithoutReadLimit returns ctx with any clock hidden, for calls that must not be cut: a follow, a
// download, a terminal, and work with a budget of its own. It is the caller's own long wait or its own
// deadline.
func WithoutReadLimit(ctx context.Context) context.Context {
	return context.WithValue(ctx, readClockKey{}, (*readClock)(nil))
}

// limitRead is called first by every Deployer method that only reads Nomad:
//
//	ctx, done := limitRead(ctx)
//	defer done()
//
// With no clock in ctx it returns ctx and a function that does nothing. With one, it returns a
// context that ends when the request has spent its Nomad time, and a done function that ends the
// read. A request that has spent all of it gets a context already past its deadline, so its next read
// fails at once with "didn't answer in time": Nomad was asked and the request's time for it is used up.
func limitRead(ctx context.Context) (context.Context, context.CancelFunc) {
	c, _ := ctx.Value(readClockKey{}).(*readClock)
	if c == nil {
		return ctx, func() {}
	}
	left := c.start()
	ctx, cancel := context.WithTimeoutCause(ctx, left, errReadLimit)
	return ctx, func() {
		cancel()
		c.end()
	}
}

// limitWrite is limitRead for a short write: a variable, a purge, a stop. The clock and what a spent one
// does are the same. It has a name of its own because a write that ran out may have been applied all the
// same: its caller must say "may", and look before calling it failed.
func limitWrite(ctx context.Context) (context.Context, context.CancelFunc) {
	return limitRead(ctx)
}

// NomadTimeUsed is how much of its clock ctx's request has spent waiting for Nomad; 0 without a clock.
// Work that then gets a budget of its own takes it off, so that both still fit before the write timeout.
func NomadTimeUsed(ctx context.Context) time.Duration {
	c, _ := ctx.Value(readClockKey{}).(*readClock)
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy == 0 {
		return c.used
	}
	return c.used + c.now().Sub(c.since)
}

// SpendReadLimit leaves ctx's clock no time: the request's next limited call fails at once with "didn't
// answer in time". It is for a request whose own-budget work already waited out a stalled Nomad, so that
// the page it then draws asks Nomad nothing more. Without a clock it does nothing.
func SpendReadLimit(ctx context.Context) {
	c, _ := ctx.Value(readClockKey{}).(*readClock)
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.used = max(c.used, c.limit)
}

// start opens a read and returns the Nomad time the request has left, which is zero or negative when
// it has spent it all.
func (c *readClock) start() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.busy == 0 {
		c.since = now
	}
	c.busy++
	return c.limit - c.used - now.Sub(c.since)
}

// end closes a read; when it was the last one going, the busy spell is added to the time used.
func (c *readClock) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.busy--
	if c.busy == 0 {
		c.used += c.now().Sub(c.since)
	}
}
