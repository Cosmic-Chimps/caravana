package ui

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Settings › Registries (feature 017, and 021 page 3): the credentials Caravana
// uses to read private images, one connection row each. Every form is a plain
// post, so the page works without script. The password is write-only: no struct here has a field for it, so no
// page can show it.

// registryCheck is the outcome of the last "Test" of a registry's credentials.
type registryCheck struct {
	OK      bool
	Message string // why it was refused or couldn't be reached; when OK, what the test can't tell (an entry with a path)
	When    when
}

// registryForm is what a Registries form shows: the registry entry (a host, or
// host/path; the "host" field) and user name as saved or as typed, and the
// field a refusal names. Never the password.
type registryForm struct {
	Host, Username string
	Field          string // the field at fault, after a refusal
	Err            *fieldError
	// Focus puts the cursor in the password field when the form is drawn open: the
	// owner came by "Update password".
	Focus bool
}

// registryRow is one registry entry, one connection row.
type registryRow struct {
	Host, Username string // Host is the entry: a host, or host/path
	Limited        bool   // the entry has a path: the host's own entry, if any, covers its images after a removal
	Mark           string // registriesState's: failed, healthy or idle
	UsedBy         string // "used by 3 apps", or "not used"
	// State and Event are the row's two lines: how the credentials stand ("works",
	// "refused", "changed · not tested since", "not tested yet") and the last
	// thing that happened to them ("tested 2 hours ago", "saved 5 minutes ago").
	State, Event string
	StateFailed  bool
	Check        *registryCheck // nil until the credentials were tested
	Edit         registryForm   // what the row's edit form shows
	Open         bool           // the edit form is shown open: it was refused, or asked for with ?edit=
	// EditHref is where "Update password" goes: this page with the row's edit
	// form open, which needs no script.
	EditHref string
}

// registryNotice is a sentence under the section's heading.
type registryNotice struct {
	Text string
	Bad  bool // a refusal: shown as an alert with the failed mark
}

// registriesData is the whole section.
type registriesData struct {
	Rows   []registryRow
	Notice *registryNotice
	Alert  *fieldError // a refusal that names no field, such as Nomad being down
	Add    registryForm
	// EditHost says which row's (entry's) edit form is open; Edit is what it was refused with
	// (its Host is empty when it wasn't refused).
	EditHost string
	Edit     registryForm
	// Saved and Tested come from the redirect after a save or a test: Tested is
	// the entry whose result to announce.
	Saved  bool
	Tested string
}

// registryFieldView is one input of a Registries form.
type registryFieldView struct {
	ID, Name, Label, Type, Value, Placeholder, Hint, Err string
	Focus                                                bool
}

// regField builds an input of a Registries form for the template. idPrefix
// keeps the ids of the add form and of each row's edit form apart; name is the
// input's name, which is also the field a refusal names. A password input is
// never given a value.
func regField(f registryForm, idPrefix, name, label, placeholder, hint string) registryFieldView {
	v := registryFieldView{ID: idPrefix + "-" + name, Name: name, Label: label, Type: "text", Placeholder: placeholder, Hint: hint}
	switch name {
	case "host":
		v.Value = f.Host
	case "username":
		v.Value = f.Username
	case "password":
		v.Type = "password"
		v.Focus = f.Focus
	}
	if f.Field == name && f.Err != nil {
		v.Err = f.Err.Text
	}
	return v
}

// showRegistries answers GET /settings/registries. The notice comes from the
// redirect after a save or a test; ?edit=<entry> opens that registry's edit form.
func (s *server) showRegistries(w http.ResponseWriter, r *http.Request, session string) {
	q := r.URL.Query()
	s.renderSettings(w, r, entryRegistries, settingsData{Registries: registriesData{
		Saved: q.Get("registries") == "saved", Tested: q.Get("tested"), EditHost: q.Get("edit"),
	}})
}

// saveRegistry answers POST /settings/registries, for the add form and for a
// row's edit form (which also posts the registry's host and edit=1). An empty
// password keeps the one stored. A refusal draws the page again with what was
// typed, except the password.
func (s *server) saveRegistry(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	host, user := strings.TrimSpace(r.PostFormValue("host")), strings.TrimSpace(r.PostFormValue("username"))
	var password *string
	if v := r.PostFormValue("password"); v != "" {
		password = &v
	}
	edit := r.PostFormValue("edit") == "1"

	reg, err := s.svc.SaveRegistry(r.Context(), host, user, password)
	if err == nil {
		http.Redirect(w, r, "/settings/registries?registries=saved", http.StatusSeeOther)
		return
	}

	form := registryForm{Host: host, Username: user}
	data := registriesData{Add: form}
	if edit {
		data = registriesData{EditHost: host, Edit: form}
	}
	var fieldErr *app.FieldError
	var status int // 200 unless Nomad is why
	switch {
	case errors.As(err, &fieldErr):
		form.Field, form.Err = fieldErr.Field, &fieldError{Text: registryFieldMessage(fieldErr)}
		if form.Field == "path" {
			form.Field = "host" // the path is typed in the registry field: host/path
		}
		if edit {
			data.Edit = form
		} else {
			data.Add = form
		}
	case reg.Host != "":
		// Saved, but the running apps' copies couldn't be told. The service's words say so, unless Nomad
		// didn't answer in time.
		s.log.Warn("registry saved, but its copies weren't updated", "registry", reg.Host, "error", err)
		words := capital(err.Error())
		if service.NomadTimedOut(err.Error()) {
			words = "Saved, but " + service.NomadTimedOutWords + ", so apps already deployed may still have the old credentials. Save them again to finish."
		}
		if errors.Is(err, deploy.ErrNomadUnavailable) || errors.Is(err, deploy.ErrNomadRejected) {
			status = http.StatusBadGateway
		}
		data = registriesData{Alert: &fieldError{Text: words}}
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		s.log.Warn("can't save the registry credentials", "registry", host, "error", err)
		data = registriesData{Add: data.Add, EditHost: data.EditHost, Edit: data.Edit,
			Alert: &fieldError{Text: nomadFailure(err, ", so the credentials may not have been saved. Save them again.",
				"Nomad couldn't keep the credentials, so nothing was saved: "+err.Error())}}
		status = http.StatusBadGateway
	default:
		s.serverError(w, r, "save registry", err)
		return
	}
	s.renderSettings(w, r, entryRegistries, settingsData{Registries: data, Status: status})
}

// registryFieldMessage is a field error as a sentence for the input it names: the
// service's messages are written to follow the field's name ("is required").
func registryFieldMessage(fe *app.FieldError) string {
	name := map[string]string{"host": "The registry", "path": "The path", "username": "The user name", "password": "The password or token"}[fe.Field]
	// A message about the value itself already starts with it: "acme" isn't a
	// registry host.
	if name == "" || strings.HasPrefix(fe.Message, "\"") {
		return fe.Message
	}
	return name + " " + fe.Message
}

// testRegistry answers POST /settings/registries/test, with the entry (a host,
// or host/path) in the form's "host" field. The outcome is stored, and the page
// it goes back to announces it.
func (s *server) testRegistry(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	reg, err := s.svc.TestRegistry(r.Context(), r.PostFormValue("host"))
	switch {
	case err == nil:
		http.Redirect(w, r, "/settings/registries?tested="+url.QueryEscape(reg.Key()), http.StatusSeeOther)
	case errors.Is(err, store.ErrNotFound):
		http.Redirect(w, r, "/settings/registries", http.StatusSeeOther)
	default:
		s.serverError(w, r, "test registry", err)
	}
}

// removeRegistry answers POST /settings/registries/remove, with the entry in the
// form's "host" field. The page asks first (a <details>); this is the post it
// sends. Apps already running keep running.
func (s *server) removeRegistry(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	entry := r.PostFormValue("host")
	err := s.svc.DeleteRegistry(r.Context(), entry)
	switch {
	case err == nil, errors.Is(err, store.ErrNotFound):
		http.Redirect(w, r, "/settings/registries", http.StatusSeeOther)
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		s.log.Warn("can't remove the registry credentials", "registry", entry, "error", err)
		s.renderSettings(w, r, entryRegistries, settingsData{Status: http.StatusBadGateway,
			Registries: registriesData{Alert: &fieldError{Text: registryRemoveWords(err)}}})
	default:
		s.serverError(w, r, "remove registry", err)
	}
}

// registryRemoveWords is the sentence for a removal Nomad stopped: before the entry was removed, or after,
// while the copies apps hold were being rewritten ("removed, but ...").
func registryRemoveWords(err error) string {
	cause := service.NomadCause(err.Error())
	if strings.HasPrefix(err.Error(), "removed, but") {
		if service.NomadTimedOut(err.Error()) {
			return "Removed, but " + service.NomadTimedOutWords + ", so apps already deployed may still have its credentials."
		}
		return "Removed, but apps already deployed still have the old credentials: " + cause
	}
	return nomadFailure(err, ", so the registry is still listed, and its credentials may already be gone. Remove it again.",
		"Nomad couldn't remove the credentials, so the registry is still listed: "+cause)
}

// registriesSection fills in the rows of the page and the notice the request
// carries, keeping what the handler set. The rows' marks are registriesState's,
// the same function the nav counts with; refused registries come first, then
// the others by host.
func registriesSection(now time.Time, facts settingsFacts, st entryState, data registriesData) registriesData {
	use := registryUse(facts.Apps, facts.Registries)
	data.Rows = make([]registryRow, 0, len(facts.Registries))
	for i, reg := range facts.Registries {
		entry := reg.Key()
		row := registryRow{Host: entry, Limited: reg.Path != "", Username: reg.Username, Mark: st.Rows[i], UsedBy: usedBy(use[entry], "app"),
			Edit: registryForm{Host: entry, Username: reg.Username}}
		switch t := reg.LastTest; {
		case t != nil && t.OK:
			row.Check = &registryCheck{OK: true, Message: t.Message, When: whenOf(now, &t.At, "")}
			row.State, row.Event = "works", "tested "+row.Check.When.Text
		case t != nil:
			row.Check = &registryCheck{Message: t.Message, When: whenOf(now, &t.At, "")}
			row.State, row.StateFailed, row.Event = "refused", true, "tested "+row.Check.When.Text
		case reg.UpdatedAt.After(reg.CreatedAt):
			// A save that changed the credentials forgot the last test (the service does that), so
			// nothing says whether they work: that is not a problem, and not a mark on the nav.
			row.State, row.Event = "changed · not tested since", "saved "+whenOf(now, &reg.UpdatedAt, "").Text
		default:
			row.State, row.Event = "not tested yet", "added "+whenOf(now, &reg.CreatedAt, "").Text
		}
		if entry == data.EditHost {
			row.Open = true
			if data.Edit.Host != "" {
				row.Edit = data.Edit
			} else {
				row.Edit.Focus = true // "Update password": ready to type it
			}
		}
		data.Rows = append(data.Rows, row)
	}
	sortStable(data.Rows, func(r registryRow) int { return markRank(r.Mark) })
	for i := range data.Rows {
		data.Rows[i].EditHref = "/settings/registries?edit=" + url.QueryEscape(data.Rows[i].Host) + "#registry-edit-" + strconv.Itoa(i)
	}

	switch {
	case data.Saved:
		data.Notice = &registryNotice{Text: "Saved. Test them to clear the warning."}
	case data.Tested != "":
		for _, row := range data.Rows {
			switch {
			case row.Host != data.Tested || row.Check == nil:
			case row.Check.OK:
				text := row.Host + " accepted the credentials."
				if row.Check.Message != "" {
					text += " " + row.Check.Message
				}
				data.Notice = &registryNotice{Text: text}
			default:
				data.Notice = &registryNotice{Text: row.Host + " refused the credentials: " + strings.TrimSuffix(row.Check.Message, ".") + ".", Bad: true}
			}
		}
	}
	return data
}
