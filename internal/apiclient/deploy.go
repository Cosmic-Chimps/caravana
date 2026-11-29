package apiclient

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// IfMatchHeader is the If-Match header for a revision: one quoted value, as
// getApp's ETag has it (the API refuses an unquoted one).
func IfMatchHeader(revision string) map[string]string {
	return map[string]string{"If-Match": `"` + revision + `"`}
}

// IsAppChanged says whether err is the API's 412: the app changed since the
// revision the call carried.
func IsAppChanged(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusPreconditionFailed && e.Code == "app_changed"
}

// IsNotFound says whether err is the API's 404 for a thing that isn't there (an app that was never
// made), as opposed to a route this Caravana lacks.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == http.StatusNotFound && (e.Code == "not_found" || e.Code == "app_not_found")
}

// Revision takes the answer of getApp and returns the app's revision, the value an If-Match header
// carries.
func Revision(record []byte) (string, error) {
	_, _, _, _, revision, err := splitRecord(record)
	return revision, err
}

// ServiceNames takes the answer of getApp and returns the names of the app's
// services, in order.
func ServiceNames(record []byte) ([]string, error) {
	_, _, _, names, _, err := splitRecord(record)
	return names, err
}

// splitRecord reads the answer of getApp as raw members, so nothing of the
// app is dropped or reinterpreted whatever this binary knows of it.
func splitRecord(record []byte) (def map[string]json.RawMessage, services []json.RawMessage,
	members []map[string]json.RawMessage, names []string, revision string, err error) {
	var rec struct {
		App      json.RawMessage `json:"app"`
		Revision string          `json:"revision"`
	}
	if err := json.Unmarshal(record, &rec); err != nil || len(rec.App) == 0 || rec.Revision == "" {
		return nil, nil, nil, nil, "", BadAnswerf("Caravana's answer for the app had no app or revision")
	}
	if err := json.Unmarshal(rec.App, &def); err != nil {
		return nil, nil, nil, nil, "", BadAnswerf("Caravana's answer for the app was not an app")
	}
	if err := json.Unmarshal(def["services"], &services); err != nil && def["services"] != nil {
		return nil, nil, nil, nil, "", BadAnswerf("Caravana's answer for the app had no list of services")
	}

	names = make([]string, len(services))
	members = make([]map[string]json.RawMessage, len(services))
	for i, s := range services {
		if err := json.Unmarshal(s, &members[i]); err != nil {
			return nil, nil, nil, nil, "", BadAnswerf("Caravana's answer for the app held a service that was not an object")
		}
		if err := json.Unmarshal(members[i]["name"], &names[i]); err != nil {
			return nil, nil, nil, nil, "", BadAnswerf("Caravana's answer for the app held a service with no name")
		}
	}
	return def, services, members, names, rec.Revision, nil
}

// WithImage takes the answer of getApp and returns the app's definition (the
// body deployApp takes) with the image of the named services replaced, and the
// revision that was read. images maps a service's name to its new image; the
// key "" means "the app's only service". Everything else is kept as the API
// sent it.
func WithImage(record []byte, appID string, images map[string]string) (definition []byte, revision string, err error) {
	def, services, members, names, revision, err := splitRecord(record)
	if err != nil {
		return nil, "", err
	}
	if len(images) == 0 {
		return nil, "", InvalidInputf("no image to deploy")
	}
	if _, unnamed := images[""]; unnamed && len(images) > 1 {
		return nil, "", InvalidInputf("an image without a service name can't be combined with others")
	}

	for _, service := range slices.Sorted(maps.Keys(images)) {
		image := images[service]
		idx, err := PickService(appID, service, names)
		if err != nil {
			return nil, "", err
		}
		if members[idx]["image"], err = json.Marshal(image); err != nil {
			return nil, "", err
		}
		if services[idx], err = json.Marshal(members[idx]); err != nil {
			return nil, "", err
		}
	}
	if def["services"], err = json.Marshal(services); err != nil {
		return nil, "", err
	}
	if definition, err = json.Marshal(def); err != nil {
		return nil, "", err
	}
	return definition, revision, nil
}

// PickService says which service to change: the named one, or the only one.
func PickService(appID, service string, names []string) (int, error) {
	list := strings.Join(names, ", ")
	switch {
	case len(names) == 0:
		return 0, InvalidInputf("app %s has no services yet: define it first (in the console's Configure), then deploy", appID)
	case service == "" && len(names) > 1:
		return 0, InvalidInputf("app %s has %d services (%s): say which one with `service`", appID, len(names), list)
	case service == "":
		return 0, nil
	}
	for i, n := range names {
		if n == service {
			return i, nil
		}
	}
	return 0, InvalidInputf("app %s has no service %q; its services are: %s", appID, service, list)
}
