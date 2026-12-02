package api

import (
	"net/http"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/imagetags"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// Keeping images current (feature 066). What the answers hold is the image
// references and digests the app already names, the counts of the two scans'
// critical and high findings, and Caravana's own words; the findings themselves
// stay in getAppScan (constitution VII).

const codeNoImageUpdate = "no_image_update"

// imageUpdateSettingsJSON is an app's settings for updating its images (schema
// ImageUpdateSettings). Hour is null for any hour; Versions is never null.
type imageUpdateSettingsJSON struct {
	Auto     string            `json:"auto"`
	Hour     *int              `json:"hour"`
	Versions map[string]string `json:"versions"`
}

func toImageUpdateSettingsJSON(s service.ImageUpdateSettings) imageUpdateSettingsJSON {
	out := imageUpdateSettingsJSON{Auto: s.Auto, Hour: s.Hour, Versions: s.Versions}
	if out.Auto == "" {
		out.Auto = service.ImageAutoOff
	}
	if out.Versions == nil {
		out.Versions = map[string]string{}
	}
	return out
}

// imageUpdateCountsJSON is a number of findings by the two severities an update is
// judged on (schema ImageUpdateCounts).
type imageUpdateCountsJSON struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
}

// imageUpdateVerdictJSON is what a candidate does to the live image's findings
// (schema ImageUpdateVerdict). It is all zero, with scanned false, until both
// images have a stored scan.
type imageUpdateVerdictJSON struct {
	Scanned  bool                  `json:"scanned"`
	Fixes    imageUpdateCountsJSON `json:"fixes"`
	Remains  imageUpdateCountsJSON `json:"remains"`
	Adds     imageUpdateCountsJSON `json:"adds"`
	Better   bool                  `json:"better"`
	KEVFixed int                   `json:"kevFixed"`
}

func toImageUpdateVerdictJSON(v imagetags.Verdict) imageUpdateVerdictJSON {
	counts := func(c imagetags.Counts) imageUpdateCountsJSON { return imageUpdateCountsJSON{c.Critical, c.High} }
	return imageUpdateVerdictJSON{Scanned: v.Scanned, Fixes: counts(v.Fixes), Remains: counts(v.Remains), Adds: counts(v.Adds),
		Better: v.Better, KEVFixed: v.KEVFixed}
}

// imageUpdateJSON is the newer image found for a service (schema ImageUpdate).
type imageUpdateJSON struct {
	Kind    string                 `json:"kind"`
	Ref     string                 `json:"ref"`
	Image   string                 `json:"image"`
	Current string                 `json:"current"`
	FoundAt time.Time              `json:"foundAt"`
	Scan    string                 `json:"scan"`
	Reason  string                 `json:"reason,omitempty"`
	Verdict imageUpdateVerdictJSON `json:"verdict"`
	// FailedImage and FailedAt say the newest update to a candidate failed; Failed says it was this one.
	FailedImage string     `json:"failedImage,omitempty"`
	FailedAt    *time.Time `json:"failedAt,omitempty"`
	Failed      bool       `json:"failed"`
}

func toImageUpdateJSON(v *service.ImageUpdateView) *imageUpdateJSON {
	if v == nil {
		return nil
	}
	return &imageUpdateJSON{Kind: v.Kind, Ref: v.Ref, Image: v.Image, Current: v.Current, FoundAt: v.FoundAt.UTC(), Scan: v.Scan,
		Reason: v.Reason, Verdict: toImageUpdateVerdictJSON(v.Verdict), FailedImage: v.FailedImage, FailedAt: timePtr(v.FailedAt),
		Failed: v.Failed}
}

// imageHintJSON is a newer version tag of a service's image, found while its version
// line is off (schema ImageHint): never scanned and never offered.
type imageHintJSON struct {
	Patch string `json:"patch,omitempty"`
	Minor string `json:"minor,omitempty"`
}

func toImageHintJSON(h *service.ImageHintView) *imageHintJSON {
	if h == nil {
		return nil
	}
	return &imageHintJSON{Patch: h.Patch, Minor: h.Minor}
}

// imageUpdateServiceJSON is one service of getImageUpdates (schema ImageUpdateService):
// the newer image found for it, or what built its image when only a rebuild brings a
// newer base, and the newer version found while its version line is off.
type imageUpdateServiceJSON struct {
	Service       string           `json:"service"`
	Image         string           `json:"image"`
	Update        *imageUpdateJSON `json:"update,omitempty"`
	NewerVersion  *imageHintJSON   `json:"newerVersion,omitempty"`
	Rebuild       string           `json:"rebuild,omitempty"`
	RebuildFrom   string           `json:"rebuildFrom,omitempty"`
	RebuildBranch string           `json:"rebuildBranch,omitempty"`
}

// imageUpdatesJSON is schema ImageUpdates.
type imageUpdatesJSON struct {
	App       string                   `json:"app"`
	Installed bool                     `json:"installed"`
	Settings  imageUpdateSettingsJSON  `json:"settings"`
	Services  []imageUpdateServiceJSON `json:"services"`
}

// getImageUpdates answers GET /v1/apps/{id}/image-updates: the app's settings and,
// for each service of its live deployment, the newer image found for it. While the
// image scanner isn't installed the answer is 200 with `installed: false`, the
// settings the app has and no services. 404 for an app that doesn't exist.
func (s *server) getImageUpdates(w http.ResponseWriter, r *http.Request) error {
	v, err := s.svc.AppScan(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	// The settings are the app's whether or not the scanner is installed: AppScan leaves them out without it.
	set, err := s.svc.ImageUpdateSettings(r.Context(), v.App)
	if err != nil {
		return err
	}
	out := imageUpdatesJSON{App: v.App, Installed: v.Installed, Settings: toImageUpdateSettingsJSON(set),
		Services: make([]imageUpdateServiceJSON, 0, len(v.Services))}
	for _, sv := range v.Services {
		out.Services = append(out.Services, imageUpdateServiceJSON{Service: sv.Service, Image: sv.Image, Update: toImageUpdateJSON(sv.Update), NewerVersion: toImageHintJSON(sv.Hint),
			Rebuild: sv.Rebuild, RebuildFrom: sv.RebuildFrom, RebuildBranch: sv.RebuildBranch})
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// imageUpdateSettingsRequest is schema ImageUpdateSettingsRequest. A PUT replaces the
// settings: a missing hour is any hour and a missing versions is none.
type imageUpdateSettingsRequest struct {
	Auto     string            `json:"auto"`
	Hour     *int              `json:"hour"`
	Versions map[string]string `json:"versions"`
}

// putImageUpdateSettings answers PUT /v1/apps/{id}/image-updates/settings with the
// settings as saved. A bad value is 400 invalid_field naming it: `auto` (off, tag or
// patch), `hour` (0 to 23 or null) or `versions.<service>` (patch or minor, for a
// service of the app whose image has a version tag).
func (s *server) putImageUpdateSettings(w http.ResponseWriter, r *http.Request) error {
	var in imageUpdateSettingsRequest
	if err := decodeJSON(r, &in); err != nil {
		return err
	}
	saved, err := s.svc.SetImageUpdateSettings(r.Context(), r.PathValue("id"),
		service.ImageUpdateSettings{Auto: in.Auto, Hour: in.Hour, Versions: in.Versions})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toImageUpdateSettingsJSON(saved))
	return nil
}

// imageUpdateChecking is schema ImageUpdateChecking.
type imageUpdateChecking struct {
	Checking bool `json:"checking"`
}

// checkAppImageUpdates answers POST /v1/apps/{id}/image-updates/check with 202: it
// looks for a newer image for each service of the app's live deployment in the
// background and queues a scan of each candidate; getImageUpdates shows what it
// finds. 409 scanner_not_installed while the add-on isn't installed, 404 for an app
// that doesn't exist.
func (s *server) checkAppImageUpdates(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.RequestImageUpdateCheck(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, imageUpdateChecking{Checking: true})
	return nil
}

// checkImageUpdates answers POST /v1/image-updates/check with 202: the same for
// every app. Admin only.
func (s *server) checkImageUpdates(w http.ResponseWriter, r *http.Request) error {
	if err := s.svc.RequestImageUpdateCheck(r.Context(), ""); err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, imageUpdateChecking{Checking: true})
	return nil
}

// updateImagesRequest is schema UpdateImagesRequest. Without services every
// service whose newer image fixes something is updated.
type updateImagesRequest struct {
	Services []string `json:"services"`
}

// updateImages answers POST /v1/apps/{id}/image-updates: it deploys the newer image
// of each named service (every service with a better one when the body is left out),
// the image the scans judged and not what its tag points at now, and keeps the other
// services on what they run. Like deployApp it answers 202 with the deployment and
// its Location, and `If-Match` with the revision from getApp saves only if the app is
// still that (412 app_changed). 409 no_image_update when there is nothing to update
// (naming `services[i]` for a service that was asked for), app_stopped or
// app_not_defined; the deploy's own codes otherwise.
func (s *server) updateImages(w http.ResponseWriter, r *http.Request) error {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(deployWriteDeadline))

	ctx, err := withOrigin(r)
	if err != nil {
		return err
	}
	var in updateImagesRequest
	if _, err := decodeOptionalJSON(r, &in); err != nil {
		return err
	}
	cond, err := ifMatch(r)
	if err != nil {
		return err
	}
	id := r.PathValue("id")
	res, err := s.svc.UpdateImages(ctx, id, in.Services, cond, app.TriggerManual)
	if err != nil {
		return err
	}
	writeDeployResult(w, id, res)
	return nil
}

// attentionUpdateJSON is the update that fixes an image_vulnerable item (schema
// AttentionUpdate).
type attentionUpdateJSON struct {
	Ref           string `json:"ref"`
	Kind          string `json:"kind"`
	FixesCritical int    `json:"fixesCritical"`
	FixesHigh     int    `json:"fixesHigh"`
}

// deploymentImageUpdateJSON is what a deployment that updated images changed (schema
// DeploymentImageUpdate).
type deploymentImageUpdateJSON struct {
	Services []deploymentImageUpdateServiceJSON `json:"services"`
}

type deploymentImageUpdateServiceJSON struct {
	Service       string `json:"service"`
	From          string `json:"from"`
	To            string `json:"to"`
	Ref           string `json:"ref"`
	Kind          string `json:"kind"`
	FixesCritical int    `json:"fixesCritical"`
	FixesHigh     int    `json:"fixesHigh"`
}

func toDeploymentImageUpdateJSON(u *app.ImageUpdate) *deploymentImageUpdateJSON {
	if u == nil {
		return nil
	}
	out := &deploymentImageUpdateJSON{Services: make([]deploymentImageUpdateServiceJSON, 0, len(u.Services))}
	for _, sv := range u.Services {
		out.Services = append(out.Services, deploymentImageUpdateServiceJSON{Service: sv.Service, From: sv.From, To: sv.To, Ref: sv.Ref,
			Kind: sv.Kind, FixesCritical: sv.FixesCritical, FixesHigh: sv.FixesHigh})
	}
	return out
}
