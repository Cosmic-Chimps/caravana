package api

import (
	"net/http"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// alertSettingsJSON is schema AlertSettings.
type alertSettingsJSON struct {
	CPUPercent    int `json:"cpuPercent"`
	MemoryPercent int `json:"memoryPercent"`
}

func toAlertSettingsJSON(c store.LoadAlertSettings) alertSettingsJSON {
	return alertSettingsJSON{CPUPercent: c.CPUPercent, MemoryPercent: c.MemoryPercent}
}

// getAlertSettings answers GET /v1/alerts/settings.
func (s *server) getAlertSettings(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	c, err := s.svc.LoadAlertSettings(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toAlertSettingsJSON(c))
	return nil
}

// putAlertSettings answers PUT /v1/alerts/settings with the thresholds as they are now. Both fields are
// required: a missing one is not "zero".
func (s *server) putAlertSettings(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	var in struct {
		CPUPercent    *int `json:"cpuPercent"`
		MemoryPercent *int `json:"memoryPercent"`
	}
	if err := decodeJSON(r, &in); err != nil {
		return err
	}
	if in.CPUPercent == nil {
		return app.NewFieldError("cpuPercent", "is required")
	}
	if in.MemoryPercent == nil {
		return app.NewFieldError("memoryPercent", "is required")
	}
	c, err := s.svc.PutLoadAlertSettings(r.Context(), store.LoadAlertSettings{CPUPercent: *in.CPUPercent, MemoryPercent: *in.MemoryPercent})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toAlertSettingsJSON(c))
	return nil
}
