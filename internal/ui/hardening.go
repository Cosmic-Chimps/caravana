package ui

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Hardened container defaults on Configure (feature 067, plan D7). The Services section opens with the app's
// state: "Hardened" (every service runs with app.DefaultCapabilities, no new privileges and a process limit)
// or "Docker's defaults" (an app made before hardening, whose owner hasn't turned it on), with the button that
// turns it the other way (POST /apps/{id}/hardening, the same service call as the API's PUT). It deploys
// nothing: the next deploy replaces every service, and the confirmation says so. Each service then shows, read
// only, what it asks for beyond or below the default; those settings are made in the Compose file, its overlay
// or through the API, never in this form, and the Compose form keeps an overlay's (composeDraft.keepSecurity).

// hardeningView is the app's state, with the form that changes it. Saved is "on", "off" or "same" after a
// post, "" otherwise.
type hardeningView struct {
	ID string
	On bool
	// Words is the one sentence of the state; Note says what a hardened app lets a service ask for, or what
	// turning it on does.
	Words, Note sentence
	// CanChange says the viewer may turn it on or off (maintain on the app).
	CanChange bool
	Action    string
	// Ask is the confirmation's sentence; Button the label of both the summary and the submit.
	Ask    sentence
	Button string
	// Want is what the form posts: the setting it asks for.
	Want  string
	Saved sentence
	// SavedMark is the Saved line's mark: "healthy" when hardening was turned on, "idle" when it was turned off
	// or nothing changed, so turning protection off never shows the healthy mark.
	SavedMark string
}

// hardeningOf makes the panel of an app. live is the app's live deployment, the newest healthy one (nil when
// none is): when it ran with the other setting, the state says the setting waits for the next deploy, so the
// panel never calls an app hardened while its copies still run with Docker's defaults, or the other way round.
// A deploy that failed or still runs changes nothing here: its copies aren't the ones running.
func hardeningOf(id string, on bool, live *store.DeploymentRecord, canChange bool, saved string) hardeningView {
	pending := live != nil && live.Deployment.Hardened != on
	minimum := fmt.Sprintf("%d capabilities, no new privileges and a process limit of %d", len(app.DefaultCapabilities), app.DefaultPidsLimit)
	v := hardeningView{ID: id, On: on, CanChange: canChange, Action: "/apps/" + url.PathEscape(id) + "/hardening"}
	if on {
		v.Words = plainS("Hardened: services run with the documented minimum (" + fmt.Sprintf("%d capabilities, no new privileges, a process limit", len(app.DefaultCapabilities)) + ").")
		if pending {
			v.Words = plainS("Hardening is on from the next deploy: the services still run with Docker's defaults.")
		}
		v.Note = plainS("A service that needs more asks for it in its definition, and each deploy says which ones do.")
		v.Button, v.Want = "Turn off hardening", "off"
		v.Ask = plainS("Services run with Docker's defaults again: " + fmt.Sprintf("%d capabilities, new privileges allowed and no process limit", len(app.DockerCapabilities)) +
			". Nothing changes until the next deploy, which replaces every service.")
	} else {
		v.Words = plainS("Docker's defaults: hardening is off for this app.")
		if pending {
			v.Words = plainS("Hardening is off from the next deploy: the services still run with the documented minimum.")
		}
		v.Note = plainS("A service that sets nothing runs with Docker's " + fmt.Sprintf("%d", len(app.DockerCapabilities)) + " capabilities, new privileges allowed and no process limit.")
		v.Button, v.Want = "Turn on hardening", "on"
		v.Ask = plainS("Services will run with " + minimum + ". Nothing changes until the next deploy, which replaces every service. A service that needs more asks for it in its definition.")
	}
	// The query string says what was saved; a reloaded or bookmarked address may no longer match the state, and
	// then says nothing. The state sentence says which way it went, so the line says only what follows.
	switch {
	case saved == "on" && on:
		v.Saved, v.SavedMark = plainS("Saved. Nothing changes until the next deploy, which replaces every service."), "healthy"
	case saved == "off" && !on:
		v.Saved, v.SavedMark = plainS("Saved. Nothing changes until the next deploy, which replaces every service."), "idle"
	case saved == "same":
		v.Saved, v.SavedMark = plainS("Nothing changed."), "idle"
	}
	return v
}

// securityRow is one fact of a service's security.
type securityRow struct {
	Label string
	Value sentence
}

// securityView is a service's Security panel, read-only. Default says the service asks for nothing: it runs
// with Default's words. Otherwise Rows are the four settings and More the exceptions in the deploy warning's
// words (hardened apps only).
type securityView struct {
	Service  string
	AnchorID string
	Default  sentence
	Rows     []securityRow
	More     sentence
}

// capabilityWords says a service's capabilities: "the default" (or Docker's), "the default + sys_chroot", or the
// whole list when it drops some. An empty list is "none".
func capabilityWords(sec *app.Security, hardened bool) sentence {
	base := "the default"
	if !hardened {
		base = "Docker's defaults"
	}
	if sec == nil || (len(sec.CapAdd) == 0 && len(sec.CapDrop) == 0) {
		return plainS(base)
	}
	if len(sec.CapDrop) > 0 {
		eff := sec.Effective(hardened)
		if len(eff) == 0 {
			return plainS("none")
		}
		return listOf(eff)
	}
	adds := slices.Clone(sec.CapAdd)
	slices.Sort(adds)
	if !hardened {
		// Docker's defaults already hold every capability a service may add.
		return plainS(base)
	}
	out := plainS(base + " + ")
	for i, c := range adds {
		if i > 0 {
			out = append(out, plain(", "))
		}
		out = append(out, mono(c))
	}
	return out
}

// asksNothing says a service's security changes nothing: no field is set.
func asksNothing(sec *app.Security) bool {
	return sec == nil || (len(sec.CapAdd) == 0 && len(sec.CapDrop) == 0 && !sec.NewPrivileges && sec.PidsLimit == 0 && !sec.ReadOnlyRoot)
}

// securityViewOf makes a service's panel for an app that is hardened or not.
func securityViewOf(svc app.Service, hardened bool) securityView {
	v := securityView{Service: svc.Name, AnchorID: "security-" + svc.Name}
	if asksNothing(svc.Security) {
		if hardened {
			v.Default = plainS(fmt.Sprintf("The default: %d capabilities, no new privileges, at most %d processes.", len(app.DefaultCapabilities), app.DefaultPidsLimit))
		} else {
			v.Default = plainS("Docker's defaults.")
		}
		return v
	}
	sec := svc.Security
	privileges := "not allowed"
	if sec.NewPrivileges || !hardened {
		privileges = "allowed"
	}
	limit := "none"
	switch {
	case sec.PidsLimit > 0:
		limit = strconv.Itoa(sec.PidsLimit)
	case hardened:
		limit = strconv.Itoa(app.DefaultPidsLimit) + " (the default)"
	}
	root := "writable"
	if sec.ReadOnlyRoot {
		root = "read-only"
	}
	v.Rows = []securityRow{
		{"Capabilities", capabilityWords(sec, hardened)},
		{"New privileges", plainS(privileges)},
		{"Process limit", plainS(limit)},
		{"Root filesystem", plainS(root)},
	}
	if ex := sec.Exceptions(hardened); len(ex) > 0 {
		// The deploy warning's words, with the capability names in mono as in the Capabilities row.
		v.More = plainS("Asks for more than the default: ")
		for i, e := range ex {
			if i > 0 {
				v.More = append(v.More, plain(", "))
			}
			caps, ok := strings.CutPrefix(e, "adds ")
			if !ok {
				v.More = append(v.More, plain(e))
				continue
			}
			v.More = append(v.More, plain("adds "))
			for j, c := range strings.Split(caps, ", ") {
				if j > 0 {
					v.More = append(v.More, plain(", "))
				}
				v.More = append(v.More, mono(c))
			}
		}
		v.More = append(v.More, plain("."))
	}
	return v
}

// addSecurity gives every service's panel its Security.
func addSecurity(tab *configureTab, sum service.AppSummary, hardened bool) {
	for _, svc := range sum.App.Services {
		v := securityViewOf(svc, hardened)
		for i := range tab.Edit.Services {
			if tab.Edit.Services[i].Name == svc.Name {
				tab.Edit.Services[i].Security = v
			}
		}
		for i := range tab.Edit.Panels {
			if tab.Edit.Panels[i].Title == svc.Name {
				tab.Edit.Panels[i].Security = &v
			}
		}
	}
}

// saveHardening answers POST /apps/{id}/hardening: the form's `hardened` is on or off. It calls the service
// method the API's PUT calls and deploys nothing; success goes back to the Services section with a line that
// says what happened. An unknown app is the not-found page.
func (s *server) saveHardening(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	var on bool
	switch r.PostForm.Get("hardened") {
	case "on":
		on = true
	case "off":
	default:
		s.configurePage(w, r, http.StatusUnprocessableEntity, id, configureExtras{Section: sectionServices,
			Notice: plainS("Say whether hardening is on or off.")})
		return
	}
	was, err := s.svc.Hardening(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read the hardening", err)
		return
	}
	if _, err := s.svc.SetHardening(r.Context(), id, on); errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	} else if err != nil {
		s.serverError(w, r, "save the hardening", err)
		return
	}
	saved := "same"
	if was != on {
		saved = map[bool]string{true: "on", false: "off"}[on]
	}
	http.Redirect(w, r, sectionHref(url.PathEscape(id), sectionServices)+"?hardening="+saved+"#hardening", http.StatusSeeOther)
}
