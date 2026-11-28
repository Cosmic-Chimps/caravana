package service

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The server load kinds (server_cpu_high, server_memory_high): derived from the host rows on every
// read, one item per judged server and kind, and told to the owner by the notifier like the disk kind.

// loadRow is a node's host sample with the CPU and memory at those percents (of 4000 MHz and 4000 MB).
func loadRow(node string, ts time.Time, cpuPct, memPct float64) store.HostSample {
	cpuUsed, cpuTotal := int64(cpuPct*40), int64(4000)
	memUsed, memTotal := int64(memPct*40), int64(4000)
	return store.HostSample{Node: node, TS: ts, CPUUsedMHz: &cpuUsed, CPUTotalMHz: &cpuTotal, MemoryUsedMB: &memUsed, MemoryTotalMB: &memTotal}
}

func writeHosts(t *testing.T, st *store.Store, rows ...store.HostSample) {
	t.Helper()
	if err := st.WriteMetricsTick(context.Background(), store.MetricsTick{Minute: store.MetricsRows{Hosts: rows}}); err != nil {
		t.Fatal(err)
	}
}

func loadItemsOf(t *testing.T, svc *Service) (Attention, map[string]AttentionItem) {
	t.Helper()
	att, err := svc.Attention(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]AttentionItem{}
	for _, it := range att.Items {
		if isLoadKind(it.Kind) {
			out[problemKey(it)] = it
		}
	}
	return att, out
}

// With one server an item names no server and its key ends at the kind.
func TestLoadItemsOfOneServer(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	e := newNotifyEnv(t)
	for m := 0; m <= 12; m++ {
		writeHosts(t, e.store, loadRow("n1", t0.Add(time.Duration(m)*time.Minute), 95, 40))
	}
	e.clockAt(t0.Add(12*time.Minute + 20*time.Second))

	att, items := loadItemsOf(t, e.svc)
	it, ok := items["server_cpu_high|||"]
	if len(items) != 1 || !ok {
		t.Fatalf("items = %+v, want only the CPU's, keyed server_cpu_high|||", items)
	}
	if att.DisksUnknown {
		t.Errorf("DisksUnknown with a fresh host sample")
	}
	if it.Server != "" || it.Remote || it.Level != metrics.DiskWarning || it.UsedPercent != 95 || it.Threshold != 90 ||
		it.HeldMinutes != 12 || !it.When.Equal(t0) || it.AppID != "" {
		t.Errorf("item = %+v", it)
	}
	want := "The server's CPU has been at 95% for 12 minutes (alert at 90%)."
	if it.Detail != want {
		t.Errorf("detail = %q, want %q", it.Detail, want)
	}
	if got := plainText(ProblemParts(it, func(s string) string { return s })); got != want {
		t.Errorf("parts say %q", got)
	}
	// The item is about the installation: a member never sees it.
	if (visibility{}).attentionItem(it) {
		t.Error("a member sees a server load item")
	}
	if got := problemSubject(it); got != "" {
		t.Errorf("subject = %q", got)
	}
}

// The rule needs 10 minutes: nine is not enough, and a gap in the samples starts it over.
func TestLoadItemsNeedTenMinutesWithoutAGap(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	e := newNotifyEnv(t)
	for m := 0; m <= 9; m++ {
		writeHosts(t, e.store, loadRow("n1", t0.Add(time.Duration(m)*time.Minute), 100, 100))
	}
	e.clockAt(t0.Add(9*time.Minute + 20*time.Second))
	if _, items := loadItemsOf(t, e.svc); len(items) != 0 {
		t.Errorf("after 9 minutes: %+v", items)
	}

	e2 := newNotifyEnv(t)
	for m := 0; m <= 5; m++ { // then the sampler is down for 5 minutes
		writeHosts(t, e2.store, loadRow("n1", t0.Add(time.Duration(m)*time.Minute), 100, 100))
	}
	for m := 11; m <= 16; m++ {
		writeHosts(t, e2.store, loadRow("n1", t0.Add(time.Duration(m)*time.Minute), 100, 100))
	}
	e2.clockAt(t0.Add(16*time.Minute + 20*time.Second))
	if _, items := loadItemsOf(t, e2.svc); len(items) != 0 {
		t.Errorf("a gap of 5 minutes still counted: %+v", items)
	}
}

// A row with no value for a resource (NULL, or a total of 0) neither opens nor closes an item.
func TestLoadItemsSkipRowsWithNoValue(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	e := newNotifyEnv(t)
	for m := 0; m <= 12; m++ {
		row := loadRow("n1", t0.Add(time.Duration(m)*time.Minute), 95, 40)
		if m%2 == 1 {
			row.CPUUsedMHz = nil // every other minute reads nothing
		}
		if m == 12 {
			zero := int64(0)
			row.CPUTotalMHz = &zero
		}
		writeHosts(t, e.store, row)
	}
	e.clockAt(t0.Add(12*time.Minute + 20*time.Second))
	if _, items := loadItemsOf(t, e.svc); len(items) != 1 {
		t.Errorf("items = %+v, want the CPU's (the rows with no value are skipped, and 2-minute gaps are inside the limit)", items)
	}
}

// The threshold is the owner's.
func TestLoadItemsFollowTheSettings(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	e := newNotifyEnv(t)
	for m := 0; m <= 12; m++ {
		writeHosts(t, e.store, loadRow("n1", t0.Add(time.Duration(m)*time.Minute), 72, 93))
	}
	e.clockAt(t0.Add(12*time.Minute + 20*time.Second))
	if _, items := loadItemsOf(t, e.svc); len(items) != 1 || items["server_memory_high|||"].Threshold != 90 {
		t.Fatalf("with the defaults: %+v, want only memory", items)
	}
	if _, err := e.svc.PutLoadAlertSettings(ctx, store.LoadAlertSettings{CPUPercent: 70, MemoryPercent: 95}); err != nil {
		t.Fatal(err)
	}
	_, items := loadItemsOf(t, e.svc)
	if len(items) != 1 || items["server_cpu_high|||"].Threshold != 70 {
		t.Fatalf("with 70 and 95: %+v, want only the CPU", items)
	}
	if got := items["server_cpu_high|||"].Detail; got != "The server's CPU has been at 72% for 12 minutes (alert at 70%)." {
		t.Errorf("detail = %q", got)
	}
}

func TestPutLoadAlertSettings(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	got, err := e.svc.LoadAlertSettings(ctx)
	if err != nil || got != (store.LoadAlertSettings{CPUPercent: 90, MemoryPercent: 90}) {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	for _, tc := range []struct {
		in    store.LoadAlertSettings
		field string
	}{
		{store.LoadAlertSettings{CPUPercent: 49, MemoryPercent: 90}, "cpuPercent"},
		{store.LoadAlertSettings{CPUPercent: 90, MemoryPercent: 100}, "memoryPercent"},
		{store.LoadAlertSettings{}, "cpuPercent"},
	} {
		_, err := e.svc.PutLoadAlertSettings(ctx, tc.in)
		var fe *app.FieldError
		if !errors.As(err, &fe) || fe.Field != tc.field || fe.Message != "must be 50 to 99" {
			t.Errorf("PutLoadAlertSettings(%+v) = %v, want a field error on %s", tc.in, err, tc.field)
		}
	}
	if _, err := e.svc.PutLoadAlertSettings(ctx, store.LoadAlertSettings{CPUPercent: 50, MemoryPercent: 99}); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.LoadAlertSettings(ctx)
	if got != (store.LoadAlertSettings{CPUPercent: 50, MemoryPercent: 99}) {
		t.Errorf("after a refused save and a good one = %+v", got)
	}
}

// The story of the CPU: nothing for 9 minutes, one "opened" at 10, nothing while it wobbles between
// the threshold and 5 points under it, "resolved" after the delay once it is under that.
func TestCheckProblemsServerLoad(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 30, 0, time.UTC)
	e := newNotifyEnv(t)
	e.clockAt(t0)
	e.svc.SetPublicURL("https://caravana.example.com")
	e.svc.resolveAfter = 5 * time.Minute
	const key = "server_cpu_high|||"

	step := func(cpu float64) {
		t.Helper()
		e.svc.clock.(*fakeClock).Advance(time.Minute)
		ts := e.svc.clock.Now().UTC().Truncate(time.Minute)
		writeHosts(t, e.store, loadRow("n1", ts, cpu, 40))
		e.check(t)
	}

	for range 10 { // 10 samples: nine minutes of them
		step(95)
	}
	if got := e.deliveriesOf(t, e.problems); len(got) != 0 {
		t.Fatalf("9 minutes sent %v", problemTypes(got))
	}
	step(95)
	got := e.deliveriesOf(t, e.problems)
	if len(got) != 1 || got[0].EventType != notify.EventProblemOpened {
		t.Fatalf("10 minutes: %v, want one problem.opened", problemTypes(got))
	}
	ev := payloadOf(t, got[0])
	if ev.Kind != "server_cpu_high" || ev.AppID != "" || ev.Level != "warning" || ev.UsedPercent != 95 || ev.Threshold != 90 ||
		ev.URL != "https://caravana.example.com/monitoring#host" || ev.Title != "High CPU: 95%" ||
		ev.Text != "The server's CPU has been at 95% for 10 minutes (alert at 90%)." || ev.Detail != "" || ev.Server != "" {
		t.Errorf("message = %+v", ev)
	}
	if keys := e.sentKeys(t); !slices.Equal(keys, []string{key}) {
		t.Fatalf("sent problems = %v, want %v", keys, key)
	}
	if n := len(e.deliveriesOf(t, e.onlyDeploy)) + len(e.deliveriesOf(t, e.paused)); n != 0 {
		t.Errorf("other channels got %d messages", n)
	}

	// Flapping between 86 and 95: the item stays open, nothing more is sent.
	for _, cpu := range []float64{86, 95, 86, 86, 95, 85} {
		step(cpu)
	}
	if got := e.deliveriesOf(t, e.problems); len(got) != 1 {
		t.Fatalf("flapping: %v, want only the one opened", problemTypes(got))
	}

	// Under 85: gone from the list; the message waits for the delay.
	step(70)
	step(70)
	step(70)
	if got := e.deliveriesOf(t, e.problems); len(got) != 1 {
		t.Fatalf("70%% for 3 minutes: %v, want nothing yet", problemTypes(got))
	}
	step(70)
	step(70)
	step(70)
	e.check(t)
	got = e.deliveriesOf(t, e.problems)
	if len(got) != 2 || got[1].EventType != notify.EventProblemResolved {
		t.Fatalf("70%% for the delay: %v, want opened and resolved", problemTypes(got))
	}
	if ev := payloadOf(t, got[1]); ev.Title != "Resolved: High CPU: 95%" || ev.URL != "https://caravana.example.com/monitoring#host" {
		t.Errorf("resolved = %+v", ev)
	}
	if keys := e.sentKeys(t); len(keys) != 0 {
		t.Errorf("sent problems after resolving = %v", keys)
	}
}

// A host that stops being sampled changes nothing: no "resolved" for a load nobody is looking at.
func TestCheckProblemsServerLoadStale(t *testing.T) {
	t0 := time.Date(2026, 11, 28, 10, 0, 30, 0, time.UTC)
	e := newNotifyEnv(t)
	e.clockAt(t0)
	e.svc.resolveAfter = 5 * time.Minute
	for m := 0; m <= 11; m++ {
		writeHosts(t, e.store, loadRow("n1", t0.Truncate(time.Minute).Add(time.Duration(m)*time.Minute), 40, 96))
	}
	e.clockAt(t0.Add(11*time.Minute + 10*time.Second))
	e.check(t)
	if got := e.deliveriesOf(t, e.problems); len(got) != 1 || payloadOf(t, got[0]).Kind != "server_memory_high" {
		t.Fatalf("memory at 96%% for 12 minutes: %v, want one opened", problemTypes(got))
	}

	// The sampler stops for an hour.
	for range 12 {
		e.svc.clock.(*fakeClock).Advance(5 * time.Minute)
		e.check(t)
	}
	att, _ := loadItemsOf(t, e.svc)
	if !att.DisksUnknown {
		t.Errorf("DisksUnknown is false with every sample stale")
	}
	if got := e.deliveriesOf(t, e.problems); len(got) != 1 || len(e.sentKeys(t)) != 1 {
		t.Fatalf("an outage: %v and %d rows, want 1 and 1", problemTypes(got), len(e.sentKeys(t)))
	}
}

// With several servers each item names its server; the server Caravana runs on keeps the key it has
// with one, another's has its name last.
func TestLoadItemsPerServer(t *testing.T) {
	l := newServersLab(t)
	base := l.now.Add(-20 * time.Minute)
	for m := 0; m <= 20; m++ {
		ts := base.Add(time.Duration(m) * time.Minute)
		writeHosts(t, l.store, loadRow("node-1", ts, 30, 92), loadRow("node-2", ts, 99, 30))
	}
	l.svc.clock.(*fakeClock).Set(l.now.Add(20 * time.Second))

	att, items := loadItemsOf(t, l.svc)
	if att.DisksUnknown || len(att.DisksUnjudged) != 0 {
		t.Fatalf("unknown = %v, unjudged = %v", att.DisksUnknown, att.DisksUnjudged)
	}
	cpu, okCPU := items["server_cpu_high|||two"]
	mem, okMem := items["server_memory_high|||"]
	if len(items) != 2 || !okCPU || !okMem {
		t.Fatalf("items = %+v, want two's CPU and the first server's memory", items)
	}
	if cpu.Server != "two" || !cpu.Remote || problemSubject(cpu) != "two" ||
		cpu.Detail != "Server two's CPU has been at 99% for 20 minutes (alert at 90%)." {
		t.Errorf("two's CPU = %+v", cpu)
	}
	if mem.Server != firstServerName || mem.Remote || problemSubject(mem) != "" ||
		mem.Detail != "Server "+firstServerName+"'s memory has been at 92% for 20 minutes (alert at 90%)." {
		t.Errorf("first server's memory = %+v", mem)
	}
	for _, it := range items {
		if got := plainText(ProblemParts(it, func(s string) string { return s })); got != it.Detail {
			t.Errorf("parts say %q, the item says %q", got, it.Detail)
		}
	}
	if ev := problemEvent(cpu, "https://c.test", l.now); ev.Server != "two" || ev.Title != "High CPU on two: 99%" ||
		ev.URL != "https://c.test/ops/servers/two" {
		t.Errorf("event = %+v", ev)
	}
	if ev := problemEvent(mem, "https://c.test", l.now); ev.URL != "https://c.test/monitoring#host" || ev.Title != "High memory on "+firstServerName+": 92%" {
		t.Errorf("event = %+v", ev)
	}
}

// A server whose newest sample is old isn't judged, whatever the others say, and its problem is
// neither opened nor resolved.
func TestDiffProblemsLoadOfAnUnjudgedServer(t *testing.T) {
	at := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	const delay = 5 * time.Minute
	sentTwo := store.SentProblem{Key: "server_cpu_high|||two", Kind: string(AttentionServerCPUHigh), LastSeenAt: at.Add(-time.Hour)}
	sentFirst := store.SentProblem{Key: "server_memory_high|||", Kind: string(AttentionServerMemoryHigh), LastSeenAt: at.Add(-time.Hour)}
	j := judged{Copies: true, Disks: true, OS: true, Servers: true, DisksUnjudged: []string{"two"}}
	got := diffProblems([]store.SentProblem{sentTwo, sentFirst}, nil, j, nil, at, delay)
	if len(got.Resolved) != 1 || got.Resolved[0].Key != sentFirst.Key {
		t.Errorf("resolved %+v, want only the first server's", got.Resolved)
	}
	// An item of the unjudged server isn't opened either.
	it := AttentionItem{Kind: AttentionServerCPUHigh, Server: "two", Remote: true}
	if got := diffProblems(nil, []AttentionItem{it}, j, nil, at, delay); len(got.Opened) != 0 {
		t.Errorf("opened %+v for a server that wasn't judged", got.Opened)
	}
	// Nothing is judged without a host sample.
	if !notJudged(AttentionServerCPUHigh, judged{Copies: true}) || notJudged(AttentionServerMemoryHigh, judged{Disks: true}) {
		t.Error("notJudged for the load kinds follows Disks")
	}
}
