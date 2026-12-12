package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

// systemd kills a service that is still stopping after TimeoutStopSec, and Caravana's clean stop waits for the
// commands it runs in copies to be stopped and their runs settled. The installed unit must allow for all of it.
func TestUnitAllowsTheLongestCleanStop(t *testing.T) {
	b, err := os.ReadFile("../../deploy/install/caravana.service")
	if err != nil {
		t.Fatal(err)
	}
	var secs int
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "TimeoutStopSec="); ok {
			if secs, err = strconv.Atoi(v); err != nil {
				t.Fatalf("TimeoutStopSec=%s: want whole seconds: %v", v, err)
			}
		}
	}
	if secs == 0 {
		t.Fatal("the unit has no TimeoutStopSec: systemd's default of 90 s is shorter than a clean stop can take")
	}
	if got := time.Duration(secs) * time.Second; got < longestCleanStop {
		t.Errorf("TimeoutStopSec=%d is below the longest clean stop, %v (longestCleanStop in main.go)", secs, longestCleanStop)
	}
}
