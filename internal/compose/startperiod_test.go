package compose

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// A health check's start period: Compose's start_period above Caravana's default
// of 3 minutes sets it, at or below leaves it unset, more than 30 minutes is
// refused at the file's path, and the overlay's value wins.
func TestHealthStartPeriod(t *testing.T) {
	file := func(period string) string {
		return "services:\n  api:\n    image: traefik/whoami:latest\n    ports:\n      - 80\n    healthcheck:\n      test: [\"CMD\", \"true\"]\n" + period
	}
	for _, tt := range []struct {
		name   string
		file   string
		health *Health
		want   time.Duration
		field  string // a refusal
	}{
		{"no start_period", file(""), nil, 0, ""},
		{"5m", file("      start_period: 5m\n"), nil, 5 * time.Minute, ""},
		{"exactly 3m", file("      start_period: 3m\n"), nil, 0, ""},
		{"30s", file("      start_period: 30s\n"), nil, 0, ""},
		{"30m", file("      start_period: 30m\n"), nil, 30 * time.Minute, ""},
		{"31m", file("      start_period: 31m\n"), nil, 0, "services.api.healthcheck.start_period"},
		{"overlay wins over the file", file("      start_period: 20m\n"), &Health{Path: "/up", StartPeriod: 4 * time.Minute}, 4 * time.Minute, ""},
		{"overlay without one takes the file's", file("      start_period: 20m\n"), &Health{Path: "/up"}, 20 * time.Minute, ""},
		{"overlay alone", file(""), &Health{Path: "/up", StartPeriod: time.Minute}, time.Minute, ""},
		{"overlay too short", file(""), &Health{StartPeriod: 10 * time.Second}, 0, "services.api.health.startPeriod"},
		{"overlay too long", file(""), &Health{StartPeriod: 31 * time.Minute}, 0, "services.api.health.startPeriod"},
		{"disabled check ignores start_period", "services:\n  api:\n    image: traefik/whoami:latest\n    ports:\n      - 80\n    healthcheck:\n      disable: true\n      start_period: 1h\n", nil, 0, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := Request{Compose: tt.file}
			if tt.health != nil {
				req.Services = map[string]Overlay{"api": {Health: tt.health}}
			}
			a, _, err := Translate("shop", req)
			if tt.field != "" {
				var fe *app.FieldError
				if !errors.As(err, &fe) || fe.Field != tt.field {
					t.Fatalf("error %v, want a field error on %s", err, tt.field)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := a.Services[0].Health.StartPeriod; got != tt.want {
				t.Errorf("start period = %v, want %v", got, tt.want)
			}
		})
	}
}

// The store keeps the request as encoding/json v1 (integer nanoseconds; the API's
// duration strings are its own layer, tested in internal/api).
func TestHealthStartPeriodStored(t *testing.T) {
	out, err := json.Marshal(Health{Path: "/up"})
	if err != nil || string(out) != `{"path":"/up"}` {
		t.Errorf("without a start period: %s, %v", out, err)
	}
	out, err = json.Marshal(Health{Path: "/up", StartPeriod: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	var back Health
	if err := json.Unmarshal(out, &back); err != nil || back.StartPeriod != 5*time.Minute {
		t.Errorf("round trip of %s = %+v, %v", out, back, err)
	}
}
