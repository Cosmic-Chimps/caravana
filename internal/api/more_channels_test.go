package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Values no answer, log line or store row may hold: the secrets of the Teams, Mattermost, Gotify
// and Pushover channels.
const (
	apiGotifyToken   = "s3cretSentinelGotifyTok"
	apiPushoverToken = "s3cretsentinelpushoverapitok00"
	apiPushoverUser  = "usentinelpushoverkey0000004f2a"
	apiMoreSentinel  = "s3cret-sentinel-more"
)

// Gotify, Pushover, Teams and Mattermost channels through the API: create, list, patch, test and
// the field errors, with the schemas checked and no token, key or URL in any answer, log line or
// store file.
func TestMoreChannelKindsEndpoints(t *testing.T) {
	e := newTestEnv(t, "")
	doc := loadContract(t)
	base := e.URL + "/v1/notifications/channels"
	events := `["problems","deploy_failed"]`
	var seen []string
	record := func(raw []byte) { seen = append(seen, string(raw)) }

	var gotifyPath, gotifyKey, gotifyBody string
	var pushoverPath, pushoverBody string
	var hookPaths []string
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/message"):
			gotifyPath, gotifyKey, gotifyBody = r.URL.Path, r.Header.Get("X-Gotify-Key"), string(raw)
		case r.URL.Path == "/1/messages.json":
			pushoverPath, pushoverBody = r.URL.Path, string(raw)
		default:
			hookPaths = append(hookPaths, r.URL.RequestURI())
		}
		_, _ = io.WriteString(w, `{"status":1}`)
	}))
	t.Cleanup(recv.Close)
	e.Service.SetPushoverAPI(recv.URL)

	// with sets the key/value pairs in extra over pairs, replacing a key that is already there (a
	// duplicate key is not valid for the API).
	with := func(pairs []string, extra ...string) string {
		for i := 0; i < len(extra); i += 2 {
			replaced := false
			for j := 0; j < len(pairs); j += 2 {
				if pairs[j] == extra[i] {
					pairs[j+1], replaced = extra[i+1], true
				}
			}
			if !replaced {
				pairs = append(pairs, extra[i], extra[i+1])
			}
		}
		return jsonBody(pairs...)
	}
	gotify := func(extra ...string) string {
		return with([]string{"kind", quote("gotify"), "name", quote("homelab"), "events", events, "token", quote(apiGotifyToken),
			"gotify", `{"serverUrl":` + quote(recv.URL+"/gotify") + `}`}, extra...)
	}
	pushover := func(extra ...string) string {
		return with([]string{"kind", quote("pushover"), "name", quote("phone"), "events", events, "token", quote(apiPushoverToken),
			"userKey", quote(apiPushoverUser), "pushover", `{}`}, extra...)
	}

	t.Run("422 field errors", func(t *testing.T) {
		for _, tc := range []struct{ name, body, field string }{
			{"no gotify settings", jsonBody("kind", quote("gotify"), "name", quote("x"), "events", events, "token", quote(apiGotifyToken)), "gotify"},
			{"a bad gotify server", jsonBody("kind", quote("gotify"), "name", quote("x"), "events", events, "token", quote(apiGotifyToken), "gotify", `{"serverUrl":"gotify.example.com"}`), "gotify.serverUrl"},
			{"a gotify priority out of range", gotify("gotify", `{"serverUrl":"https://g.example.com","priority":11}`), "gotify.priority"},
			{"no gotify token", jsonBody("kind", quote("gotify"), "name", quote("x"), "events", events, "gotify", `{"serverUrl":"https://g.example.com"}`), "token"},
			{"a url on gotify", gotify("url", quote("https://g.example.com")), "url"},
			{"emergency on pushover", pushover("pushover", `{"priority":2}`), "pushover.priority"},
			{"a short pushover token", pushover("token", quote(apiMoreSentinel)), "token"},
			{"a short pushover user key", pushover("userKey", quote(apiMoreSentinel)), "userKey"},
			{"no pushover user key", jsonBody("kind", quote("pushover"), "name", quote("x"), "events", events, "token", quote(apiPushoverToken), "pushover", `{}`), "userKey"},
			{"a user key on slack", jsonBody("kind", quote("slack"), "name", quote("x"), "events", events, "url", quote("https://hooks.slack.com/services/T0/B0/x"), "userKey", quote(apiPushoverUser)), "userKey"},
			{"teams over http", jsonBody("kind", quote("teams"), "name", quote("x"), "events", events, "url", quote("http://prod.logic.azure.com/workflows/x?sig="+apiMoreSentinel)), "url"},
			{"mattermost without a url", jsonBody("kind", quote("mattermost"), "name", quote("x"), "events", events), "url"},
		} {
			status, _, raw := call(t, http.MethodPost, base, "application/json", tc.body)
			record(raw)
			got := decodeAs[errorBody](t, raw).Error
			if status != http.StatusUnprocessableEntity || got.Code != codeInvalidField || got.Field != tc.field {
				t.Errorf("%s: POST = %d %s, want 422 invalid_field on %q", tc.name, status, raw, tc.field)
			}
			checkSchema(t, doc, raw, "Error")
		}
		if status, _, raw := call(t, http.MethodGet, base, "", ""); strings.TrimSpace(string(raw)) != "[]" {
			t.Errorf("after the refusals GET = %d %s, want none stored", status, raw)
		}
	})

	var gotifyID, pushoverID, teamsID, mmID string
	t.Run("create", func(t *testing.T) {
		status, _, raw := call(t, http.MethodPost, base, "application/json", gotify())
		record(raw)
		if status != http.StatusCreated || strings.Contains(string(raw), apiGotifyToken) {
			t.Fatalf("POST gotify = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "NotificationChannelCreated")
		g := decodeAs[notificationChannelJSON](t, raw)
		if g.Kind != "gotify" || !g.HasToken || g.Gotify == nil || g.Gotify.ServerURL != recv.URL+"/gotify" || g.Gotify.Priority == nil || *g.Gotify.Priority != 8 || g.Address != recv.URL+"/gotify" {
			t.Fatalf("POST gotify answered %+v", g)
		}
		gotifyID = g.ID

		status, _, raw = call(t, http.MethodPost, base, "application/json", pushover())
		record(raw)
		if status != http.StatusCreated || strings.Contains(string(raw), apiPushoverToken) || strings.Contains(string(raw), apiPushoverUser) {
			t.Fatalf("POST pushover = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "NotificationChannelCreated")
		p := decodeAs[notificationChannelJSON](t, raw)
		if p.Kind != "pushover" || !p.HasToken || p.Pushover == nil || *p.Pushover.Priority != 1 || p.Address != "user u…4f2a" {
			t.Fatalf("POST pushover answered %+v", p)
		}
		pushoverID = p.ID

		status, _, raw = call(t, http.MethodPost, base, "application/json", jsonBody("kind", quote("teams"), "name", quote("team"), "events", events,
			"url", quote("https://prod-12.logic.azure.com/workflows/"+apiMoreSentinel+"/invoke?sig="+apiMoreSentinel)))
		record(raw)
		if status != http.StatusCreated || strings.Contains(string(raw), apiMoreSentinel) {
			t.Fatalf("POST teams = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "NotificationChannelCreated")
		teamsID = decodeAs[notificationChannelJSON](t, raw).ID

		status, _, raw = call(t, http.MethodPost, base, "application/json", jsonBody("kind", quote("mattermost"), "name", quote("chat"), "events", events,
			"url", quote(recv.URL+"/hooks/"+apiMoreSentinel)))
		record(raw)
		if status != http.StatusCreated || strings.Contains(string(raw), apiMoreSentinel) {
			t.Fatalf("POST mattermost = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "NotificationChannelCreated")
		mmID = decodeAs[notificationChannelJSON](t, raw).ID
	})

	t.Run("list matches the schema and holds no secret", func(t *testing.T) {
		status, _, raw := call(t, http.MethodGet, base, "", "")
		record(raw)
		if status != http.StatusOK {
			t.Fatalf("GET = %d %s", status, raw)
		}
		var elements []map[string]any
		if err := decodeInto(raw, &elements); err != nil {
			t.Fatal(err)
		}
		if len(elements) != 4 {
			t.Fatalf("GET listed %d channels: %s", len(elements), raw)
		}
		for _, el := range elements {
			if err := doc.Components.Schemas["NotificationChannel"].Value.VisitJSON(el); err != nil {
				t.Errorf("list element %v does not match NotificationChannel: %v", el, err)
			}
		}
	})

	t.Run("test", func(t *testing.T) {
		// Teams needs https, which the fake receiver doesn't speak; its delivery is tested in the service.
		for _, id := range []string{gotifyID, pushoverID, mmID} {
			status, _, raw := call(t, http.MethodPost, base+"/"+id+"/test", "", "")
			record(raw)
			d := decodeAs[deliveryJSON](t, raw)
			if status != http.StatusOK || d.Status != "sent" || d.Error != "" {
				t.Fatalf("test of %s = %d %s", id, status, raw)
			}
			checkSchema(t, doc, raw, "NotificationDelivery")
		}
		if gotifyPath != "/gotify/message" || gotifyKey != apiGotifyToken || !strings.Contains(gotifyBody, `"priority":8`) {
			t.Errorf("Gotify got %s %q %s", gotifyPath, gotifyKey, gotifyBody)
		}
		form, _ := url.ParseQuery(pushoverBody)
		if pushoverPath != "/1/messages.json" || form.Get("token") != apiPushoverToken || form.Get("user") != apiPushoverUser {
			t.Errorf("Pushover got %s %s", pushoverPath, pushoverBody)
		}
		if len(hookPaths) != 1 || hookPaths[0] != "/hooks/"+apiMoreSentinel {
			t.Errorf("the hooks got %v", hookPaths)
		}
	})

	t.Run("patch", func(t *testing.T) {
		status, _, raw := call(t, http.MethodPatch, base+"/"+gotifyID, "application/json", jsonBody("gotify", `{"serverUrl":`+quote(recv.URL)+`,"priority":5}`))
		record(raw)
		g := decodeAs[notificationChannelJSON](t, raw)
		if status != http.StatusOK || g.Name != "homelab" || !g.HasToken || *g.Gotify.Priority != 5 || g.Address != recv.URL {
			t.Fatalf("PATCH gotify = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "NotificationChannel")

		status, _, raw = call(t, http.MethodPatch, base+"/"+pushoverID, "application/json", jsonBody("pushover", `{"priority":-1}`, "userKey", quote("vnewkeynewkeynewkeynewkeyabcd1")))
		record(raw)
		p := decodeAs[notificationChannelJSON](t, raw)
		if status != http.StatusOK || *p.Pushover.Priority != -1 || p.Address != "user v…bcd1" {
			t.Fatalf("PATCH pushover = %d %s", status, raw)
		}
		checkSchema(t, doc, raw, "NotificationChannel")

		for _, tc := range []struct{ id, body, field string }{
			{gotifyID, jsonBody("token", quote("")), "token"},
			{pushoverID, jsonBody("userKey", quote("")), "userKey"},
			{pushoverID, jsonBody("pushover", `{"priority":2}`), "pushover.priority"},
			{gotifyID, jsonBody("pushover", `{}`), "pushover"},
			{teamsID, jsonBody("gotify", `{"serverUrl":"https://g.example.com"}`), "gotify"},
			{mmID, jsonBody("userKey", quote(apiPushoverUser)), "userKey"},
		} {
			status, _, raw = call(t, http.MethodPatch, base+"/"+tc.id, "application/json", tc.body)
			record(raw)
			if status != http.StatusUnprocessableEntity || decodeAs[errorBody](t, raw).Error.Field != tc.field {
				t.Errorf("PATCH %s %s = %d %s, want 422 on %s", tc.id, tc.body, status, raw, tc.field)
			}
		}
	})

	t.Run("delete", func(t *testing.T) {
		for _, id := range []string{gotifyID, pushoverID, teamsID, mmID} {
			if status, _, raw := call(t, http.MethodDelete, base+"/"+id, "", ""); status != http.StatusNoContent {
				t.Errorf("DELETE %s = %d %s", id, status, raw)
			}
			if v := e.Nomad.Variable("caravana/notifications/" + id); len(v) != 0 {
				t.Errorf("the deleted channel's variable is still there: %d items", len(v))
			}
		}
	})

	seen = append(seen, e.Logs.String())
	for i, out := range seen {
		for _, s := range []string{apiGotifyToken, apiPushoverToken, apiPushoverUser, apiMoreSentinel} {
			if strings.Contains(out, s) {
				t.Errorf("output %d (%.80s...) holds %q", i, out, s)
			}
		}
	}
}
