package store

import (
	"context"
	"testing"
)

func TestLoadAlertSettings(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	got, err := s.LoadAlertSettings(ctx)
	if err != nil || got != (LoadAlertSettings{CPUPercent: 90, MemoryPercent: 90}) {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	if err := s.SaveLoadAlertSettings(ctx, LoadAlertSettings{CPUPercent: 75, MemoryPercent: 95}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.LoadAlertSettings(ctx)
	if got != (LoadAlertSettings{CPUPercent: 75, MemoryPercent: 95}) {
		t.Errorf("after save = %+v", got)
	}
	for _, bad := range []LoadAlertSettings{{49, 90}, {90, 100}, {0, 0}} {
		if err := s.SaveLoadAlertSettings(ctx, bad); err == nil {
			t.Errorf("SaveLoadAlertSettings(%+v) = nil, want the table's refusal", bad)
		}
	}
	got, _ = s.LoadAlertSettings(ctx)
	if got != (LoadAlertSettings{CPUPercent: 75, MemoryPercent: 95}) {
		t.Errorf("a refused save changed %+v", got)
	}
}
