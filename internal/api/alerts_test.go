package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/store"
)

func TestAlertSettingsOperations(t *testing.T) {
	e := newTestEnv(t, "")
	doc := loadContract(t)
	read := func(want alertSettingsJSON) {
		t.Helper()
		status, hdr, raw := call(t, http.MethodGet, e.URL+"/v1/alerts/settings", "", "")
		if status != http.StatusOK || hdr.Get("Cache-Control") != "no-store" {
			t.Fatalf("getAlertSettings = %d (Cache-Control %q) %s", status, hdr.Get("Cache-Control"), raw)
		}
		checkSchema(t, doc, raw, "AlertSettings")
		if got := decodeAs[alertSettingsJSON](t, raw); got != want {
			t.Errorf("settings = %+v, want %+v", got, want)
		}
	}
	put := func(body string) (int, http.Header, []byte) {
		return call(t, http.MethodPut, e.URL+"/v1/alerts/settings", "application/json", body)
	}

	read(alertSettingsJSON{CPUPercent: 90, MemoryPercent: 90})

	status, hdr, raw := put(`{"cpuPercent": 80, "memoryPercent": 95}`)
	if status != http.StatusOK || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("putAlertSettings = %d (Cache-Control %q) %s", status, hdr.Get("Cache-Control"), raw)
	}
	checkSchema(t, doc, raw, "AlertSettings")
	if got := decodeAs[alertSettingsJSON](t, raw); got != (alertSettingsJSON{CPUPercent: 80, MemoryPercent: 95}) {
		t.Errorf("answered %+v", got)
	}
	read(alertSettingsJSON{CPUPercent: 80, MemoryPercent: 95})

	for _, c := range []struct{ name, body, field, code string }{
		{"cpu 49", `{"cpuPercent": 49, "memoryPercent": 90}`, "cpuPercent", codeInvalidField},
		{"cpu 100", `{"cpuPercent": 100, "memoryPercent": 90}`, "cpuPercent", codeInvalidField},
		{"memory 0", `{"cpuPercent": 90, "memoryPercent": 0}`, "memoryPercent", codeInvalidField},
		{"no cpu", `{"memoryPercent": 90}`, "cpuPercent", codeInvalidField},
		{"no memory", `{"cpuPercent": 90}`, "memoryPercent", codeInvalidField},
		{"unknown field", `{"cpuPercent": 90, "memoryPercent": 90, "disk": 90}`, "disk", codeUnknownField},
	} {
		status, hdr, raw := put(c.body)
		wantError(t, c.name, status, raw, http.StatusBadRequest, c.code, c.field)
		if hdr.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: an error is cached: %q", c.name, hdr.Get("Cache-Control"))
		}
	}
	read(alertSettingsJSON{CPUPercent: 80, MemoryPercent: 95}) // a refused change left them alone

	// 50 and 99 are the ends.
	if status, _, raw := put(`{"cpuPercent": 50, "memoryPercent": 99}`); status != http.StatusOK {
		t.Errorf("50 and 99 = %d %s", status, raw)
	}
}

// The load items (server_cpu_high, server_memory_high): host-level, with the reading, the line and how
// long, and the one sentence the console and the notifications use.
func TestAttentionServerLoad(t *testing.T) {
	e := monEnv(t)
	end := monNow()
	var rows []store.HostSample
	for m := 11; m >= 0; m-- { // 12 minutes with the memory nearly all used, the CPU at 30 %
		rows = append(rows, store.HostSample{
			Node: "n1", TS: end.Add(-time.Duration(m) * time.Minute), MemoryUsedMB: new(int64(3700)), MemoryReservedMB: new(int64(1312)), MemoryTotalMB: new(int64(3891)),
			CPUUsedMHz: new(int64(1210)), CPUReservedMHz: new(int64(1730)), CPUTotalMHz: new(int64(4000)), CPUCores: new(int64(4)),
		})
	}
	if err := e.Store.WriteMetricsTick(context.Background(), store.MetricsTick{Minute: store.MetricsRows{Hosts: rows}}); err != nil {
		t.Fatal(err)
	}

	body := getJSON(t, e, "/v1/attention", "Attention")
	var item map[string]any
	for _, it := range list(t, body["items"], "items") {
		if m := obj(t, it, "item"); m["kind"] == "server_cpu_high" {
			t.Errorf("a CPU at 30 %% is an item: %v", m)
		} else if m["kind"] == "server_memory_high" {
			item = m
		}
	}
	if item == nil {
		t.Fatalf("no server_memory_high item in %v", body["items"])
	}
	if item["level"] != "warning" || item["threshold"] != 90.0 || item["heldMinutes"] != 11.0 {
		t.Errorf("item = %v", item)
	}
	if pct, _ := item["usedPercent"].(float64); pct < 95 || pct > 95.2 {
		t.Errorf("usedPercent = %v", item["usedPercent"])
	}
	if got, _ := item["detail"].(string); !strings.HasPrefix(got, "The server's memory has been at 95% for 11 minutes (alert at 90%).") {
		t.Errorf("detail = %q", got)
	}
	for _, k := range []string{"appId", "project", "environment", "appName", "service", "mount", "server"} {
		if _, has := item[k]; has {
			t.Errorf("load item has %s = %v; it is about the host and, with one server, names none", k, item[k])
		}
	}
	if !strings.HasPrefix(item["at"].(string), end.Add(-11*time.Minute).Format("2006-01-02T15:04")) {
		t.Errorf("at = %v, want the run's first sample %s", item["at"], end.Add(-11*time.Minute).Format(time.RFC3339))
	}
}
