package api

import (
	"net/http"
	"strings"
	"testing"
)

// health.startPeriod is a duration string, kept and read back as one, and refused outside 30s to 30m
// with the field named (issue #53).
func TestHealthStartPeriod(t *testing.T) {
	e := newTestEnv(t, "")
	body := func(period string) string {
		return `{"source": {"kind": "image"}, "services": [{"name": "web", "image": "traefik/whoami:latest",
			"ports": [{"name": "http", "containerPort": 80}], "health": {"path": "/", "startPeriod": "` + period + `"}}]}`
	}

	id := "slow-start"
	waitHealthy(t, e, id, deployOK(t, e, id, body("10m")).ID)
	app, _ := readApp(t, e, id)
	if !strings.Contains(string(app), `"startPeriod":"10m0s"`) {
		t.Errorf("getApp = %s, want health.startPeriod 10m0s", app)
	}

	for _, period := range []string{"29s", "31m", "-1m"} {
		status, _, raw := call(t, http.MethodPost, e.URL+"/v1/apps/bad-start/deployments", "application/json", body(period))
		if status != http.StatusUnprocessableEntity && status != http.StatusBadRequest {
			t.Errorf("startPeriod %q: status %d, want a refusal: %s", period, status, raw)
			continue
		}
		if !strings.Contains(string(raw), "health.startPeriod") {
			t.Errorf("startPeriod %q: %s, want the field named", period, raw)
		}
	}
}
