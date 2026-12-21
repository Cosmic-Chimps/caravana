package deploytest

import (
	"net/http"
	"strings"
	"time"
)

// readStall is a rule that makes some GET requests wait, as a Nomad that stalls does.
type readStall struct {
	prefixes []string
	arrived  chan string
	release  chan struct{}
}

// holds says whether r is one of the requests the rule keeps.
func (s *readStall) holds(r *http.Request) bool {
	if r.Method != http.MethodGet {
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
