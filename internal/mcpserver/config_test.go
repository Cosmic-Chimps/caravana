package mcpserver

import (
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

// TestConfigFromEnv: the flags of `caravana mcp`; the address and the token
// are checked by apiclient.ConfigFromEnv (its own tests).
func TestConfigFromEnv(t *testing.T) {
	const token = "cvat_abcDEF123-_xyz"
	good := map[string]string{"CARAVANA_URL": "https://example.com/", "CARAVANA_TOKEN": token}
	tests := []struct {
		name      string
		env       map[string]string
		args      []string
		want      Config
		wantUsage string // a piece of the usage error; "" when it must work
	}{
		{name: "no flag", env: good, want: Config{URL: "https://example.com", Token: token}},
		{name: "the flag", env: good, args: []string{"--allow-actions"}, want: Config{URL: "https://example.com", Token: token, AllowActions: true}},
		{name: "the flag with one dash", env: good, args: []string{"-allow-actions"}, want: Config{URL: "https://example.com", Token: token, AllowActions: true}},
		{name: "a setting error comes through", env: map[string]string{"CARAVANA_TOKEN": token}, wantUsage: "CARAVANA_URL is required"},
		{name: "unknown flag", env: good, args: []string{"--token", "x"}, wantUsage: "flag provided but not defined"},
		{name: "extra argument", env: good, args: []string{"now"}, wantUsage: `unexpected argument "now"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ConfigFromEnv(func(k string) string { return tt.env[k] }, nil, tt.args)
			if tt.wantUsage != "" {
				var ue *apiclient.UsageError
				if !errors.As(err, &ue) {
					t.Fatalf("error = %v (%T), want a *apiclient.UsageError", err, err)
				}
				if got := err.Error(); !strings.Contains(got, tt.wantUsage) {
					t.Errorf("error = %q, want it to hold %q", got, tt.wantUsage)
				}
				return
			}
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if got != tt.want {
				t.Errorf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestConfigHelp(t *testing.T) {
	_, err := ConfigFromEnv(func(string) string { return "" }, nil, []string{"-h"})
	if !errors.Is(err, flag.ErrHelp) {
		t.Errorf("error = %v, want flag.ErrHelp", err)
	}
}
