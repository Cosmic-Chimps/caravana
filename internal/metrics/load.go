package metrics

import "time"

// The server load rule (CPU and memory), the sibling of the disk rule (disk.go): a server whose CPU
// or memory stays near its limit is an item on the needs-you list, so a box that is about to fall
// over says so before it does.
const (
	// LoadDefaultPercent is the threshold of a new installation (settings can change it, 50 to 99).
	LoadDefaultPercent = 90
	// LoadMinPercent and LoadMaxPercent bound the threshold the owner may set.
	LoadMinPercent = 50
	LoadMaxPercent = 99
	// LoadHold is how long the samples must stay at or above the threshold before the item opens.
	LoadHold = 10 * time.Minute
	// LoadResolveMargin is how many points under the threshold the item stays open: it closes at the
	// first sample below threshold − 5, so a load that wobbles around the line doesn't flap.
	LoadResolveMargin = 5.0
	// LoadMaxGap is the longest time between two usable samples that still counts as one run. A
	// longer gap (Caravana or the sampler was down) breaks a run that hasn't opened: we don't know what
	// the load did in it. It is counted in time, never in samples: the sampler's gap is a minute on a
	// host and ten seconds in the lab.
	LoadMaxGap = 3 * time.Minute
)

// LoadSample is one usable sample of a server's CPU or memory, in percent of what the server has.
type LoadSample struct {
	At      time.Time
	Percent float64
}

// LoadPercent is used / total × 100 for a host row. ok is false when either is unknown (NULL) or the
// total is not positive or used is negative: such a row is skipped, it neither opens nor closes an
// item.
func LoadPercent(used, total *int64) (pct float64, ok bool) {
	if used == nil || total == nil || *total <= 0 || *used < 0 {
		return 0, false
	}
	return float64(*used) * 100 / float64(*total), true
}

// LoadNeedsHistory says a newest sample can have an item open behind it: at or above the threshold
// less the margin. Below that no item can be open, so the history needn't be read.
func LoadNeedsHistory(pct, threshold float64) bool {
	return pct >= threshold-LoadResolveMargin
}

// LoadRun reads a server's samples of one resource, oldest first, and says whether its item is open
// after the newest one and when the run that opened it began.
//
//   - A run begins at the first sample at or above threshold. The item opens at a sample at or above
//     threshold that is at least LoadHold after the run's start, with no sample under threshold in
//     between. A sample under threshold ends the run. A gap of more than LoadMaxGap between two
//     consecutive samples breaks a run that hasn't opened: the sample after the gap begins a new one.
//   - Once open, the item stays open while samples are at or above threshold − LoadResolveMargin, and
//     closes at the first one below (a gap doesn't close it). when is the start of the run that
//     opened it, zero while the item is closed.
//
// The history is what the minute rows hold (48 hours): an item that has been open longer reports the
// start of that history as its start.
func LoadRun(samples []LoadSample, threshold float64) (open bool, when time.Time) {
	var start, prev time.Time // start of the current run (zero: none), time of the previous sample
	for _, s := range samples {
		if open {
			if s.Percent < threshold-LoadResolveMargin {
				open, when, start = false, time.Time{}, time.Time{}
			}
			prev = s.At
			continue
		}
		switch {
		case s.Percent < threshold:
			start = time.Time{}
		case start.IsZero() || s.At.Sub(prev) > LoadMaxGap:
			start = s.At
		}
		if !start.IsZero() && s.At.Sub(start) >= LoadHold {
			open, when = true, start
		}
		prev = s.At
	}
	return open, when
}
