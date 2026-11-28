package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/metrics"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// Settings › Notifications › Server load: when a server's CPU or memory is a needs-you item.
func TestSettingsServerLoad(t *testing.T) {
	e := newConsoleEnv(t)
	resp, body := e.get(t, "/settings/notifications")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET = %d:\n%s", resp.StatusCode, body)
	}
	for _, want := range []string{`id="alerts"`, "Server load", `name="cpuPercent" value="90"`, `name="memoryPercent" value="90"`,
		"50 to 99", "10 minutes", "Save limits", `action="/settings/notifications/alerts"`} {
		if !strings.Contains(body, want) {
			t.Errorf("Settings › Notifications lacks %q:\n%s", want, text(body))
		}
	}

	f := formWith(t, body, "/settings/notifications/alerts")
	resp, _ = e.submit(t, f, url.Values{"cpuPercent": {"80"}, "memoryPercent": {"95"}})
	if resp.StatusCode != http.StatusSeeOther || location(t, resp) != "/settings/notifications?saved=1#alerts" {
		t.Fatalf("save = %d to %q", resp.StatusCode, location(t, resp))
	}
	set, _ := e.Svc.LoadAlertSettings(context.Background())
	if set.CPUPercent != 80 || set.MemoryPercent != 95 {
		t.Errorf("settings = %+v", set)
	}
	_, body = e.get(t, "/settings/notifications?saved=1")
	if !strings.Contains(text(body), "Saved. The new limits apply at the next check.") || !strings.Contains(body, `name="cpuPercent" value="80"`) {
		t.Errorf("the saved page lacks its notice or the new value:\n%s", text(body))
	}
	if ev := e.auditOf(t, audit.ActionUpdated, audit.KindSettings); ev.Resource.ID != "alerts" {
		t.Errorf("the save was noted as %+v", ev.Resource)
	}

	t.Run("refusals sit at their inputs and keep what was typed", func(t *testing.T) {
		resp, body := e.submit(t, f, url.Values{"cpuPercent": {"lots"}, "memoryPercent": {"95"}})
		if resp.StatusCode != http.StatusUnprocessableEntity {
			t.Fatalf("POST = %d, want 422", resp.StatusCode)
		}
		if !regexpHas(body, `(?s)id="alerts-cpuPercent-error"[^>]*>.*?Enter a whole number`) || !strings.Contains(body, `name="cpuPercent" value="lots"`) {
			t.Errorf("a non-number isn't refused at its input:\n%s", text(body))
		}
		resp, body = e.submit(t, f, url.Values{"cpuPercent": {"80"}, "memoryPercent": {"100"}})
		if resp.StatusCode != http.StatusUnprocessableEntity || !regexpHas(body, `(?s)id="alerts-memoryPercent-error"[^>]*>.*?Must be 50 to 99`) || !strings.Contains(body, `name="memoryPercent" value="100"`) {
			t.Errorf("an out-of-range value isn't refused at its input (%d):\n%s", resp.StatusCode, text(body))
		}
		if got, _ := e.Svc.LoadAlertSettings(context.Background()); got.CPUPercent != 80 || got.MemoryPercent != 95 {
			t.Errorf("a refused save changed the settings: %+v", got)
		}
	})
}

// A server load item is a warning on the needs-you list, with the service's words and a way to the server.
func TestServerLoadRow(t *testing.T) {
	s := newConsoleEnv(t).Server
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	it := service.AttentionItem{Kind: service.AttentionServerCPUHigh, Server: "fsn-2", UsedPercent: 94.3, Threshold: 90, HeldMinutes: 12,
		Level: metrics.DiskWarning, When: now.Add(-12 * time.Minute)}
	row := s.attentionRow(now, it, places{}, nil)
	if got := monoWords(row.Text); got != "Server [fsn-2]'s CPU has been at 94% for 12 minutes (alert at 90%)." {
		t.Errorf("text = %q", got)
	}
	if row.Mark != "warning" || row.Action != "Open server" || row.Href != serverHref("fsn-2") {
		t.Errorf("row = %+v", row)
	}
	it.Kind, it.Server = service.AttentionServerMemoryHigh, ""
	row = s.attentionRow(now, it, places{}, nil)
	if got := monoWords(row.Text); got != "The server's memory has been at 94% for 12 minutes (alert at 90%)." {
		t.Errorf("text = %q", got)
	}
	if row.Mark != "warning" {
		t.Errorf("mark = %q", row.Mark)
	}
}
