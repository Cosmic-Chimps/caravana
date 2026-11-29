package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
	"github.com/cosmic-chimps/caravana/internal/store/storetest"
)

// Values no answer, page, log, row or file may hold: the secrets of the Teams, Mattermost, Gotify
// and Pushover channels.
const (
	gotifyAppToken   = "s3cretSentinelGotifyTok"
	pushoverAPIToken = "s3cretsentinelpushoverapitok00"
	moreSentinel     = "s3cret-sentinel-more"
)

// pushUserKey is a Pushover user key: 30 letters and digits.
const pushUserKey = "usentinelpushoverkey0000004f2a"

func gotifyInput(serverURL string) NotificationChannelInput {
	return NotificationChannelInput{Kind: notify.KindGotify, Name: "homelab", Events: []string{EventProblems, EventDeployFailed},
		Token: gotifyAppToken, Gotify: &GotifySettings{ServerURL: serverURL}}
}

func pushoverInput() NotificationChannelInput {
	return NotificationChannelInput{Kind: notify.KindPushover, Name: "phone", Events: []string{EventProblems, EventDeployFailed},
		Token: pushoverAPIToken, UserKey: pushUserKey, Pushover: &PushoverSettings{}}
}

func TestCreateGotifyAndPushoverValidation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	prio := func(n int) *int { return &n }

	type tc struct {
		name  string
		in    func() NotificationChannelInput
		mod   func(in *NotificationChannelInput)
		field string
	}
	gotify := func() NotificationChannelInput { return gotifyInput("https://push.example.com/gotify") }
	pushover := pushoverInput
	tests := []tc{
		{"gotify valid", gotify, func(in *NotificationChannelInput) {}, ""},
		{"gotify over http", gotify, func(in *NotificationChannelInput) { in.Gotify.ServerURL = "http://10.0.0.5:8080" }, ""},
		{"gotify priority 0", gotify, func(in *NotificationChannelInput) { in.Gotify.Priority = prio(0) }, ""},
		{"gotify priority 10", gotify, func(in *NotificationChannelInput) { in.Gotify.Priority = prio(10) }, ""},
		{"gotify no settings", gotify, func(in *NotificationChannelInput) { in.Gotify = nil }, "gotify"},
		{"gotify no server", gotify, func(in *NotificationChannelInput) { in.Gotify.ServerURL = "" }, "gotify.serverUrl"},
		{"gotify server not a URL", gotify, func(in *NotificationChannelInput) { in.Gotify.ServerURL = "push.example.com" }, "gotify.serverUrl"},
		{"gotify server with a password", gotify, func(in *NotificationChannelInput) { in.Gotify.ServerURL = "https://u:p@push.example.com" }, "gotify.serverUrl"},
		{"gotify server with a query", gotify, func(in *NotificationChannelInput) { in.Gotify.ServerURL = "https://push.example.com/?token=x" }, "gotify.serverUrl"},
		{"gotify priority 11", gotify, func(in *NotificationChannelInput) { in.Gotify.Priority = prio(11) }, "gotify.priority"},
		{"gotify priority -1", gotify, func(in *NotificationChannelInput) { in.Gotify.Priority = prio(-1) }, "gotify.priority"},
		{"gotify no token", gotify, func(in *NotificationChannelInput) { in.Token = "" }, "token"},
		{"gotify token with a space", gotify, func(in *NotificationChannelInput) { in.Token = "a b" }, "token"},
		{"gotify a url", gotify, func(in *NotificationChannelInput) { in.URL = "https://push.example.com" }, "url"},
		{"gotify a user key", gotify, func(in *NotificationChannelInput) { in.UserKey = pushUserKey }, "userKey"},
		{"gotify pushover settings", gotify, func(in *NotificationChannelInput) { in.Pushover = &PushoverSettings{} }, "pushover"},
		{"pushover valid", pushover, func(in *NotificationChannelInput) {}, ""},
		{"pushover priority -2", pushover, func(in *NotificationChannelInput) { in.Pushover.Priority = prio(-2) }, ""},
		{"pushover no settings", pushover, func(in *NotificationChannelInput) { in.Pushover = nil }, "pushover"},
		{"pushover emergency", pushover, func(in *NotificationChannelInput) { in.Pushover.Priority = prio(2) }, "pushover.priority"},
		{"pushover priority -3", pushover, func(in *NotificationChannelInput) { in.Pushover.Priority = prio(-3) }, "pushover.priority"},
		{"pushover priority 3", pushover, func(in *NotificationChannelInput) { in.Pushover.Priority = prio(3) }, "pushover.priority"},
		{"pushover no token", pushover, func(in *NotificationChannelInput) { in.Token = "" }, "token"},
		{"pushover a short token", pushover, func(in *NotificationChannelInput) { in.Token = moreSentinel }, "token"},
		{"pushover a token with a dash", pushover, func(in *NotificationChannelInput) { in.Token = "a" + strings.Repeat("-", 29) }, "token"},
		{"pushover no user key", pushover, func(in *NotificationChannelInput) { in.UserKey = "" }, "userKey"},
		{"pushover a short user key", pushover, func(in *NotificationChannelInput) { in.UserKey = moreSentinel }, "userKey"},
		{"pushover a url", pushover, func(in *NotificationChannelInput) { in.URL = "https://api.pushover.net" }, "url"},
		{"pushover a password", pushover, func(in *NotificationChannelInput) { in.Password = "x" }, "password"},
		{"pushover gotify settings", pushover, func(in *NotificationChannelInput) { in.Gotify = &GotifySettings{} }, "gotify"},
		{"teams over http", func() NotificationChannelInput {
			return channelInput(notify.KindTeams, "http://prod.logic.azure.com/workflows/x?sig=y")
		}, func(in *NotificationChannelInput) {}, "url"},
		{"teams over https", func() NotificationChannelInput {
			return channelInput(notify.KindTeams, "https://prod.logic.azure.com/workflows/x?sig=y")
		}, func(in *NotificationChannelInput) {}, ""},
		{"teams a token", func() NotificationChannelInput {
			return channelInput(notify.KindTeams, "https://prod.logic.azure.com/workflows/x?sig=y")
		}, func(in *NotificationChannelInput) { in.Token = "x" }, "token"},
		{"mattermost over http", func() NotificationChannelInput {
			return channelInput(notify.KindMattermost, "http://chat.example.com/hooks/abc123")
		}, func(in *NotificationChannelInput) {}, ""},
		{"mattermost no url", func() NotificationChannelInput { return channelInput(notify.KindMattermost, "") }, func(in *NotificationChannelInput) {}, "url"},
		{"slack a user key", func() NotificationChannelInput {
			return channelInput(notify.KindSlack, "https://hooks.slack.com/services/T0/B0/x")
		}, func(in *NotificationChannelInput) { in.UserKey = pushUserKey }, "userKey"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := tc.in()
			tc.mod(&in)
			created, err := e.svc.CreateNotificationChannel(ctx, in)
			if tc.field != "" {
				if fieldOf(err) != tc.field {
					t.Fatalf("CreateNotificationChannel() = %v, want a field error on %q", err, tc.field)
				}
				for _, s := range []string{gotifyAppToken, pushoverAPIToken, pushUserKey, moreSentinel, "SENTINEL", "?sig=y"} {
					if strings.Contains(err.Error(), s) {
						t.Errorf("error %q holds %q", err, s)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateNotificationChannel() = %v", err)
			}
			// What is stored and shown has no secret.
			if created.Kind == notify.KindGotify && (created.Gotify == nil || created.Gotify.Priority == nil || !created.HasToken) {
				t.Errorf("created gotify = %+v, want settings with the priority made explicit and a token", created)
			}
		})
	}
}

// A Gotify channel: the address is shown whole, the priority defaults to 8, the token goes in the
// header, a sub-path of the server is kept, and an edit keeps the token.
func TestGotifyChannelLifecycle(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	e.svc.SetPublicURL("https://caravana.example.com")
	var got struct{ path, key, body, query string }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got.path, got.key, got.body, got.query = r.URL.Path, r.Header.Get("X-Gotify-Key"), string(b), r.URL.RawQuery
		io.WriteString(w, `{"id":1}`)
	}))
	defer srv.Close()

	ch, err := e.svc.CreateNotificationChannel(ctx, gotifyInput(srv.URL+"/gotify/"))
	if err != nil {
		t.Fatal(err)
	}
	if ch.Address != srv.URL+"/gotify" || !ch.HasToken || ch.Gotify == nil || *ch.Gotify.Priority != 8 {
		t.Fatalf("created = %+v (address %q), want the server whole without the trailing slash, priority 8 and a token", ch, ch.Address)
	}
	if items := e.secretItems(t, ch.ID); len(items) != 1 || items[secretToken] != gotifyAppToken {
		t.Errorf("secret items = %v, want only the token", items)
	}
	list, _ := e.svc.NotificationChannels(ctx)
	if len(list) != 1 || list[0].Address != srv.URL+"/gotify" || list[0].Gotify == nil || !list[0].HasToken {
		t.Fatalf("list = %+v; want the address kept whole", list)
	}

	d, err := e.svc.TestNotificationChannel(ctx, ch.ID)
	if err != nil || d.Status != store.DeliverySent {
		t.Fatalf("TestNotificationChannel() = %+v, %v", d, err)
	}
	if got.path != "/gotify/message" || got.key != gotifyAppToken || got.query != "" ||
		!strings.Contains(got.body, `"priority":8`) || !strings.Contains(got.body, "Test message from Caravana") ||
		!strings.Contains(got.body, "https://caravana.example.com/settings/notifications") {
		t.Errorf("Gotify got %+v", got)
	}

	// The settings are replaced whole; the token stays unless a new one is named.
	prio := 3
	up, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{Gotify: &GotifySettings{ServerURL: srv.URL, Priority: &prio}})
	if err != nil || up.Address != srv.URL || *up.Gotify.Priority != 3 || !up.HasToken {
		t.Fatalf("update = %+v, %v", up, err)
	}
	if items := e.secretItems(t, ch.ID); items[secretToken] != gotifyAppToken {
		t.Error("an edit that didn't name the token changed it")
	}
	if _, err := e.svc.TestNotificationChannel(ctx, ch.ID); err != nil || !strings.Contains(got.body, `"priority":3`) || got.path != "/message" {
		t.Errorf("after the edit Gotify got %+v (%v)", got, err)
	}
	empty := ""
	if _, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{Token: &empty}); fieldOf(err) != "token" {
		t.Errorf("an empty token = %v, want a field error on token", err)
	}
	fresh := "newGotifyToken"
	if up, err = e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{Token: &fresh}); err != nil || !up.HasToken {
		t.Fatalf("a new token: %+v, %v", up, err)
	}
	if items := e.secretItems(t, ch.ID); items[secretToken] != fresh {
		t.Errorf("secret items = %v, want the new token", items)
	}
	for field, patch := range map[string]NotificationChannelPatch{
		"url":      {URL: &fresh},
		"password": {Password: &fresh},
		"userKey":  {UserKey: &fresh},
		"pushover": {Pushover: &PushoverSettings{}},
		"email":    {Email: &EmailSettings{}},
	} {
		if _, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, patch); fieldOf(err) != field {
			t.Errorf("patch with %s on a Gotify channel = %v, want a field error on it", field, err)
		}
	}
	if err := e.svc.DeleteNotificationChannel(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	if items := e.secretItems(t, ch.ID); len(items) != 0 {
		t.Errorf("secret items after the delete = %v", items)
	}
}

// A Pushover channel: both keys only in the variable, the user key masked in the list, the
// priority defaults to 1, emergency is refused, and both keys go in the form body.
func TestPushoverChannelLifecycle(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	var path, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, body = r.URL.RequestURI(), string(b)
		io.WriteString(w, `{"status":1}`)
	}))
	defer srv.Close()
	e.svc.SetPushoverAPI(srv.URL)

	ch, err := e.svc.CreateNotificationChannel(ctx, pushoverInput())
	if err != nil {
		t.Fatal(err)
	}
	if ch.Address != "user u…4f2a" || !ch.HasToken || ch.Pushover == nil || *ch.Pushover.Priority != 1 {
		t.Fatalf("created = %+v (address %q), want the masked user key, a token and priority 1", ch, ch.Address)
	}
	if items := e.secretItems(t, ch.ID); len(items) != 2 || items[secretToken] != pushoverAPIToken || items[secretUserKey] != pushUserKey {
		t.Errorf("secret items = %v, want the token and the user key", items)
	}
	d, err := e.svc.TestNotificationChannel(ctx, ch.ID)
	if err != nil || d.Status != store.DeliverySent {
		t.Fatalf("TestNotificationChannel() = %+v, %v", d, err)
	}
	form, _ := url.ParseQuery(body)
	if path != "/1/messages.json" || form.Get("token") != pushoverAPIToken || form.Get("user") != pushUserKey || form.Get("priority") != "1" ||
		form.Get("title") != "Test message from Caravana" {
		t.Errorf("Pushover got %s %s", path, body)
	}

	// Priority changes; emergency is refused; the keys stay.
	two, minus := 2, -1
	if _, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{Pushover: &PushoverSettings{Priority: &two}}); fieldOf(err) != "pushover.priority" {
		t.Errorf("priority 2 = %v, want a field error on pushover.priority", err)
	}
	up, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{Pushover: &PushoverSettings{Priority: &minus}})
	if err != nil || *up.Pushover.Priority != -1 || up.Address != "user u…4f2a" {
		t.Fatalf("update = %+v, %v", up, err)
	}
	if items := e.secretItems(t, ch.ID); items[secretToken] != pushoverAPIToken || items[secretUserKey] != pushUserKey {
		t.Error("an edit that didn't name the keys changed them")
	}

	// A new user key moves the shown address; a bad one, an empty one are refused.
	newKey := "vnewkeynewkeynewkeynewkeyabcd1"
	if up, err = e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{UserKey: &newKey}); err != nil || up.Address != "user v…bcd1" {
		t.Fatalf("a new user key: %+v, %v", up, err)
	}
	if items := e.secretItems(t, ch.ID); items[secretUserKey] != newKey || items[secretToken] != pushoverAPIToken {
		t.Errorf("secret items = %v, want the new user key and the old token", items)
	}
	short, empty := "short", ""
	for name, patch := range map[string]NotificationChannelPatch{
		"userKey": {UserKey: &short},
		"token":   {Token: &short},
	} {
		if _, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, patch); fieldOf(err) != name {
			t.Errorf("a bad %s = %v, want a field error on it", name, err)
		}
	}
	if _, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{UserKey: &empty}); fieldOf(err) != "userKey" {
		t.Errorf("an empty user key = %v, want a field error", err)
	}
	if _, err := e.svc.UpdateNotificationChannel(ctx, ch.ID, NotificationChannelPatch{Token: &empty}); fieldOf(err) != "token" {
		t.Errorf("an empty token = %v, want a field error", err)
	}
}

// Teams and Mattermost channels: the URL is the secret, so only the masked address is listed, and
// an edit without a URL keeps it.
func TestTeamsAndMattermostChannels(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	var gotPath, gotQuery, gotBody string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotPath, gotQuery, gotBody = r.URL.Path, r.URL.RawQuery, string(b)
		io.WriteString(w, "1")
	}))
	defer srv.Close()
	e.svc.notifyClient = srv.Client()
	host := strings.TrimPrefix(srv.URL, "https://")

	teams, err := e.svc.CreateNotificationChannel(ctx, channelInput(notify.KindTeams, srv.URL+"/workflows/"+moreSentinel+"/triggers/manual/paths/invoke?sig="+moreSentinel))
	if err != nil {
		t.Fatal(err)
	}
	if teams.Address != host+"/••••" || teams.HasToken || teams.SigningSecret != "" {
		t.Fatalf("teams = %+v (address %q), want only the host shown", teams, teams.Address)
	}
	if items := e.secretItems(t, teams.ID); len(items) != 1 || !strings.Contains(items[secretURL], moreSentinel) {
		t.Errorf("secret items = %v, want only the url", items)
	}
	d, err := e.svc.TestNotificationChannel(ctx, teams.ID)
	if err != nil || d.Status != store.DeliverySent || gotPath != "/workflows/"+moreSentinel+"/triggers/manual/paths/invoke" || gotQuery != "sig="+moreSentinel ||
		!strings.Contains(gotBody, `"application/vnd.microsoft.card.adaptive"`) || !strings.Contains(gotBody, "Test message from Caravana") {
		t.Fatalf("Teams got %s?%s %s (%+v, %v)", gotPath, gotQuery, gotBody, d, err)
	}

	mm, err := e.svc.CreateNotificationChannel(ctx, channelInput(notify.KindMattermost, srv.URL+"/hooks/"+moreSentinel))
	if err != nil {
		t.Fatal(err)
	}
	if want := host + "/hooks/s…/••••"; mm.Address != want {
		t.Fatalf("mattermost address = %q, want %q", mm.Address, want)
	}
	if d, err = e.svc.TestNotificationChannel(ctx, mm.ID); err != nil || d.Status != store.DeliverySent || gotPath != "/hooks/"+moreSentinel || !strings.Contains(gotBody, `"text":"**Test message from Caravana**`) {
		t.Fatalf("Mattermost got %s %s (%+v, %v)", gotPath, gotBody, d, err)
	}

	list, _ := e.svc.NotificationChannels(ctx)
	for _, c := range list {
		if strings.Contains(c.Address, moreSentinel) || wholeURL(c.Address) {
			t.Errorf("the list shows %q", c.Address)
		}
	}

	// A new URL replaces the secret; the rename alone keeps it.
	name := "renamed"
	if _, err := e.svc.UpdateNotificationChannel(ctx, mm.ID, NotificationChannelPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if items := e.secretItems(t, mm.ID); !strings.Contains(items[secretURL], "/hooks/"+moreSentinel) {
		t.Errorf("a rename changed the secret: %v", items)
	}
	next := srv.URL + "/hooks/other-hook"
	if up, err := e.svc.UpdateNotificationChannel(ctx, mm.ID, NotificationChannelPatch{URL: &next}); err != nil || up.Address != host+"/hooks/o…/••••" {
		t.Errorf("new URL: %+v, %v", up, err)
	}
	insecure := "http://prod.logic.azure.com/workflows/x?sig=y"
	if _, err := e.svc.UpdateNotificationChannel(ctx, teams.ID, NotificationChannelPatch{URL: &insecure}); fieldOf(err) != "url" {
		t.Errorf("http for Teams on update = %v, want a field error on url", err)
	}
}

// None of the four kinds' secrets is in a value the service hands back, a log line, a delivery or
// a file of the store, for every operation, including a receiver that refuses and echoes them.
func TestMoreKindsSecretsStayInTheVariable(t *testing.T) {
	ctx := context.Background()
	dir := storetest.Dir(t)
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := newEnv(t)
	var logs bytes.Buffer
	svc := New(st, newDeployer(t, e.registry, e.nomad), e.secrets, slog.New(slog.NewTextHandler(&logs, nil)))

	// A receiver that refuses every message and echoes what it was sent.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		http.Error(w, r.URL.String()+" "+r.Header.Get("X-Gotify-Key")+" "+string(b), http.StatusForbidden)
	}))
	defer srv.Close()
	svc.notifyClient = srv.Client()
	svc.SetPushoverAPI(srv.URL)

	secrets := []string{moreSentinel, gotifyAppToken, pushoverAPIToken, pushUserKey}
	teamsIn := channelInput(notify.KindTeams, srv.URL+"/workflows/"+moreSentinel+"/invoke?sig="+moreSentinel)
	mmIn := channelInput(notify.KindMattermost, srv.URL+"/hooks/"+moreSentinel)
	var returned strings.Builder
	for _, in := range []NotificationChannelInput{teamsIn, mmIn, gotifyInput(srv.URL), pushoverInput()} {
		created, err := svc.CreateNotificationChannel(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		d, err := svc.TestNotificationChannel(ctx, created.ID)
		if err != nil || d.Status != store.DeliveryFailed {
			t.Fatalf("TestNotificationChannel(%s) = %+v, %v; want a failed delivery", in.Kind, d, err)
		}
		listed, err := svc.NotificationDeliveries(ctx, created.ID)
		if err != nil {
			t.Fatal(err)
		}
		bad := "x"
		_, patchErr := svc.UpdateNotificationChannel(ctx, created.ID, NotificationChannelPatch{Token: &bad, UserKey: &bad})
		fmt.Fprintf(&returned, "%+v %+v %+v %v", created, d, listed, patchErr)
	}
	list, err := svc.NotificationChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(&returned, "%+v", list)

	check := func(what, text string) {
		for _, s := range secrets {
			if strings.Contains(text, s) {
				t.Errorf("%s holds %q", what, s)
			}
		}
	}
	check("a returned value", returned.String())
	check("the log", logs.String())
	files, err := os.ReadDir(dir)
	if err != nil || len(files) == 0 {
		t.Fatalf("data dir: %v, %v", files, err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		check(f.Name(), string(raw))
	}
}
