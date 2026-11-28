package ui

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Settings › Notifications › Server load: when a server's CPU or memory is a needs-you item (and so a
// notification). The ranges are the service's (service.PutLoadAlertSettings), which is the one judge:
// the form only reads whole numbers.

// loadAlertInput is one row of the form: the posted name, what it is called and what it says.
type loadAlertInput struct {
	Name, Label, Hint string
	ID, Value, Error  string
}

// loadAlertsData is the form under the channels.
type loadAlertsData struct {
	// Values holds each input's text by name; Errors the message of each refused one.
	Values map[string]string
	Errors map[string]string
	// Saved says the redirect after a save: the notice is drawn.
	Saved bool
	// Inputs are the two rows, ready to draw.
	Inputs []loadAlertInput
}

// loadAlertFields are the two thresholds, in the order they show.
var loadAlertFields = []struct{ Name, Label, Hint string }{
	{"cpuPercent", "CPU", "A server whose CPU stays at or above this for 10 minutes is a problem on the needs-you list, and goes to the channels above. 50 to 99."},
	{"memoryPercent", "Memory", "The same for memory in use, as the operating system counts it: what is left once free, buffer and cache memory are taken out. 50 to 99."},
}

// loadAlertsSection fills in the form: the saved thresholds, or what a refused post typed.
func (s *server) loadAlertsSection(ctx context.Context, form loadAlertsData) (loadAlertsData, error) {
	if form.Values == nil {
		set, err := s.svc.LoadAlertSettings(ctx)
		if err != nil {
			return form, err
		}
		form.Values = map[string]string{"cpuPercent": strconv.Itoa(set.CPUPercent), "memoryPercent": strconv.Itoa(set.MemoryPercent)}
	}
	form.Inputs = nil
	for _, f := range loadAlertFields {
		form.Inputs = append(form.Inputs, loadAlertInput{Name: f.Name, Label: f.Label, Hint: f.Hint, ID: "alerts-" + f.Name,
			Value: form.Values[f.Name], Error: form.Errors[f.Name]})
	}
	return form, nil
}

// saveLoadAlerts answers POST /settings/notifications/alerts. A value that isn't a whole number, or
// that the service refuses, draws the page again at 422 with what was typed and the message at its
// input; a save goes back to the form (303).
func (s *server) saveLoadAlerts(w http.ResponseWriter, r *http.Request, session string) {
	if !s.readForm(w, r) {
		return
	}
	form := loadAlertsData{Values: map[string]string{}, Errors: map[string]string{}}
	nums := map[string]int{}
	for _, f := range loadAlertFields {
		text := strings.TrimSpace(r.PostForm.Get(f.Name))
		form.Values[f.Name] = text
		n, err := strconv.Atoi(text)
		if err != nil {
			form.Errors[f.Name] = "Enter a whole number."
			continue
		}
		nums[f.Name] = n
	}
	if len(form.Errors) == 0 {
		_, err := s.svc.PutLoadAlertSettings(r.Context(), store.LoadAlertSettings{CPUPercent: nums["cpuPercent"], MemoryPercent: nums["memoryPercent"]})
		var fieldErr *app.FieldError
		switch {
		case err == nil:
			http.Redirect(w, r, "/settings/notifications?saved=1#alerts", http.StatusSeeOther)
			return
		case errors.As(err, &fieldErr):
			form.Errors[fieldErr.Field] = capitalize(fieldErr.Message) + "."
		default:
			s.serverError(w, r, "save the server load settings", err)
			return
		}
	}
	s.renderSettings(w, r, entryNotifications, settingsData{Notifications: notificationsData{Load: form}})
}
