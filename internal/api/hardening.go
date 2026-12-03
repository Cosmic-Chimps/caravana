package api

import (
	"net/http"

	"github.com/cosmic-chimps/caravana/internal/app"
)

// Hardened container defaults (feature 067): whether an app runs its services with the documented
// minimum. The console's switch calls the same service methods.

// appHardeningJSON is schema AppHardening: the body of both answers and of the PUT.
type appHardeningJSON struct {
	Hardened bool `json:"hardened"`
}

// getAppHardening answers GET /v1/apps/{id}/hardening with the app's setting. 404 for an app that
// doesn't exist.
func (s *server) getAppHardening(w http.ResponseWriter, r *http.Request) error {
	on, err := s.svc.Hardening(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, appHardeningJSON{Hardened: on})
	return nil
}

// putAppHardening answers PUT /v1/apps/{id}/hardening with the setting as saved. It deploys nothing.
func (s *server) putAppHardening(w http.ResponseWriter, r *http.Request) error {
	// A pointer, so a body without the field (or with null) is refused instead of read as false, which would
	// turn hardening off.
	var in struct {
		Hardened *bool `json:"hardened"`
	}
	if err := decodeJSON(r, &in); err != nil {
		return err
	}
	if in.Hardened == nil {
		return app.NewFieldError("hardened", "is required: true or false")
	}
	on, err := s.svc.SetHardening(r.Context(), r.PathValue("id"), *in.Hardened)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, appHardeningJSON{Hardened: on})
	return nil
}
