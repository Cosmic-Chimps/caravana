package service

import (
	"context"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// LoadAlertSettings reads the owner's thresholds for the server load items (90 and 90 until changed).
func (s *Service) LoadAlertSettings(ctx context.Context) (store.LoadAlertSettings, error) {
	return s.store.LoadAlertSettings(ctx)
}

// PutLoadAlertSettings stores the thresholds, each 50 to 99 percent: a field error on cpuPercent or
// memoryPercent otherwise. The change is noted in the audit log like every installation setting.
func (s *Service) PutLoadAlertSettings(ctx context.Context, in store.LoadAlertSettings) (store.LoadAlertSettings, error) {
	for _, f := range []struct {
		name string
		v    int
	}{{"cpuPercent", in.CPUPercent}, {"memoryPercent", in.MemoryPercent}} {
		if f.v < metrics.LoadMinPercent || f.v > metrics.LoadMaxPercent {
			return store.LoadAlertSettings{}, app.NewFieldError(f.name, "must be %d to %d", metrics.LoadMinPercent, metrics.LoadMaxPercent)
		}
	}
	was, err := s.store.LoadAlertSettings(ctx)
	if err != nil {
		return store.LoadAlertSettings{}, err
	}
	if err := s.store.SaveLoadAlertSettings(ctx, in); err != nil {
		return store.LoadAlertSettings{}, err
	}
	if changes := audit.Diff(map[string]any{"cpuPercent": was.CPUPercent, "memoryPercent": was.MemoryPercent},
		map[string]any{"cpuPercent": in.CPUPercent, "memoryPercent": in.MemoryPercent}); len(changes) > 0 {
		s.noteSetting(ctx, audit.ActionUpdated, settingsResource("alerts"), nil, changes...)
	} else {
		s.noChange(ctx)
	}
	return s.store.LoadAlertSettings(ctx)
}

// loadResource is one of the two things a server's load is judged on.
type loadResource struct {
	kind      AttentionKind
	threshold float64
	// percent is the sample's percent of the resource, ok false when the row has no usable value.
	percent func(h store.HostSample) (float64, bool)
}

// loadItems are the server load kinds (server_cpu_high, server_memory_high), derived from the stored
// host rows on every read like the disk kind: one item per judged server and kind (hj says which
// servers are). CPU is used over total MHz, memory used over total MB, the OS's own reading (memory
// used is the total less free, buffers and cache). The rule is metrics.LoadRun, read over the minute
// rows (48 hours); the history is read only when some server's newest sample is at or above its
// threshold less the margin, since no item can be open below that. An item that has been open for
// longer than the history reaches reports the history's oldest row as its start.
func (s *Service) loadItems(ctx context.Context, now time.Time, hj hostJudging) ([]AttentionItem, error) {
	if !hj.known {
		return nil, nil
	}
	set, err := s.store.LoadAlertSettings(ctx)
	if err != nil {
		return nil, err
	}
	resources := []loadResource{
		{AttentionServerCPUHigh, float64(set.CPUPercent), func(h store.HostSample) (float64, bool) {
			return metrics.LoadPercent(h.CPUUsedMHz, h.CPUTotalMHz)
		}},
		{AttentionServerMemoryHigh, float64(set.MemoryPercent), func(h store.HostSample) (float64, bool) {
			return metrics.LoadPercent(h.MemoryUsedMB, h.MemoryTotalMB)
		}},
	}
	// A newest sample with no usable value says nothing, so the history decides.
	needsHistory := false
	for _, row := range hj.fresh {
		for _, r := range resources {
			if pct, ok := r.percent(row); !ok || metrics.LoadNeedsHistory(pct, r.threshold) {
				needsHistory = true
			}
		}
	}
	if !needsHistory {
		return nil, nil
	}
	// The minute rows are the history; the newest rows of the fresh servers are the last of them.
	rows, err := s.store.HostRows(ctx, store.MinuteRes, now.Add(-store.MinuteKeep), hj.latest.Add(time.Second))
	if err != nil {
		return nil, err
	}
	var items []AttentionItem
	for _, row := range hj.fresh {
		_, remote, ok := hj.slotOf(row.Node)
		if !ok {
			continue
		}
		for _, r := range resources {
			var samples []metrics.LoadSample
			for _, h := range rows {
				if h.Node != row.Node {
					continue
				}
				if pct, ok := r.percent(h); ok {
					samples = append(samples, metrics.LoadSample{At: h.TS, Percent: pct})
				}
			}
			if len(samples) == 0 {
				continue
			}
			open, when := metrics.LoadRun(samples, r.threshold)
			if !open {
				continue
			}
			last := samples[len(samples)-1]
			it := AttentionItem{
				Kind: r.kind, node: row.Node, Remote: remote, Server: hj.serverName(row.Node),
				UsedPercent: last.Percent, Threshold: r.threshold, HeldMinutes: int(last.At.Sub(when) / time.Minute),
				Level: metrics.DiskWarning, When: when,
			}
			it.Detail = notify.LoadSentenceOn(it.Server, loadResourceWord(it.Kind), it.UsedPercent, it.HeldMinutes, it.Threshold)
			items = append(items, it)
		}
	}
	return items, nil
}

// loadResourceWord is what a load kind says it is about: "CPU" or "memory".
func loadResourceWord(kind AttentionKind) string {
	if kind == AttentionServerMemoryHigh {
		return "memory"
	}
	return "CPU"
}

// isLoadKind says a needs-you kind is one of the two server load kinds.
func isLoadKind(kind AttentionKind) bool {
	return kind == AttentionServerCPUHigh || kind == AttentionServerMemoryHigh
}
