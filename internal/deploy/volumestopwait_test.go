package deploy

import (
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
)

func TestVolumeStopWait(t *testing.T) {
	withVolume := func(stop int) app.Service {
		return app.Service{Name: "db", Volumes: []app.Volume{{Name: "data", Path: "/data"}}, StopTimeout: stop}
	}
	tests := []struct {
		name     string
		services []app.Service
		want     time.Duration
	}{
		{"no service mounts a volume", []app.Service{{Name: "web", StopTimeout: 30}}, 0},
		{"a volume's default stop timeout", []app.Service{withVolume(0)}, 35 * time.Second},
		{"a stop timeout of its own", []app.Service{withVolume(1)}, 6 * time.Second},
		{"the longest of the services with a volume", []app.Service{withVolume(10), {Name: "web", StopTimeout: 30}, withVolume(20)}, 25 * time.Second},
		{"the most any app can take", []app.Service{withVolume(app.MaxStopTimeout)}, MaxVolumeStopWait},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := VolumeStopWait(app.App{Services: tt.services}); got != tt.want {
				t.Errorf("VolumeStopWait = %v, want %v", got, tt.want)
			}
		})
	}
	if MaxVolumeStopWait != 35*time.Second {
		t.Errorf("MaxVolumeStopWait = %v, want 35s", MaxVolumeStopWait)
	}
}
