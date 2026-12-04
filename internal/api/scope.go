package api

import (
	"bytes"
	"encoding/json/v2"
	"io"
	"net/http"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
)

// Deploy tokens (feature 020, widened by 068). An API token may carry a scope: a project, and
// optionally one environment and one app name in it. With such a token only the operations in
// scopeRules answer, and only for places the scope covers; everything else is 403 token_scope,
// before any handler runs. The rule is default-deny: a route that has no entry in scopeRules is out
// of reach of a scoped token, so a new route is safe until someone decides otherwise (and
// TestScopedTokenWalksEveryRoute makes them decide in the test too).

// scopeFinder says which app a request is about, for a route a deploy token may use on the apps of
// its scope: the app's place (project, environment and name). ok is false when the request doesn't
// say (a bad ID, a body that isn't JSON), which counts as out of scope.
type scopeFinder func(r *http.Request) (place app.Place, ok bool)

// scopeRule decides whether a deploy token for sc may make this request. A rule reads only what the
// request itself says (its path, query and body), never the stored state: the answer is the same
// whether or not the thing exists.
type scopeRule func(r *http.Request, sc service.TokenScope) bool

// inScope is the rule of most routes: the request names, through find, an app the scope covers.
func inScope(find scopeFinder) scopeRule {
	return func(r *http.Request, sc service.TokenScope) bool {
		place, ok := find(r)
		return ok && sc.Covers(place)
	}
}

// scopeRules is the allowlist, keyed by "METHOD pattern" as routes() writes them. It is the table
// of specs/020-deploy-from-ci/contracts/api.md, with the three calls of previews
// (specs/049-previews/contracts/api.md) and the two listings of feature 068: a deploy token may open
// and close a preview of its own project when its scope has no environment, and delete an app of its
// scope only inside one.
var scopeRules = map[string]scopeRule{
	// The app named by {id}.
	"GET /v1/apps/{id}":                            inScope(pathID),
	"GET /v1/apps/{id}/compose":                    inScope(pathID),
	"GET /v1/apps/{id}/deployments":                inScope(pathID),
	"GET /v1/apps/{id}/deployments/{deploymentId}": inScope(pathID),
	"POST /v1/apps/{id}/deployments":               inScope(pathID),
	"POST /v1/apps/{id}/compose":                   inScope(pathID),
	"POST /v1/apps/{id}/secrets/refresh":           inScope(pathID),
	"POST /v1/apps/{id}/image-updates":             inScope(pathID), // feature 066: an images-only deploy
	"PUT /v1/apps/{id}/site":                       inScope(pathID), // feature 064: reads only the path, the body is the file
	// Promotion: the app named by {id} and the environment of the body's "to" are both in scope, so a
	// token for staging can't promote into production.
	"POST /v1/apps/{id}/promote/preview": promotion,
	"POST /v1/apps/{id}/promote":         promotion,
	// createApp: the app named by the body's id.
	"POST /v1/apps": inScope(bodyID),
	// The place calls: the project and environment in the path, the app by name.
	"POST /v1/projects/{project}/environments/{environment}/apps":       inScope(pathPlaceBodyName),
	"GET /v1/projects/{project}/environments/{environment}/apps/{name}": inScope(pathPlaceName),
	// The listings (feature 068): the request names the project (and the environment when the scope
	// has one), so a token never gets an empty answer for a place it can't see. The apps that come
	// back are filtered to the scope by the service.
	"GET /v1/apps": func(r *http.Request, sc service.TokenScope) bool {
		q := r.URL.Query()
		return q.Get("project") == sc.Project && (sc.Environment == "" || q.Get("environment") == "" || q.Get("environment") == sc.Environment)
	},
	"GET /v1/projects/{project}/environments/{environment}/apps": func(r *http.Request, sc service.TokenScope) bool {
		// Any app name: the listing is about the environment, and the service keeps the apps in scope.
		return sc.Covers(app.Place{Project: r.PathValue("project"), Environment: r.PathValue("environment"), Name: sc.App})
	},
	// Previews (feature 049). Opening one: the scope has no environment, the project is the token's
	// and the body's name is a preview name (pr-<n>), nothing else.
	"POST /v1/projects/{project}/environments": func(r *http.Request, sc service.TokenScope) bool {
		var in struct {
			Name string `json:"name"`
		}
		return sc.Environment == "" && r.PathValue("project") == sc.Project && peekBody(r, &in) && app.IsPreviewEnvironment(in.Name)
	},
	// Closing one's environment: the scope has no environment, the project is the token's and the
	// environment is a preview. Emptiness is the handler's (409 not_empty).
	"DELETE /v1/projects/{project}/environments/{environment}": func(r *http.Request, sc service.TokenScope) bool {
		return sc.Environment == "" && r.PathValue("project") == sc.Project && app.IsPreviewEnvironment(r.PathValue("environment"))
	},
	// Deleting an app of its scope, only in a preview: in staging or production it is the owner's to
	// delete.
	"DELETE /v1/apps/{id}": func(r *http.Request, sc service.TokenScope) bool {
		place, ok := pathID(r)
		return ok && sc.Covers(place) && app.IsPreviewEnvironment(place.Environment)
	},
}

// promotion is the rule of the two promote routes: the source app's project and name, in the
// environment the body promotes to, are in scope. The source's own environment is not asked: a
// token for production may promote staging's app into production, and one for staging may promote
// nothing into production. A body that isn't JSON says nothing, so it is out of scope.
func promotion(r *http.Request, sc service.TokenScope) bool {
	source, ok := pathID(r)
	var in struct {
		To string `json:"to"`
	}
	if !ok || !peekBody(r, &in) {
		return false
	}
	source.Environment = in.To
	return sc.Covers(source)
}

// pathID reads the app from the {id} of the path.
func pathID(r *http.Request) (app.Place, bool) {
	return placeOfID(r.PathValue("id"))
}

// bodyID reads the app from the "id" of the JSON body.
func bodyID(r *http.Request) (app.Place, bool) {
	var in struct {
		ID string `json:"id"`
	}
	if !peekBody(r, &in) {
		return app.Place{}, false
	}
	return placeOfID(in.ID)
}

// pathPlaceBodyName reads the project and environment from the path and the app's name from the
// "appName" of the JSON body.
func pathPlaceBodyName(r *http.Request) (app.Place, bool) {
	var in struct {
		AppName string `json:"appName"`
	}
	if !peekBody(r, &in) {
		return app.Place{}, false
	}
	return app.Place{Project: r.PathValue("project"), Environment: r.PathValue("environment"), Name: in.AppName}, true
}

// pathPlaceName reads the project, the environment and the app's name from the path.
func pathPlaceName(r *http.Request) (app.Place, bool) {
	return app.Place{Project: r.PathValue("project"), Environment: r.PathValue("environment"), Name: r.PathValue("name")}, true
}

// placeOfID is the place an app ID spells (app.PlaceOf).
func placeOfID(id string) (app.Place, bool) {
	p, err := app.PlaceOf(id)
	return p, err == nil
}

// peekBody reads the JSON body into v, which names only the fields of
// interest, and puts the body back for the handler. It decodes with the same
// library as decodeJSON, which is case-sensitive and refuses duplicate names,
// so the handler reads the same value. A body that is too large, or isn't JSON
// for v, reports false: whatever the request is, it is not shown to be in scope.
func peekBody(r *http.Request, v any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyBytes+1))
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil || len(body) > maxBodyBytes {
		return false
	}
	return json.Unmarshal(body, v) == nil
}

// scopeAllows is the check of a deploy token against a route: nil when the
// route is in scopeRules and its rule accepts the request for the scope, else
// the 403.
func scopeAllows(r *http.Request, rt route, sc service.TokenScope) error {
	if rule, listed := scopeRules[rt.method+" "+rt.path]; listed && rule(r, sc) {
		return nil
	}
	return &Error{Status: http.StatusForbidden, Code: codeTokenScope, Message: sc.Describe()}
}
