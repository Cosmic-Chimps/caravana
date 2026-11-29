package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The secrets of the Teams, Mattermost, Gotify and Pushover channels: sentinels, so a test can search
// every error and request line for them.
const (
	teamsURL      = "https://prod-12.westeurope.logic.azure.com:443/workflows/sentinelteamsflow/triggers/manual/paths/invoke?sig=SENTINELTEAMSSIG"
	mattermostURL = "https://chat.example.com/hooks/sentinelmattermosthook"
	gotifyToken   = "AsentinelGotifyTok"
	pushoverToken = "asentinelpushovertoken000000000"
	pushoverUser  = "usentinelpushoveruserkey0000000"
)

func bodyOf(t *testing.T, req *http.Request) []byte {
	t.Helper()
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRenderTeamsShape(t *testing.T) {
	req, err := Render(teamsChannel, backupFailed, "ndl_1", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPost || req.URL.String() != teamsURL {
		t.Errorf("request = %s %s", req.Method, req.URL)
	}
	var body struct {
		Type        string `json:"type"`
		Attachments []struct {
			ContentType string  `json:"contentType"`
			ContentURL  *string `json:"contentUrl"`
			Content     struct {
				Type string `json:"type"`
				Body []struct {
					Text   string `json:"text"`
					Weight string `json:"weight"`
				} `json:"body"`
				Actions []struct{ Type, Title, URL string } `json:"actions"`
			} `json:"content"`
		} `json:"attachments"`
	}
	raw := bodyOf(t, req)
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body %s: %v", raw, err)
	}
	a := body.Attachments[0]
	if body.Type != "message" || a.ContentType != "application/vnd.microsoft.card.adaptive" || a.ContentURL != nil || a.Content.Type != "AdaptiveCard" {
		t.Errorf("body = %s", raw)
	}
	if a.Content.Body[0].Text != backupFailed.Title || a.Content.Body[0].Weight != "Bolder" || a.Content.Body[1].Text != withDetail(backupFailed) {
		t.Errorf("card body = %+v", a.Content.Body)
	}
	if len(a.Content.Actions) != 1 || a.Content.Actions[0].URL != backupFailed.URL || a.Content.Actions[0].Title != "Open in Caravana" {
		t.Errorf("actions = %+v", a.Content.Actions)
	}

	// No link: no button.
	req, _ = Render(teamsChannel, resolvedNoLink, "ndl_1", fixedNow)
	if raw := bodyOf(t, req); strings.Contains(string(raw), "actions") {
		t.Errorf("a message without a link has actions: %s", raw)
	}
}

func TestRenderMattermostShape(t *testing.T) {
	req, err := Render(mattermostChannel, backupFailed, "ndl_1", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	if err := json.Unmarshal(bodyOf(t, req), &body); err != nil {
		t.Fatal(err)
	}
	if want := "**" + backupFailed.Title + "**\n" + withDetail(backupFailed) + "\n" + backupFailed.URL; len(body) != 1 || body["text"] != want {
		t.Errorf("body = %v, want text %q", body, want)
	}
}

func TestRenderGotify(t *testing.T) {
	type gotify struct {
		Title    string `json:"title"`
		Message  string `json:"message"`
		Priority int    `json:"priority"`
		Extras   *struct {
			Notification struct {
				Click struct {
					URL string `json:"url"`
				} `json:"click"`
			} `json:"client::notification"`
		} `json:"extras"`
	}
	render := func(ch Channel, ev Event) (*http.Request, gotify) {
		t.Helper()
		req, err := Render(ch, ev, "ndl_1", fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		var g gotify
		if err := json.Unmarshal(bodyOf(t, req), &g); err != nil {
			t.Fatal(err)
		}
		return req, g
	}

	req, g := render(gotifyChannel, backupFailed)
	// The token travels in a header, never in the URL, and a sub-path of the server is kept.
	if req.URL.String() != "https://push.example.com/gotify/message" || req.URL.RawQuery != "" || req.Header.Get("X-Gotify-Key") != gotifyToken {
		t.Errorf("request = %s, key %q", req.URL, req.Header.Get("X-Gotify-Key"))
	}
	if g.Title != backupFailed.Title || g.Message != withDetail(backupFailed) || g.Priority != 8 || g.Extras == nil || g.Extras.Notification.Click.URL != backupFailed.URL {
		t.Errorf("body = %+v", g)
	}
	// A trailing slash on the server's address doesn't double.
	ch := gotifyChannel
	ch.Address = "https://push.example.com/gotify/"
	if req, _ := render(ch, backupFailed); req.URL.Path != "/gotify/message" {
		t.Errorf("path = %q", req.URL.Path)
	}

	// Priority: the bad events and the test use the channel's, the others at most 4.
	for _, tc := range []struct {
		ev       Event
		priority int
		want     int
	}{
		{backupFailed, 10, 10},
		{Event{Type: EventProblemWorsened, Title: "t", Text: "x"}, 10, 10},
		{deployFailed, 6, 6},
		{testMessage, 9, 9},
		{resolvedNoLink, 10, 4},
		{fromCI, 10, 4},
		{newRelease, 10, 4},
		{resolvedNoLink, 2, 2},
		{resolvedNoLink, 0, 0},
	} {
		ch := gotifyChannel
		ch.Priority = tc.priority
		if _, g := render(ch, tc.ev); g.Priority != tc.want {
			t.Errorf("%s with priority %d sent %d, want %d", tc.ev.Type, tc.priority, g.Priority, tc.want)
		}
	}
	// No link: no extras.
	if _, g := render(gotifyChannel, resolvedNoLink); g.Extras != nil {
		t.Errorf("a message without a link has extras: %+v", g.Extras)
	}
	if _, err := Render(Channel{Kind: KindGotify, Address: "https://push.example.com"}, backupFailed, "ndl_1", fixedNow); err == nil {
		t.Error("a gotify channel without a token rendered")
	}
}

func TestRenderPushover(t *testing.T) {
	render := func(ch Channel, ev Event) (*http.Request, url.Values) {
		t.Helper()
		req, err := Render(ch, ev, "ndl_1", fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		if req.Header.Get("Content-Type") != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q", req.Header.Get("Content-Type"))
		}
		form, err := url.ParseQuery(string(bodyOf(t, req)))
		if err != nil {
			t.Fatal(err)
		}
		return req, form
	}

	req, form := render(pushoverChannel, backupFailed)
	// Both keys are in the body, never in the URL.
	if req.URL.String() != "https://api.pushover.net/1/messages.json" || req.Method != http.MethodPost {
		t.Errorf("request = %s %s", req.Method, req.URL)
	}
	if form.Get("token") != pushoverToken || form.Get("user") != pushoverUser || form.Get("title") != backupFailed.Title ||
		form.Get("message") != withDetail(backupFailed) || form.Get("priority") != "1" ||
		form.Get("url") != backupFailed.URL || form.Get("url_title") != "Open in Caravana" {
		t.Errorf("form = %v", form)
	}

	for _, tc := range []struct {
		ev       Event
		priority int
		want     string
	}{
		{backupFailed, 1, "1"},
		{backupFailed, -2, "-2"},
		{deployFailed, 0, "0"},
		{testMessage, 1, "1"},
		{resolvedNoLink, 1, "0"},
		{fromCI, 1, "0"},
		{newRelease, 1, "0"},
		{resolvedNoLink, -1, "-1"},
	} {
		ch := pushoverChannel
		ch.Priority = tc.priority
		if _, form := render(ch, tc.ev); form.Get("priority") != tc.want {
			t.Errorf("%s with priority %d sent %s, want %s", tc.ev.Type, tc.priority, form.Get("priority"), tc.want)
		}
	}

	// Pushover's limits: title 250, message 1024, url 512 (a link too long is left out, not cut).
	long := Event{Type: EventDeployFailed, Title: strings.Repeat("é", 300), Text: strings.Repeat("x", 2000), URL: "https://x.example.com/" + strings.Repeat("a", 600)}
	_, form = render(pushoverChannel, long)
	if n := len([]rune(form.Get("title"))); n != 250 {
		t.Errorf("title has %d characters, want 250", n)
	}
	if n := len([]rune(form.Get("message"))); n != 1024 {
		t.Errorf("message has %d characters, want 1024", n)
	}
	if form.Has("url") || form.Has("url_title") {
		t.Errorf("a link over 512 characters was sent: %v", form)
	}
	if _, form := render(pushoverChannel, resolvedNoLink); form.Has("url") {
		t.Errorf("a message without a link has one: %v", form)
	}

	for name, ch := range map[string]Channel{
		"no token":    {Kind: KindPushover, Address: DefaultPushoverAPI, UserKey: pushoverUser},
		"no user key": {Kind: KindPushover, Address: DefaultPushoverAPI, Secret: pushoverToken},
	} {
		if _, err := Render(ch, backupFailed, "ndl_1", fixedNow); err == nil {
			t.Errorf("%s: Render succeeded", name)
		}
	}
}

// No failure of a receiver may bring a secret back in an error: not the Teams or Mattermost
// address, not Gotify's token, not Pushover's token or user key, whether the answer echoes them
// or the connection fails.
func TestDeliverMoreKindsErrorsHoldNoSecret(t *testing.T) {
	type kind struct {
		name    string
		ch      func(base string) Channel
		secrets []string
	}
	kinds := []kind{
		{"teams", func(base string) Channel {
			return Channel{Kind: KindTeams, Address: base + "/workflows/sentinelteamsflow/invoke?sig=SENTINELTEAMSSIG"}
		}, []string{"sentinelteamsflow", "SENTINELTEAMSSIG"}},
		{"mattermost", func(base string) Channel {
			return Channel{Kind: KindMattermost, Address: base + "/hooks/sentinelmattermosthook"}
		}, []string{"sentinelmattermosthook"}},
		{"gotify", func(base string) Channel { c := gotifyChannel; c.Address = base; return c }, []string{gotifyToken}},
		{"pushover", func(base string) Channel { c := pushoverChannel; c.Address = base; return c }, []string{pushoverToken, pushoverUser}},
	}
	for _, k := range kinds {
		answers := map[string]http.HandlerFunc{
			"echoes the path and query": func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, "not found: "+r.URL.Path+"?"+r.URL.RawQuery+" key "+r.Header.Get("X-Gotify-Key"), 404)
			},
			"echoes the body": func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				http.Error(w, string(b), http.StatusBadRequest)
			},
			"echoes the secrets": func(w http.ResponseWriter, r *http.Request) {
				http.Error(w, `{"errors":["bad `+strings.Join(k.secrets, " and ")+`"]}`, http.StatusUnauthorized)
			},
		}
		for name, handler := range answers {
			t.Run(k.name+" "+name, func(t *testing.T) {
				srv := httptest.NewServer(handler)
				defer srv.Close()
				err := Deliver(context.Background(), srv.Client(), k.ch(srv.URL), backupFailed, "ndl_1", fixedNow)
				if err == nil {
					t.Fatal("Deliver succeeded, want an error")
				}
				for _, s := range k.secrets {
					if strings.Contains(err.Error(), s) {
						t.Errorf("error %q holds %q", err, s)
					}
				}
				if !strings.Contains(err.Error(), strings.TrimPrefix(srv.URL, "http://")) {
					t.Errorf("error %q does not name the host", err)
				}
			})
		}
		t.Run(k.name+" closed port", func(t *testing.T) {
			srv := httptest.NewServer(http.NotFoundHandler())
			ch := k.ch(srv.URL)
			srv.Close()
			err := Deliver(context.Background(), nil, ch, backupFailed, "ndl_1", fixedNow)
			if err == nil {
				t.Fatal("Deliver to a closed port succeeded")
			}
			for _, s := range k.secrets {
				if strings.Contains(err.Error(), s) {
					t.Errorf("error %q holds %q", err, s)
				}
			}
		})
	}
}

func TestDeliverMoreKinds(t *testing.T) {
	var got struct {
		path, key, ctype, body string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.path, got.key, got.ctype, got.body = r.URL.Path, r.Header.Get("X-Gotify-Key"), r.Header.Get("Content-Type"), string(b)
		io.WriteString(w, `{"status":1}`)
	}))
	defer srv.Close()

	ch := gotifyChannel
	ch.Address = srv.URL + "/gotify"
	if err := Deliver(context.Background(), srv.Client(), ch, testMessage, "ndl_1", fixedNow); err != nil {
		t.Fatalf("Deliver gotify: %v", err)
	}
	if got.path != "/gotify/message" || got.key != gotifyToken || !strings.Contains(got.body, "Test message from Caravana") {
		t.Errorf("gotify receiver got %+v", got)
	}

	ch = pushoverChannel
	ch.Address = srv.URL
	if err := Deliver(context.Background(), srv.Client(), ch, testMessage, "ndl_1", fixedNow); err != nil {
		t.Fatalf("Deliver pushover: %v", err)
	}
	if got.path != "/1/messages.json" || got.ctype != "application/x-www-form-urlencoded" || !strings.Contains(got.body, "token="+pushoverToken) {
		t.Errorf("pushover receiver got %+v", got)
	}
}
