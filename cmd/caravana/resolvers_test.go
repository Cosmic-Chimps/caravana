package main

import (
	"testing"

	"github.com/cosmic-chimps/caravana/internal/config"
)

// TestEdgeResolvers proves CARAVANA_DNS_RESOLVERS reaches the domain checks: the set run() gives
// the service follows the setting (GitHub #54).
func TestEdgeResolvers(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"", 3},                    // the system resolver, 1.1.1.1 and 8.8.8.8
		{"system", 1},              // the system resolver only
		{"10.0.0.53", 2},           // the system resolver and 10.0.0.53
		{"10.0.0.53,10.0.0.54", 3}, // and both
	} {
		cfg, err := config.Load(nil, func(k string) string {
			if k == "CARAVANA_DNS_RESOLVERS" {
				return tc.value
			}
			return ""
		})
		if err != nil {
			t.Fatalf("%q: %v", tc.value, err)
		}
		if got := len(edgeResolvers(cfg)); got != tc.want {
			t.Errorf("CARAVANA_DNS_RESOLVERS=%q: %d resolvers, want %d", tc.value, got, tc.want)
		}
	}
}
