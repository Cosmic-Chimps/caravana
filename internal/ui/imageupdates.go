package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/imagetags"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Keeping images current in the console (feature 066, the designer's rulings R1 to R5 in
// specs/066-keep-images-current/contracts/console.md). Everything here reads and changes through
// internal/service. What a page draws is an image reference the app already names, the counts of two scans'
// critical and high findings and Caravana's own sentences: a digest only ever goes in a title attribute, and
// no finding, scanner text or registry credential reaches a page.

// imageUpdatesGuide is the guide's recipe for rebuilding an image in CI with a fresh base image (the "how" link
// of a service built by the owner's CI). Phase D writes that page.
const imageUpdatesGuide = "https://cosmic-chimps.github.io/caravana/operate/image-updates/#rebuild-in-ci"

// The kinds of line the Security tab draws for a service's newer image (secUpdate.Kind).
const (
	updBetter    = "better"    // it fixes something and adds no critical finding: offered
	updNotBetter = "notbetter" // it was judged and isn't offered
	updChecking  = "checking"  // its scan is queued, running or couldn't be made
	updFailed    = "failed"    // an update to it failed and was rolled back
)

// secUpdate is the line under a service's image on the Security tab: what a newer image is and does. Text is
// the whole sentence; Title is the candidate's digest, which is never in the sentence. Button says the viewer
// may update, so the Update form is drawn.
type secUpdate struct {
	Kind   string
	Text   sentence
	Title  string
	Button bool
}

// secRebuild is the line of a service whose image is the owner's own build (the designer's R1): built from Git
// here, whose button posts the Deploy of the app, or built by the owner's CI, which has a link to the guide.
type secRebuild struct {
	Git    bool
	Text   sentence
	How    string // the guide's address, for a CI build
	Button bool
}

// secVersionRow is one service with a version tag in the Image updates section: how far to look for a newer
// version of it. Value is off, patch or minor; Patch and Minor are the labels of the two lines.
type secVersionRow struct {
	Service string
	Tag     string
	Value   string
	Field   formField
	// Many says the app has several services, so the label names the service.
	Many bool
	// ShowPatch is false for a tag with fewer than three numbers: a patch line never has a newer version there.
	ShowPatch    bool
	Patch, Minor string // "0.6.x", "0.x"
}

// secHour is an option of the hour select: Any hour has an empty value.
type secHour struct {
	Value    string
	Label    string
	Selected bool
}

// secUpdateSettings is the Image updates section of the Security tab (R2) with what was typed.
type secUpdateSettings struct {
	// Auto is off, tag or patch. PatchDisabled greys the third radio while no service looks for versions.
	Auto          formField
	PatchDisabled bool
	Hour          formField
	Hours         []secHour
	Versions      []secVersionRow
	// ReadOnly says the viewer may look but not change (below maintain).
	ReadOnly bool
	Action   string
	// Saved says the section was just saved.
	Saved bool
}

// ---- the sentences ---------------------------------------------------------------------------

// countsWords is "6 critical and 2 high", "6 critical" or "2 high": the counts above zero, the worst first.
// "" for none.
func countsWords(critical, high int) string {
	switch {
	case critical > 0 && high > 0:
		return fmt.Sprintf("%d critical and %d high", critical, high)
	case critical > 0:
		return fmt.Sprintf("%d critical", critical)
	case high > 0:
		return fmt.Sprintf("%d high", high)
	}
	return ""
}

// imageNameTag is the name and the tag of an image reference: "ghcr.io/acme/hollo:0.6.5" is "hollo" and
// "0.6.5". The tag is "" when there is none; a digest is dropped.
func imageNameTag(ref string) (name, tag string) {
	ref, _, _ = strings.Cut(ref, "@")
	last := ref[strings.LastIndex(ref, "/")+1:]
	name, tag, _ = strings.Cut(last, ":")
	return name, tag
}

// updateFixesSentence is the rest of a better candidate's sentence, shared by a tag and a version:
// "Updating fixes 6 critical and 2 high; 2 critical remain. It adds none."
func updateFixesSentence(v service.ImageUpdateView) string {
	fixes, remains, adds := v.Verdict.Fixes, v.Verdict.Remains, v.Verdict.Adds
	s := "Updating fixes " + countsWords(fixes.Critical, fixes.High)
	if left := countsWords(remains.Critical, remains.High); left != "" {
		verb := "remain"
		if remains.Critical+remains.High == 1 {
			verb = "remains"
		}
		s += "; " + left + " " + verb
	}
	s += ". It adds "
	if a := countsWords(adds.Critical, adds.High); a != "" {
		return s + a + "."
	}
	return s + "none."
}

// secUpdateOf is a service's line for its newer image, or nil for none. currentTag is the tag of the image
// stored in the app (the "0.6.5" a version candidate is newer than). canDeploy says the viewer may update.
func secUpdateOf(now time.Time, v *service.ImageUpdateView, currentTag string, canDeploy bool) *secUpdate {
	if v == nil {
		return nil
	}
	u := &secUpdate{Title: v.Image}
	switch {
	case v.Failed:
		// The update was made and rolled back: Automatic updates won't try it again, and the owner may by hand
		// while the newer image still fixes something.
		u.Kind = updFailed
		u.Text = plainS("Updating to the newer image failed on " + secDate(now, v.FailedAt) + " and was rolled back. Automatic updates won't try it again.")
		u.Button = v.Verdict.Better && canDeploy
	case v.Scan == service.UpdateScanFailed || v.Scan == service.UpdateScanSkipped:
		u.Kind = updChecking
		u.Text = plainS("A newer image is out, but it couldn't be checked for vulnerabilities.")
		if v.Reason != "" {
			u.Text = plainS("A newer image is out, but it couldn't be checked for vulnerabilities. " + v.Reason)
		}
	case !v.Verdict.Scanned:
		u.Kind = updChecking
		u.Text = plainS("A newer image is out; it is being checked for vulnerabilities.")
	case v.Verdict.Better:
		u.Kind, u.Button = updBetter, canDeploy
		rest := plain(" " + updateFixesSentence(*v))
		switch v.Kind {
		case service.ImageUpdateTag:
			u.Text = sentence{mono(v.Ref), plain(" points to a newer image, found " + secDate(now, v.FoundAt) + "."), rest}
		default:
			name, tag := imageNameTag(v.Ref)
			line := ", a newer patch of "
			if v.Kind == service.ImageUpdateMinor {
				line = ", a newer minor version than "
			}
			u.Text = sentence{mono(name), plain(" "), mono(tag), plain(" is out" + line), mono(currentTag), plain("."), rest}
		}
	case v.Verdict.Adds.Critical > 0:
		u.Kind = updNotBetter
		u.Text = plainS(fmt.Sprintf("A newer image is out, but it adds %d critical, so it isn't offered.", v.Verdict.Adds.Critical))
	default:
		u.Kind = updNotBetter
		u.Text = plainS("A newer image is out, but it fixes none of these.")
	}
	return u
}

// secHintOf is the line of a service whose image has a newer version that isn't looked at, because the service's
// version line is off (task x3wc, the designer's R1 to R6), or nil for none. name and currentTag are the stored
// image's ("uptime-kuma", "2.5.12"). canMaintain adds the link to the service's row of the Image updates section:
// a newer patch asks for patch versions, a newer minor alone for minor versions.
func secHintOf(h *service.ImageHintView, svc, name, currentTag string, canMaintain bool) sentence {
	if h == nil || (h.Patch == "" && h.Minor == "") {
		return nil
	}
	const off = " scanned or offered while newer versions are off."
	var out sentence
	line := "patch"
	switch {
	case h.Patch != "" && h.Minor != "":
		out = sentence{mono(name), plain(" "), mono(h.Patch), plain(" is out, a newer patch of "), mono(currentTag), plain(", and "),
			mono(h.Minor), plain(", a newer minor version; neither is" + off)}
	case h.Patch != "":
		out = sentence{mono(name), plain(" "), mono(h.Patch), plain(" is out, a newer patch of "), mono(currentTag), plain(", but it isn't" + off)}
	default:
		line = "minor"
		out = sentence{mono(name), plain(" "), mono(h.Minor), plain(" is out, a newer minor version than "), mono(currentTag), plain(", but it isn't" + off)}
	}
	if canMaintain {
		out = append(out, plain(" "), linkPart("Turn on "+line+" versions", "#iu-ver-"+svc), plain("."))
	}
	return out
}

// repoWords is a repository address as the sentence names it: "github.com/acme/web" for
// "https://github.com/acme/web.git" and for "git@github.com:acme/web.git".
func repoWords(repository string) string {
	r := strings.TrimSpace(repository)
	for _, prefix := range []string{"https://", "http://", "ssh://"} {
		r = strings.TrimPrefix(r, prefix)
	}
	if after, ok := strings.CutPrefix(r, "git@"); ok {
		r = strings.Replace(after, ":", "/", 1)
	}
	r = strings.TrimPrefix(r, "git@")
	return strings.TrimSuffix(strings.TrimSuffix(r, "/"), ".git")
}

// secRebuildOf is the line of a service the owner builds (git or ci), or nil for an upstream image.
func secRebuildOf(sv service.ServiceScan, canDeploy bool) *secRebuild {
	switch sv.Rebuild {
	case service.RebuildGit:
		return &secRebuild{Git: true, Button: canDeploy, Text: sentence{plain("Built from "), mono(sv.RebuildBranch), plain(" of "),
			mono(repoWords(sv.RebuildFrom)), plain(". Build it again to take the newest base image.")}}
	case service.RebuildCI:
		return &secRebuild{How: imageUpdatesGuide, Text: sentence{plain("Built by your CI ("), mono(sv.RebuildFrom),
			plain("). Rebuild it there with a fresh base image: ")}}
	}
	return nil
}

// ---- the settings section ---------------------------------------------------------------------

// secHoursOf are the options of the hour select, the typed one selected.
func secHoursOf(selected string) []secHour {
	out := []secHour{{Value: "", Label: "Any hour", Selected: selected == ""}}
	for h := range 24 {
		v := strconv.Itoa(h)
		out = append(out, secHour{Value: v, Label: fmt.Sprintf("%02d:00 UTC", h), Selected: v == selected})
	}
	return out
}

// secUpdateSettingsOf is the section filled from the stored settings and the app's services: one row for each
// service whose stored image has a version tag.
func secUpdateSettingsOf(id string, set service.ImageUpdateSettings, a app.App, readOnly bool) *secUpdateSettings {
	f := &secUpdateSettings{Auto: formField{ID: "iu-auto", Value: set.Auto}, Hour: formField{ID: "iu-hour"},
		ReadOnly: readOnly, Action: "/apps/" + url.PathEscape(id) + "/image-updates/settings"}
	if f.Auto.Value == "" {
		f.Auto.Value = service.ImageAutoOff
	}
	if set.Hour != nil {
		f.Hour.Value = strconv.Itoa(*set.Hour)
	}
	f.Hours = secHoursOf(f.Hour.Value)
	f.Versions = secVersionRowsOf(set.Versions, a)
	f.refresh(set.Versions)
	return f
}

// secVersionRowsOf are the version rows of an app: its services whose image has a version tag.
func secVersionRowsOf(versions map[string]string, a app.App) []secVersionRow {
	var rows []secVersionRow
	for _, svc := range a.Services {
		if strings.Contains(svc.Image, "@") {
			continue // pinned by a digest
		}
		_, tag := imageNameTag(svc.Image)
		v, ok := imagetags.ParseVersion(tag)
		if !ok || v.IsPre() {
			continue
		}
		row := secVersionRow{Service: svc.Name, Tag: tag, Value: versions[svc.Name], Many: len(a.Services) > 1,
			Field: formField{ID: "iu-ver-" + svc.Name}, ShowPatch: v.Parts == 3 || versions[svc.Name] == service.ImageUpdatePatch}
		if row.Value == "" {
			row.Value = "off"
		}
		row.Patch = fmt.Sprintf("%s%d.%d.x", v.Prefix, v.Major, v.Minor)
		row.Minor = fmt.Sprintf("%s%d.x", v.Prefix, v.Major)
		rows = append(rows, row)
	}
	return rows
}

// refresh sets what depends on the rows: the third radio is greyed while no service looks for versions, unless
// it is the saved choice (then it stays the checked, enabled radio, so the form posts it).
func (f *secUpdateSettings) refresh(versions map[string]string) {
	looking := false
	for _, v := range versions {
		if v == service.ImageUpdatePatch || v == service.ImageUpdateMinor {
			looking = true
		}
	}
	f.PatchDisabled = !looking && f.Auto.Value != service.ImageAutoPatch
}

// ---- what the Security tab loads --------------------------------------------------------------

// attachUpdateLines sets each service's update, rebuild and newer-version lines and the panel's actions, from what AppScan read
// and the app's stored services. canDeploy and canMaintain say what the viewer may do.
func (s *server) attachUpdateLines(panel *secPanel, view service.AppScanView, rec store.AppRecord, c caps) {
	now := s.now().UTC()
	panel.Revision = rec.Revision
	for i := range panel.Services {
		sv := view.Services[i]
		name, current := "", ""
		if j := slices.IndexFunc(rec.App.Services, func(x app.Service) bool { return x.Name == sv.Service }); j >= 0 {
			name, current = imageNameTag(rec.App.Services[j].Image)
		}
		panel.Services[i].Update = secUpdateOf(now, sv.Update, current, c.Deploy)
		panel.Services[i].Rebuild = secRebuildOf(sv, c.Deploy)
		panel.Services[i].Hint = secHintOf(sv.Hint, sv.Service, name, current, c.Maintain)
	}
	if len(panel.Services) > 0 && c.Deploy && canUpdateImages(rec.App) {
		panel.CheckAction = "/apps/" + url.PathEscape(rec.App.ID) + "/image-updates/check"
	}
}

// secNewerShown is how many apps the Newer image column names before "+N".
const secNewerShown = 3

// newerApps are the apps a newer image is offered to, each once and linked to its Security tab, the first
// secNewerShown of them, and how many more there are (R4). The service of an app with several is named.
func newerApps(ctx context.Context, use secUses, newer []service.ScanUse) (shown []secUse, more int) {
	seen := map[string]bool{}
	var all []secUse
	for _, n := range newer {
		if seen[n.App] {
			continue
		}
		seen[n.App] = true
		all = append(all, use.of(ctx, n))
	}
	if len(all) > secNewerShown {
		return all[:secNewerShown], len(all) - secNewerShown
	}
	return all, 0
}

// ---- the history's line -----------------------------------------------------------------------

// imageUpdateSentence is the note line of a history entry that updated images (R5):
//
//   - one service, a moved tag: "Updated the image of web: fixes 6 critical and 2 high."
//   - one service, a newer version: "Updated web to hollo 0.6.7: fixes 6 critical."
//   - several: "Updated the images of web and worker: fixes 6 critical and 2 high."
//
// nil for any other deployment, and for one that failed: it updated nothing.
func imageUpdateSentence(rec store.DeploymentRecord) sentence {
	up := rec.ImageUpdate
	if up == nil || len(up.Services) == 0 || rec.Status != store.StatusHealthy && rec.Status != store.StatusRunning {
		return nil
	}
	var critical, high int
	names := make([]string, len(up.Services))
	for i, u := range up.Services {
		critical, high = critical+u.FixesCritical, high+u.FixesHigh
		names[i] = u.Service
	}
	var out sentence
	if u := up.Services[0]; len(up.Services) == 1 && u.Kind != service.ImageUpdateTag {
		name, tag := imageNameTag(u.Ref)
		out = sentence{plain("Updated "), mono(u.Service), plain(" to "), mono(name), plain(" "), mono(tag)}
	} else if len(up.Services) == 1 {
		out = sentence{plain("Updated the image of "), mono(u.Service)}
	} else {
		out = join(plainS("Updated the images of "), monoNames(names))
	}
	if fixes := countsWords(critical, high); fixes != "" {
		return append(out, plain(": fixes "+fixes+"."))
	}
	return append(out, plain("."))
}

// ---- the posts --------------------------------------------------------------------------------

// updateImages answers POST /apps/{id}/image-updates: the newer image of the service the form names is deployed,
// on the revision the page was drawn from (303 back to the Security tab). A refusal draws the tab again with its
// sentence: another change made since (409), a service with nothing to update to (409) or a stopped app (409).
func (s *server) updateImages(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	revision, ok := s.formRevision(w, r, "update it")
	if !ok {
		return
	}
	var services []string
	if name := strings.TrimSpace(r.PostForm.Get("service")); name != "" {
		services = []string{name}
	}
	_, err := s.svc.UpdateImages(ctx, id, services, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+url.PathEscape(id)+"/deployments", http.StatusSeeOther)
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case errors.Is(err, service.ErrAppChanged):
		s.securityRefusal(w, r, id, http.StatusConflict, plainS(changedSincePage))
	case errors.Is(err, service.ErrNoImageUpdate):
		s.securityRefusal(w, r, id, http.StatusConflict, plainS(noImageUpdateWords(err)))
	default:
		status, notice, ok := refuseDeploy(&deployForm{}, err)
		if !ok {
			s.serverError(w, r, "update the images of an app", err)
			return
		}
		s.securityRefusal(w, r, id, status, notice)
	}
}

// noImageUpdateWords is the sentence of a refused update: the service's own words, which for an app that keeps a
// Compose file the new image can't be written into are the reason, and otherwise the plain "nothing to update
// to".
func noImageUpdateWords(err error) string {
	var refusal *service.RefusalError
	if errors.As(err, &refusal) {
		msg := strings.TrimSuffix(refusal.Err.Error(), ": "+service.ErrNoImageUpdate.Error())
		if strings.HasPrefix(msg, "the Compose file") {
			return refusalWords(errors.New(msg))
		}
	}
	return refusalWords(service.ErrNoImageUpdate)
}

// checkAppImages answers POST /apps/{id}/image-updates/check: the app's services are looked at for a newer
// image in the background (303 to the Security tab, which says so). The scanner not installed is 409.
func (s *server) checkAppImages(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	switch err := s.svc.RequestImageUpdateCheck(r.Context(), id); {
	case err == nil:
		http.Redirect(w, r, "/apps/"+url.PathEscape(id)+"/security?checking=1", http.StatusSeeOther)
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case errors.Is(err, service.ErrScannerNotInstalled):
		s.securityRefusal(w, r, id, http.StatusConflict, plainS(refusalWords(err)))
	default:
		s.serverError(w, r, "check an app for newer images", err)
	}
}

// saveImageUpdateSettings answers POST /apps/{id}/image-updates/settings: whether and when Caravana updates the
// app's images on its own, and how far it looks for newer versions of each service. A bad value draws the tab
// again at its input with what was typed (422); success is 303 to the section with the saved notice. A radio
// that was greyed posts nothing, so a missing choice keeps the saved one.
func (s *server) saveImageUpdateSettings(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	stored, err := s.svc.ImageUpdateSettings(ctx, id)
	if err != nil {
		s.serverError(w, r, "read the image update settings", err)
		return
	}
	form := secUpdateSettingsOf(id, stored, rec.App, false)
	if auto := strings.TrimSpace(r.PostForm.Get("auto")); auto != "" {
		form.Auto.Value = auto
	}
	hour := strings.TrimSpace(r.PostForm.Get("hour"))
	form.Hour.Value, form.Hours = hour, secHoursOf(hour)
	in := service.ImageUpdateSettings{Auto: form.Auto.Value, Versions: map[string]string{}}
	for i := range form.Versions {
		row := &form.Versions[i]
		if v := strings.TrimSpace(r.PostForm.Get("version." + row.Service)); v != "" {
			row.Value = v
		}
		if row.Value != "off" {
			in.Versions[row.Service] = row.Value
		}
	}
	form.PatchDisabled = false
	if hour != "" {
		n, err := strconv.Atoi(hour)
		if err != nil {
			form.Hour.Error, form.Hour.Alert = plainS(secBadHour), true
			s.securityPageWith(w, r, http.StatusUnprocessableEntity, id, nil, form)
			return
		}
		in.Hour = &n
	}
	_, err = s.svc.SetImageUpdateSettings(ctx, id, in)
	var fe *app.FieldError
	switch {
	case err == nil:
		http.Redirect(w, r, "/apps/"+url.PathEscape(id)+"/security?saved=1#image-updates", http.StatusSeeOther)
	case errors.As(err, &fe):
		msg := plainS(refusalWords(errors.New(fe.Message)))
		switch {
		case fe.Field == "auto":
			form.Auto.Error = msg
		case fe.Field == "hour":
			form.Hour.Error = msg
		default:
			for i := range form.Versions {
				if fe.Field == "versions."+form.Versions[i].Service {
					form.Versions[i].Field.Error = msg
				}
			}
		}
		s.securityPageWith(w, r, http.StatusUnprocessableEntity, id, nil, form)
	default:
		s.serverError(w, r, "save the image update settings", err)
	}
}

// checkAllImages answers POST /ops/security/image-updates/check: every app's services are looked at for a newer
// image in the background (303 to Operator › Security, which says so). The scanner not installed is 409.
func (s *server) checkAllImages(w http.ResponseWriter, r *http.Request, session string) {
	switch err := s.svc.RequestImageUpdateCheck(r.Context(), ""); {
	case err == nil:
		http.Redirect(w, r, "/ops/security?checking=1", http.StatusSeeOther)
	case errors.Is(err, service.ErrScannerNotInstalled):
		s.drawOpsSecurity(w, r, http.StatusConflict, plainS(refusalWords(err)), nil)
	default:
		s.serverError(w, r, "check for newer images", err)
	}
}

// securityRefusal draws the Security tab again with a refusal above the panel.
func (s *server) securityRefusal(w http.ResponseWriter, r *http.Request, id string, status int, refusal sentence) {
	s.securityPageWith(w, r, status, id, refusal, nil)
}

// canUpdateImages says an app may ever have a newer image: a static site (feature 064) serves its files from
// Caravana's own image, which Caravana moves itself (065), so it has no Image updates section and no Check now.
func canUpdateImages(a app.App) bool {
	for _, svc := range a.Services {
		if svc.Site == nil {
			return true
		}
	}
	return false
}
