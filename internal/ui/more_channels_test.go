package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// Values no page, redirect or log line may hold: the secrets of the Teams, Mattermost, Gotify and
// Pushover channels.
const (
	uiGotifyToken   = "s3cretSentinelGotifyTok"
	uiPushoverToken = "s3cretsentinelpushoverapitok00"
	uiPushoverUser  = "usentinelpushoverkey0000004f2a"
	uiMoreSentinel  = "s3cret-sentinel-more"
)

// Teams, Mattermost, Gotify and Pushover channels through the console's forms: the add form draws
// each kind's inputs, reads the chosen kind's, keeps no secret in a page, and each row edits,
// tests and removes like the others.
func TestSettingsMoreChannelKinds(t *testing.T) {
	e := newConsoleEnv(t)
	secrets := []string{uiGotifyToken, uiPushoverToken, uiPushoverUser, uiMoreSentinel}

	var mu sync.Mutex
	var reqs []string // "path|header key|body"
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		reqs = append(reqs, r.URL.RequestURI()+"|"+r.Header.Get("X-Gotify-Key")+"|"+string(raw))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"status":1}`)
	}))
	t.Cleanup(recv.Close)
	e.Svc.SetPushoverAPI(recv.URL)
	last := func() string {
		mu.Lock()
		defer mu.Unlock()
		if len(reqs) == 0 {
			return ""
		}
		return reqs[len(reqs)-1]
	}

	_, page := e.get(t, "/settings/notifications")
	for _, want := range []string{">Microsoft Teams</option>", ">Mattermost</option>", ">Gotify</option>", ">Pushover</option>", "cv-nf-gotify", "cv-nf-pushover",
		`name="gotifyUrl"`, `name="gotifyToken"`, `name="gotifyPriority"`, `name="userKey"`, `name="pushoverToken"`, `name="pushoverPriority"`,
		"8 high (default)", "\u22122 silent", "1 high (default)", "cv-nf-hint-teams", "The URL of a Workflows flow that posts to a channel when a webhook request is received.",
		"Resolved problems and successful deploys go at 4 or lower.", "Priority 1 ignores the phone"} {
		if !strings.Contains(page, want) {
			t.Errorf("the add form lacks %s", want)
		}
	}
	for _, name := range []string{"gotifyToken", "userKey", "pushoverToken"} {
		if !regexp.MustCompile(`<input[^>]*type="password"[^>]*name="` + name + `"[^>]*>`).MatchString(page) {
			t.Errorf("the %s input isn't a password input", name)
		}
	}
	// The stylesheet hides the rows of the other kinds when one is selected.
	raw, err := os.ReadFile("static/app.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	for _, want := range []string{"option[value=teams]:checked", "option[value=mattermost]:checked", "option[value=gotify]:checked", "option[value=pushover]:checked"} {
		if !strings.Contains(css, want) {
			t.Errorf("the stylesheet lacks %s", want)
		}
	}
	add, _ := notifyForms(page)

	t.Run("refused forms keep what was typed, minus every secret", func(t *testing.T) {
		for _, tc := range []struct {
			name, errID, errText string
			values               url.Values
		}{
			{"a Gotify server that isn't a URL", "notify-add-gotifyUrl-error", "The server address must be an absolute http or https URL",
				url.Values{"kind": {"gotify"}, "gotifyUrl": {"gotify.example.com"}, "gotifyToken": {uiGotifyToken}}},
			{"a Gotify priority too high", "notify-add-gotifyPriority-error", "The priority must be between 0 and 10",
				url.Values{"kind": {"gotify"}, "gotifyUrl": {recv.URL}, "gotifyPriority": {"11"}, "gotifyToken": {uiGotifyToken}}},
			{"no Gotify token", "notify-add-gotifyToken-error", "The application token must be",
				url.Values{"kind": {"gotify"}, "gotifyUrl": {recv.URL}}},
			{"a short Pushover token", "notify-add-pushoverToken-error", "The API token must be",
				url.Values{"kind": {"pushover"}, "pushoverToken": {uiMoreSentinel}, "userKey": {uiPushoverUser}}},
			{"a short Pushover user key", "notify-add-userKey-error", "The user key must be",
				url.Values{"kind": {"pushover"}, "pushoverToken": {uiPushoverToken}, "userKey": {uiMoreSentinel}}},
			{"Pushover emergency", "notify-add-pushoverPriority-error", "The priority can't be 2",
				url.Values{"kind": {"pushover"}, "pushoverToken": {uiPushoverToken}, "userKey": {uiPushoverUser}, "pushoverPriority": {"2"}}},
			{"a Teams URL over http", "notify-add-url-error", "The URL must be an https URL",
				url.Values{"kind": {"teams"}, "url": {"http://prod.logic.azure.com/workflows/x?sig=" + uiMoreSentinel}}},
		} {
			v := url.Values{"name": {"more"}, "events": {"problems"}}
			for k, val := range tc.values {
				v[k] = val
			}
			before := len(e.channelIDs(t))
			resp, body := e.submit(t, add, v)
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, `id="`+tc.errID+`"`) || !strings.Contains(text(body), tc.errText) {
				t.Errorf("%s: POST = %d, want the page with %q at %s:\n%s", tc.name, resp.StatusCode, tc.errText, tc.errID, text(body))
			}
			noSecret(t, tc.name, secrets, body)
			if len(e.channelIDs(t)) != before {
				t.Errorf("%s: a refused form stored a channel", tc.name)
			}
		}
	})

	var gotifyID, pushoverID, teamsID, mmID string
	t.Run("add one of each", func(t *testing.T) {
		for _, values := range []url.Values{
			{"kind": {"gotify"}, "name": {"homelab"}, "gotifyUrl": {recv.URL + "/gotify"}, "gotifyToken": {uiGotifyToken}, "gotifyPriority": {""}, "url": {"https://stale.example.com"}},
			{"kind": {"pushover"}, "name": {"phone"}, "pushoverToken": {uiPushoverToken}, "userKey": {uiPushoverUser}, "pushoverPriority": {"0"}, "token": {"stale"}},
			{"kind": {"teams"}, "name": {"team"}, "url": {"https://prod-12.logic.azure.com/workflows/" + uiMoreSentinel + "/invoke?sig=" + uiMoreSentinel}, "gotifyToken": {"stale"}},
			{"kind": {"mattermost"}, "name": {"chat"}, "url": {recv.URL + "/hooks/" + uiMoreSentinel}},
		} {
			values["events"] = []string{"problems", "deploy_failed"}
			resp, body := e.submit(t, add, values)
			if resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("POST %s = %d:\n%s", values.Get("kind"), resp.StatusCode, text(body))
			}
			noSecret(t, "add "+values.Get("kind"), secrets, body, e.Logs.String())
		}
		ids := e.channelIDs(t)
		if len(ids) != 4 {
			t.Fatalf("channels = %v", ids)
		}
		gotifyID, pushoverID, teamsID, mmID = ids[0], ids[1], ids[2], ids[3]
		if items := e.notifySecretItems(gotifyID); len(items) != 1 || items["token"] != uiGotifyToken {
			t.Errorf("gotify secret items = %v, want only the token", items)
		}
		if items := e.notifySecretItems(pushoverID); len(items) != 2 || items["token"] != uiPushoverToken || items["user_key"] != uiPushoverUser {
			t.Errorf("pushover secret items = %v, want the token and the user key", items)
		}
		if items := e.notifySecretItems(teamsID); len(items) != 1 || !strings.Contains(items["url"], uiMoreSentinel) {
			t.Errorf("teams secret items = %v, want only the url", items)
		}
		_, page := e.get(t, "/settings/notifications")
		got := text(page)
		host := strings.TrimPrefix(recv.URL, "http://")
		for _, want := range []string{"Gotify", "Pushover", "Microsoft Teams", "Mattermost", recv.URL + "/gotify", "user u…4f2a",
			"prod-12.logic.azure.com/••••", host + "/hooks/s…/••••"} {
			if !strings.Contains(got, want) {
				t.Errorf("the page lacks %q:\n%s", want, got)
			}
		}
		noSecret(t, "the list", secrets, page, e.Logs.String())
	})

	t.Run("send a test to Gotify, Pushover and Mattermost", func(t *testing.T) {
		_, page := e.get(t, "/settings/notifications")
		for id, want := range map[string]string{
			gotifyID:   "/gotify/message|" + uiGotifyToken + "|",
			pushoverID: "/1/messages.json||",
			mmID:       "/hooks/" + uiMoreSentinel + "||",
		} {
			resp, body := e.submit(t, formWith(t, page, "/settings/notifications/"+id+"/test"), nil)
			if resp.StatusCode != http.StatusSeeOther {
				t.Fatalf("POST test = %d:\n%s", resp.StatusCode, text(body))
			}
			if got := last(); !strings.HasPrefix(got, want) || !strings.Contains(strings.ReplaceAll(got, "+", " "), "Test message from Caravana") {
				t.Errorf("the receiver got %q, want %q...", got, want)
			}
		}
		if got := last(); strings.Contains(got, "stale") {
			t.Errorf("a stale input reached a channel: %q", got)
		}
		if mu.Lock(); !strings.Contains(strings.Join(reqs, "\n"), "priority=0") {
			t.Error("Pushover didn't get the chosen priority 0")
		}
		mu.Unlock()
	})

	t.Run("edit Gotify: the settings show, an empty token keeps it", func(t *testing.T) {
		_, page := e.get(t, "/settings/notifications")
		f := notifyEditForm(t, page, gotifyID)
		if f.Values.Get("gotifyUrl") != recv.URL+"/gotify" {
			t.Errorf("edit form gotifyUrl %q", f.Values.Get("gotifyUrl"))
		}
		if v, has := f.Values["gotifyToken"]; !has || v[0] != "" {
			t.Errorf("the token field is %v, want present and empty", v)
		}
		if !strings.Contains(text(page), "A token is set: leave it empty to keep it.") {
			t.Error("the Gotify edit form lacks the token hint")
		}
		resp, body := e.submit(t, f, url.Values{"gotifyPriority": {"3"}, "events": {"problems"}})
		if resp.StatusCode != http.StatusSeeOther || e.notifySecretItems(gotifyID)["token"] != uiGotifyToken {
			t.Fatalf("edit = %d, token kept %v:\n%s", resp.StatusCode, e.notifySecretItems(gotifyID)["token"] == uiGotifyToken, text(body))
		}
		chans, _ := e.Svc.NotificationChannels(t.Context())
		if *chans[0].Gotify.Priority != 3 {
			t.Errorf("the edit stored priority %d", *chans[0].Gotify.Priority)
		}
		_, page = e.get(t, "/settings/notifications")
		if !strings.Contains(page, `<option value="3" selected>`) {
			t.Error("the edit form doesn't select the saved Gotify priority")
		}
		resp, body = e.submit(t, notifyEditForm(t, page, gotifyID), url.Values{"gotifyUrl": {"nope"}, "gotifyToken": {uiMoreSentinel}, "events": {"problems"}})
		if resp.StatusCode != http.StatusOK || !regexp.MustCompile(`id="notify-edit-\d+-gotifyUrl-error"`).MatchString(body) {
			t.Errorf("a refused edit = %d, want the error under the server:\n%s", resp.StatusCode, text(body))
		}
		noSecret(t, "edit gotify", secrets, body, page, e.Logs.String())
	})

	t.Run("edit Pushover: empty keys keep both, a new user key replaces it", func(t *testing.T) {
		_, page := e.get(t, "/settings/notifications")
		f := notifyEditForm(t, page, pushoverID)
		if !strings.Contains(page, `<option value="0" selected>`) {
			t.Error("the edit form doesn't select the saved Pushover priority")
		}
		for _, k := range []string{"userKey", "pushoverToken"} {
			if v, has := f.Values[k]; !has || v[0] != "" {
				t.Errorf("the %s field is %v, want present and empty", k, v)
			}
		}
		resp, body := e.submit(t, f, url.Values{"pushoverPriority": {"-1"}, "events": {"problems"}})
		items := e.notifySecretItems(pushoverID)
		if resp.StatusCode != http.StatusSeeOther || items["token"] != uiPushoverToken || items["user_key"] != uiPushoverUser {
			t.Fatalf("edit = %d, items %v:\n%s", resp.StatusCode, items, text(body))
		}
		_, page = e.get(t, "/settings/notifications")
		resp, _ = e.submit(t, notifyEditForm(t, page, pushoverID), url.Values{"userKey": {"vnewkeynewkeynewkeynewkeyabcd1"}, "events": {"problems"}})
		if resp.StatusCode != http.StatusSeeOther || e.notifySecretItems(pushoverID)["user_key"] != "vnewkeynewkeynewkeynewkeyabcd1" {
			t.Errorf("a new user key = %d, items %v", resp.StatusCode, e.notifySecretItems(pushoverID))
		}
		_, page = e.get(t, "/settings/notifications")
		if !strings.Contains(text(page), "user v…bcd1") {
			t.Error("the list doesn't show the new user key's end")
		}
		resp, body = e.submit(t, notifyEditForm(t, page, pushoverID), url.Values{"pushoverPriority": {"2"}, "events": {"problems"}})
		if resp.StatusCode != http.StatusOK || !regexp.MustCompile(`id="notify-edit-\d+-pushoverPriority-error"`).MatchString(body) {
			t.Errorf("emergency = %d, want the error under the priority:\n%s", resp.StatusCode, text(body))
		}
		noSecret(t, "edit pushover", append(secrets, "vnewkeynewkeynewkeynewkeyabcd1"), body, page, e.Logs.String())
	})

	t.Run("edit Teams: the URL field starts empty and an empty one keeps the secret", func(t *testing.T) {
		_, page := e.get(t, "/settings/notifications")
		f := notifyEditForm(t, page, teamsID)
		if f.Values.Get("url") != "" {
			t.Errorf("the Teams URL field holds %q, want it empty", f.Values.Get("url"))
		}
		if !strings.Contains(text(page), "A URL is set: leave it empty to keep it.") {
			t.Error("the Teams edit form lacks the keep hint")
		}
		resp, body := e.submit(t, f, url.Values{"name": {"team renamed"}, "events": {"problems"}})
		if resp.StatusCode != http.StatusSeeOther || !strings.Contains(e.notifySecretItems(teamsID)["url"], uiMoreSentinel) {
			t.Errorf("edit = %d, items %v:\n%s", resp.StatusCode, e.notifySecretItems(teamsID), text(body))
		}
	})

	t.Run("no secret is on the page or in the log; remove all", func(t *testing.T) {
		_, page := e.get(t, "/settings/notifications")
		noSecret(t, "the final page", secrets, page, e.Logs.String())
		for _, id := range []string{gotifyID, pushoverID, teamsID, mmID} {
			_, page := e.get(t, "/settings/notifications")
			resp, _ := e.submit(t, formWith(t, page, "/settings/notifications/"+id+"/remove"), nil)
			if resp.StatusCode != http.StatusSeeOther || len(e.notifySecretItems(id)) != 0 {
				t.Errorf("remove %s = %d, items %v", id, resp.StatusCode, e.notifySecretItems(id))
			}
		}
	})
}
