package metrics

import (
	"testing"
	"time"
)

var loadT0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

// loadAt makes samples at minute offsets: {minute, percent}.
func loadAt(pairs ...[2]float64) []LoadSample {
	var out []LoadSample
	for _, p := range pairs {
		out = append(out, LoadSample{At: loadT0.Add(time.Duration(p[0] * float64(time.Minute))), Percent: p[1]})
	}
	return out
}

func minutes(from, to int, pct float64) [][2]float64 {
	var out [][2]float64
	for m := from; m <= to; m++ {
		out = append(out, [2]float64{float64(m), pct})
	}
	return out
}

func join(parts ...[][2]float64) []LoadSample {
	var all [][2]float64
	for _, p := range parts {
		all = append(all, p...)
	}
	return loadAt(all...)
}

func TestLoadRun(t *testing.T) {
	at := func(m int) time.Time { return loadT0.Add(time.Duration(m) * time.Minute) }
	cases := []struct {
		name     string
		samples  []LoadSample
		wantOpen bool
		wantWhen time.Time
	}{
		{"no samples", nil, false, time.Time{}},
		{"nine minutes is not enough", join(minutes(0, 9, 95)), false, time.Time{}},
		{"ten minutes opens at the run's start", join(minutes(0, 10, 95)), true, at(0)},
		{"exactly at the threshold counts", join(minutes(0, 10, 90)), true, at(0)},
		{"just under never starts", join(minutes(0, 30, 89.9)), false, time.Time{}},
		{"a dip under the threshold restarts the run", join(minutes(0, 8, 95), minutes(9, 9, 80), minutes(10, 18, 95)), false, time.Time{}},
		{"a dip under the threshold, then ten minutes more", join(minutes(0, 8, 95), minutes(9, 9, 80), minutes(10, 20, 95)), true, at(10)},
		{"a dip between threshold-5 and the threshold also ends a run that hasn't opened", join(minutes(0, 8, 95), minutes(9, 9, 87), minutes(10, 12, 95)), false, time.Time{}},
		{"a gap of more than 3 minutes breaks a run that hasn't opened", join(minutes(0, 5, 95), minutes(10, 15, 95)), false, time.Time{}},
		{"a gap of 3 minutes does not", loadAt([2]float64{0, 95}, [2]float64{3, 95}, [2]float64{6, 95}, [2]float64{9, 95}, [2]float64{10, 95}), true, at(0)},
		{"after a gap the new run counts from its first sample", join(minutes(0, 5, 95), minutes(10, 20, 95)), true, at(10)},
		{"open stays open while at threshold minus 5", join(minutes(0, 10, 95), minutes(11, 20, 85)), true, at(0)},
		{"open closes below threshold minus 5", join(minutes(0, 10, 95), minutes(11, 11, 84.9)), false, time.Time{}},
		{"closed, then a sample in the band does not reopen", join(minutes(0, 10, 95), minutes(11, 11, 70), minutes(12, 30, 87)), false, time.Time{}},
		{"closed, then a new run reopens with its own start", join(minutes(0, 10, 95), minutes(11, 11, 70), minutes(12, 30, 92)), true, at(12)},
		{"a gap while open keeps it open", join(minutes(0, 10, 95), minutes(60, 61, 95)), true, at(0)},
		{"the lab's ten second samples count by time", func() []LoadSample {
			var out []LoadSample
			for i := 0; i <= 61; i++ {
				out = append(out, LoadSample{At: loadT0.Add(time.Duration(i) * 10 * time.Second), Percent: 95})
			}
			return out
		}(), true, at(0)},
		{"ten seconds apart, 9 minutes only", func() []LoadSample {
			var out []LoadSample
			for i := 0; i <= 54; i++ {
				out = append(out, LoadSample{At: loadT0.Add(time.Duration(i) * 10 * time.Second), Percent: 95})
			}
			return out
		}(), false, time.Time{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			open, when := LoadRun(tc.samples, 90)
			if open != tc.wantOpen || !when.Equal(tc.wantWhen) {
				t.Errorf("LoadRun = %v, %v; want %v, %v", open, when, tc.wantOpen, tc.wantWhen)
			}
		})
	}
}

func TestLoadRunUsesTheThreshold(t *testing.T) {
	s := join(minutes(0, 12, 72))
	if open, _ := LoadRun(s, 70); !open {
		t.Error("72 % held for 12 minutes should open at a threshold of 70")
	}
	if open, _ := LoadRun(s, 90); open {
		t.Error("72 % must not open at a threshold of 90")
	}
}

func TestLoadPercent(t *testing.T) {
	i := func(n int64) *int64 { return &n }
	cases := []struct {
		name        string
		used, total *int64
		want        float64
		ok          bool
	}{
		{"half", i(512), i(1024), 50, true},
		{"over", i(2048), i(1024), 200, true},
		{"zero used is a reading", i(0), i(1024), 0, true},
		{"used unknown", nil, i(1024), 0, false},
		{"total unknown", i(512), nil, 0, false},
		{"total zero", i(512), i(0), 0, false},
		{"negative used", i(-1), i(1024), 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := LoadPercent(tc.used, tc.total)
			if ok != tc.ok || got != tc.want {
				t.Errorf("LoadPercent = %v, %v; want %v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestLoadNeedsHistory(t *testing.T) {
	if LoadNeedsHistory(84.9, 90) || !LoadNeedsHistory(85, 90) || !LoadNeedsHistory(99, 90) {
		t.Error("history is needed from threshold − 5 up")
	}
}
