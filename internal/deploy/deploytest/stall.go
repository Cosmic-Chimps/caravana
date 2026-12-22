package deploytest

import (
	"net/http"
	"strings"
	"time"
)

// readStall is a rule that makes some requests wait, as a Nomad that stalls does: the GETs, or with writes
// every other method.
type readStall struct {
	writes   bool
	applied  bool // a held write has already happened (StallAppliedWrites)
	broken   bool // the connection is closed once the request has arrived (BreakWrites, BreakAppliedWrites)
	prefixes []string
	arrived  chan string
	release  chan struct{}
}

// holds says whether r is one of the requests the rule keeps.
func (s *readStall) holds(r *http.Request) bool {
	if (r.Method == http.MethodGet) == s.writes {
		return false
	}
	if len(s.prefixes) == 0 {
		return true
	}
	for _, p := range s.prefixes {
		if strings.HasPrefix(r.URL.Path, p) {
			return true
		}
	}
	return false
}

// StallReads makes every GET request whose path starts with one of prefixes (every GET when there
// are none) wait, as a Nomad that stalls does, until its request ends (the caller gave up) or
// ReleaseReads is called. It returns a channel that gets the path of each request as it arrives, so a
// test waits for the event, not for a timer. A second call replaces the rule and its channel.
func (n *Nomad) StallReads(prefixes ...string) <-chan string {
	s := &readStall{prefixes: prefixes, arrived: make(chan string, 1024), release: make(chan struct{})}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stalled != nil {
		close(n.stalled.release)
	}
	n.stalled = s
	return s.arrived
}

// ReleaseReads undoes StallReads: the requests that wait are answered as usual, and the next ones too.
func (n *Nomad) ReleaseReads() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stalled != nil {
		close(n.stalled.release)
		n.stalled = nil
	}
}

// StallWrites is StallReads for the requests that change something (every method but GET). A Nomad that
// takes one after the caller gave up is not modelled: a held write that ends with its request changes nothing.
func (n *Nomad) StallWrites(prefixes ...string) <-chan string {
	s := &readStall{writes: true, prefixes: prefixes, arrived: make(chan string, 1024), release: make(chan struct{})}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stalledWrites != nil {
		close(n.stalledWrites.release)
	}
	n.stalledWrites = s
	return s.arrived
}

// StallAppliedWrites is StallWrites for a Nomad that takes the write and doesn't answer: the change is made,
// and the answer waits. The channel gets a path once its change is made. It replaces StallWrites' rule, and
// ReleaseWrites undoes it.
func (n *Nomad) StallAppliedWrites(prefixes ...string) <-chan string {
	s := &readStall{writes: true, applied: true, prefixes: prefixes, arrived: make(chan string, 1024), release: make(chan struct{})}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stalledWrites != nil {
		close(n.stalledWrites.release)
	}
	n.stalledWrites = s
	return s.arrived
}

// BreakAppliedWrites is BreakWrites for writes that happen all the same: the connection is lost after the change.
func (n *Nomad) BreakAppliedWrites(prefixes ...string) { n.breakWrites(true, prefixes) }

// BreakWrites makes every request that changes something, on a path that starts with one of prefixes,
// lose its connection once it has arrived: the call left, and the caller can't know what became of it. It
// replaces StallWrites' rule, and ReleaseWrites undoes it.
func (n *Nomad) BreakWrites(prefixes ...string) { n.breakWrites(false, prefixes) }

func (n *Nomad) breakWrites(applied bool, prefixes []string) {
	s := &readStall{writes: true, broken: true, applied: applied, prefixes: prefixes, arrived: make(chan string, 1), release: make(chan struct{})}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stalledWrites != nil {
		close(n.stalledWrites.release)
	}
	n.stalledWrites = s
}

// ReleaseWrites undoes StallWrites.
func (n *Nomad) ReleaseWrites() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stalledWrites != nil {
		close(n.stalledWrites.release)
		n.stalledWrites = nil
	}
}

// DelayReads makes every GET request whose path starts with one of prefixes (every GET when there are none)
// wait d before it is answered as usual, as a Nomad that is slow but does answer; a request that ends first
// gets no answer. A d of 0 undoes it.
func (n *Nomad) DelayReads(d time.Duration, prefixes ...string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if d <= 0 {
		n.slow, n.slowBy = nil, 0
		return
	}
	n.slow, n.slowBy = &readStall{prefixes: prefixes}, d
}
