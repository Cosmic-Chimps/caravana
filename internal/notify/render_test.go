package notify

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// Run `go test ./internal/notify -update` to rewrite the golden files, then
// review the diff before committing.
var update = flag.Bool("update", false, "rewrite golden files")

var (
	fixedNow = time.Date(2026, 10, 17, 3, 0, 41, 0, time.UTC)
	version8 = uint64(8)
	version3 = uint64(3)
	version4 = uint64(4)
)

// backupFailed is a problem event with a link.
var backupFailed = Event{
	Type:    EventProblemOpened,
	Kind:    "backup_failed",
	AppID:   "kuma",
	Service: "uptime-kuma",
	Title:   "kuma: the backup of uptime-kuma failed",
	Text:    "The volume backup at 03:00 UTC failed.",
	Detail:  "upload of data: Failed to rcat: <timeout> & more",
	URL:     "https://caravana.example.com/apps/kuma/backups",
	At:      fixedNow,
}

// deployFailed is a deploy event.
var deployFailed = Event{
	Type:        EventDeployFailed,
	AppID:       "hollo",
	Project:     "default",
	Environment: "production",
	AppName:     "hollo",
	Title:       "hollo: the deploy was reverted to v6",
	Text:        "Version 8 did not become healthy, so Nomad went back to version 6.",
	Detail:      "deadline reached",
	Deployment:  "dep_1a2b3c",
	Version:     &version8,
	Outcome:     "reverted",
	Trigger:     "webhook",
	URL:         "https://caravana.example.com/apps/hollo/deployments#deployment-dep_1a2b3c",
	At:          fixedNow,
}

// promoted is a deploy event of a promotion: the place and where it came from.
var promoted = Event{
	Type:         EventDeploySucceeded,
	AppID:        "shop--production--web",
	Project:      "shop",
	Environment:  "production",
	AppName:      "web",
	Title:        "shop--production--web: deployed v3",
	Text:         "shop--production--web's deploy v3 is healthy, promoted from staging, started from the console.",
	Deployment:   "dep_9z8y7x",
	Version:      &version3,
	Outcome:      "healthy",
	Trigger:      "console",
	PromotedFrom: "staging",
	URL:          "https://caravana.example.com/apps/shop--production--web/deployments#deployment-dep_9z8y7x",
	At:           fixedNow,
}

// fromCI is a deploy event of a deploy that a CI run started.
var fromCI = Event{
	Type:        EventDeploySucceeded,
	AppID:       "shop--staging--web",
	Project:     "shop",
	Environment: "staging",
	AppName:     "web",
	Title:       "shop--staging--web: deployed v4",
	Text:        "shop--staging--web's deploy v4 is healthy, started by the API.",
	Deployment:  "dep_5c4d3e",
	Version:     &version4,
	Outcome:     "healthy",
	Trigger:     "manual",
	Origin: &Origin{Commit: "abc1234def5678", Ref: "refs/heads/main", Actor: "ana",
		Run: "https://github.com/acme/shop/actions/runs/212", Repository: "acme/shop"},
	URL: "https://caravana.example.com/apps/shop--staging--web/deployments#deployment-dep_5c4d3e",
	At:  fixedNow,
}

// resolvedNoLink is a resolved problem on a host without a public address.
var resolvedNoLink = Event{
	Type:  EventProblemResolved,
	Kind:  "backup_failed",
	AppID: "kuma",
	Title: "kuma: the backup of uptime-kuma is working again",
	Text:  "It has not been on the needs-you list for 5 minutes.",
	At:    fixedNow,
}

// scheduleFailed is a problem about a schedule (feature 022): its name and
// the run's exit code, never its output.
var scheduleFailed = Event{
	Type:        EventProblemOpened,
	Kind:        "schedule_failed",
	AppID:       "booking",
	Project:     "default",
	Environment: "production",
	AppName:     "booking",
	Service:     "web",
	Title:       "booking: rates-sync failed (exit 3)",
	Text:        "The latest run of the schedule rates-sync, on booking/web, failed.",
	Detail:      "Exited with code 3.",
	Schedule:    "rates-sync",
	ExitCode:    new(3),
	URL:         "https://caravana.example.com/schedules#schedule-3f9a1c2b4d5e",
	At:          fixedNow,
}

// domainElsewhere and certExpiring are problems about a domain (feature 023):
// the host, the address its DNS gave and when its certificate ends.
var domainElsewhere = Event{
	Type:        EventProblemOpened,
	Kind:        "domain_dns_elsewhere",
	AppID:       "shop",
	Project:     "default",
	Environment: "production",
	AppName:     "shop",
	Service:     "web",
	Title:       "shop: partners.example.com points elsewhere",
	Text:        "partners.example.com points at 185.199.108.153, which isn't this host.",
	Domain:      "partners.example.com",
	AddressSeen: "185.199.108.153",
	URL:         "https://caravana.example.com/domains?open=partners.example.com#domain-partners.example.com",
	At:          fixedNow,
}

var certExpiring = Event{
	Type:        EventProblemOpened,
	Kind:        "domain_cert_expiring",
	AppID:       "shop",
	Project:     "default",
	Environment: "production",
	AppName:     "shop",
	Service:     "web",
	Title:       "shop: the certificate for bi.example.com is expiring",
	Text:        "The certificate for bi.example.com expires in 6 days and hasn't been renewed.",
	Domain:      "bi.example.com",
	ExpiresAt:   new(fixedNow.Add(6 * 24 * time.Hour)),
	URL:         "https://caravana.example.com/domains?open=bi.example.com#domain-bi.example.com",
	At:          fixedNow,
}

// diskNearlyFull is a problem about the host's disk (feature 025): no app, the
// mount, what is on it, how full and how much is left.
var diskNearlyFull = Event{
	Type:        EventProblemOpened,
	Kind:        "disk_nearly_full",
	Title:       "Disk nearly full: / is 86% full",
	Text:        "The disk at / is 86% full: 11 GB left.",
	Mount:       "/",
	Holds:       []string{"nomad", "docker"},
	UsedPercent: 86.4,
	FreeBytes:   new(int64(11) << 30),
	Level:       "warning",
	URL:         "https://caravana.example.com/monitoring#host",
	At:          fixedNow,
}

// serverLoad is a problem about a server's CPU (feature 031's servers): no app, the server's name, how
// full it is and the line the owner set.
var serverLoad = Event{
	Type:        EventProblemOpened,
	Kind:        "server_cpu_high",
	Title:       "High CPU on fsn-2: 94%",
	Text:        "The CPU on fsn-2 has been at 94% for 12 minutes (limit 90%).",
	Server:      "fsn-2",
	UsedPercent: 94.3,
	Threshold:   90,
	Level:       "warning",
	URL:         "https://caravana.example.com/ops/servers/fsn-2",
	At:          fixedNow,
}

// newRelease is a newer Caravana release (feature 027): not a problem, so the
// title and the sentence are the whole message, and its link is the release's.
var newRelease = Event{
	Type:    EventCaravanaRelease,
	Title:   ReleaseTitle("0.16.0"),
	Text:    ReleaseSentence("0.16.0", "0.15.0"),
	Release: &Release{Current: "0.15.0", Latest: "0.16.0", URL: "https://github.com/Cosmic-Chimps/caravana/releases/tag/v0.16.0"},
	URL:     "https://github.com/Cosmic-Chimps/caravana/releases/tag/v0.16.0",
	At:      fixedNow,
}

// testMessage is what "Send a test" sends.
var testMessage = Event{
	Type:  EventTest,
	Title: "Test message from Caravana",
	Text:  `If you can read this, the channel "ops" is set up.`,
	URL:   "https://caravana.example.com/settings/notifications",
	At:    fixedNow,
}

// telegramChannel is a channel that posts to a group chat; the token is the
// sentinel the leak tests look for.
var telegramChannel = Channel{Kind: KindTelegram, Address: DefaultTelegramAPI, ChatID: "-1001234567890",
	Secret: "123456789:AAH-sentinel_telegram_token_XXXXXXXX"}

// The Teams, Mattermost, Gotify and Pushover channels of the goldens. Their secrets are the
// sentinels the leak tests in more_kinds_test.go look for.
var (
	teamsChannel      = Channel{Kind: KindTeams, Address: teamsURL}
	mattermostChannel = Channel{Kind: KindMattermost, Address: mattermostURL}
	gotifyChannel     = Channel{Kind: KindGotify, Address: "https://push.example.com/gotify", Secret: gotifyToken, Priority: 8}
	pushoverChannel   = Channel{Kind: KindPushover, Address: DefaultPushoverAPI, Secret: pushoverToken, UserKey: pushoverUser, Priority: 1}
)

func TestRender(t *testing.T) {
	tests := []struct {
		name string
		ch   Channel
		ev   Event
	}{
		{"webhook", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana?x=1", Secret: "whsec_test"}, deployFailed},
		{"webhook-promoted", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, promoted},
		{"webhook-origin", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, fromCI},
		{"slack-origin", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, fromCI},
		{"ntfy-origin", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, fromCI},
		{"webhook-problem", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, backupFailed},
		{"slack", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, backupFailed},
		{"slack-no-link", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, resolvedNoLink},
		{"discord", Channel{Kind: KindDiscord, Address: "https://discord.com/api/webhooks/123/abc", Secret: ""}, deployFailed},
		{"ntfy-token", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: "tk_secret"}, backupFailed},
		{"ntfy-resolved", Channel{Kind: KindNtfy, Address: "https://ntfy.example.com/alerts", Secret: ""}, resolvedNoLink},
		{"ntfy-deploy-failed", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, deployFailed},
		{"webhook-schedule", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, scheduleFailed},
		{"slack-schedule", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, scheduleFailed},
		{"discord-schedule", Channel{Kind: KindDiscord, Address: "https://discord.com/api/webhooks/123/abc", Secret: ""}, scheduleFailed},
		{"ntfy-schedule", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, scheduleFailed},
		{"webhook-domain", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, domainElsewhere},
		{"slack-domain", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, domainElsewhere},
		{"discord-domain", Channel{Kind: KindDiscord, Address: "https://discord.com/api/webhooks/123/abc", Secret: ""}, certExpiring},
		{"ntfy-domain", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, certExpiring},
		{"webhook-cert", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, certExpiring},
		{"webhook-disk", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, diskNearlyFull},
		{"slack-disk", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, diskNearlyFull},
		{"discord-disk", Channel{Kind: KindDiscord, Address: "https://discord.com/api/webhooks/123/abc", Secret: ""}, diskNearlyFull},
		{"ntfy-disk", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, diskNearlyFull},
		{"webhook-load", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, serverLoad},
		{"ntfy-load", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, serverLoad},
		{"webhook-release", Channel{Kind: KindWebhook, Address: "https://hooks.example.com/caravana", Secret: "whsec_test"}, newRelease},
		{"slack-release", Channel{Kind: KindSlack, Address: "https://hooks.slack.com/services/T000/B000/XXXX", Secret: ""}, newRelease},
		{"discord-release", Channel{Kind: KindDiscord, Address: "https://discord.com/api/webhooks/123/abc", Secret: ""}, newRelease},
		{"ntfy-release", Channel{Kind: KindNtfy, Address: "https://ntfy.sh/my-topic", Secret: ""}, newRelease},
		{"telegram-test", telegramChannel, testMessage},
		{"telegram-problem", telegramChannel, backupFailed},
		{"telegram-origin", telegramChannel, fromCI},
		{"telegram-release", telegramChannel, newRelease},
		{"telegram-own-server", Channel{Kind: KindTelegram, Address: "https://botapi.example.com/", ChatID: "@caravana_ops", Secret: "42:AAH-sentinel_telegram_token_XXXXXXXX"}, resolvedNoLink},
		{"teams-test", teamsChannel, testMessage},
		{"teams-problem", teamsChannel, backupFailed},
		{"teams-origin", teamsChannel, fromCI},
		{"teams-release", teamsChannel, newRelease},
		{"teams-resolved", teamsChannel, resolvedNoLink},
		{"mattermost-test", mattermostChannel, testMessage},
		{"mattermost-problem", mattermostChannel, backupFailed},
		{"mattermost-origin", mattermostChannel, fromCI},
		{"mattermost-release", mattermostChannel, newRelease},
		{"mattermost-resolved", mattermostChannel, resolvedNoLink},
		{"gotify-test", gotifyChannel, testMessage},
		{"gotify-problem", gotifyChannel, backupFailed},
		{"gotify-origin", gotifyChannel, fromCI},
		{"gotify-release", gotifyChannel, newRelease},
		{"gotify-resolved", gotifyChannel, resolvedNoLink},
		{"pushover-test", pushoverChannel, testMessage},
		{"pushover-problem", pushoverChannel, backupFailed},
		{"pushover-origin", pushoverChannel, fromCI},
		{"pushover-release", pushoverChannel, newRelease},
		{"pushover-resolved", pushoverChannel, resolvedNoLink},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := Render(tc.ch, tc.ev, "ndl_3f9a1c2b4d5e", fixedNow)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			got := dump(t, req)

			path := filepath.Join("testdata", tc.name+".golden.txt")
			if *update {
				if err := os.MkdirAll("testdata", 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run with -update to create it): %v", err)
			}
			if got != string(want) {
				t.Errorf("request differs from %s; if the change is intended, run with -update and review the diff.\ngot:\n%s", path, got)
			}
		})
	}
}

// dump writes a request as text: the method and URL, the headers sorted, a
// blank line and the body.
func dump(t *testing.T, req *http.Request) string {
	t.Helper()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for name := range req.Header {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", req.Method, req.URL)
	for _, name := range names {
		fmt.Fprintf(&b, "%s: %s\n", name, strings.Join(req.Header[name], ", "))
	}
	fmt.Fprintf(&b, "\n%s\n", body)
	return b.String()
}

// TestRenderWebhookSignature checks that the signature on a rendered webhook
// verifies against its own body, which is how a receiver would check it.
func TestRenderWebhookSignature(t *testing.T) {
	req, err := Render(Channel{Kind: KindWebhook, Address: "https://hooks.example.com/x", Secret: "whsec_test"}, deployFailed, "ndl_1", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(req.Body)
	header := req.Header.Get(SignatureHeader)
	if err := Verify("whsec_test", header, body, fixedNow, 5*time.Minute); err != nil {
		t.Errorf("Verify: %v (header %q)", err, header)
	}
	if err := Verify("other", header, body, fixedNow, 5*time.Minute); !errors.Is(err, ErrSignatureMismatch) {
		t.Errorf("Verify with another secret = %v, want ErrSignatureMismatch", err)
	}
}

func TestRenderErrors(t *testing.T) {
	const sentinel = "SENTINEL_PATH_TOKEN"
	tests := []struct {
		name string
		ch   Channel
	}{
		{"unknown kind", Channel{Kind: "carrier-pigeon", Address: "https://example.com/" + sentinel, Secret: ""}},
		{"not http", Channel{Kind: KindSlack, Address: "ftp://example.com/" + sentinel, Secret: ""}},
		{"no host", Channel{Kind: KindSlack, Address: "https:///" + sentinel, Secret: ""}},
		{"relative", Channel{Kind: KindDiscord, Address: "/" + sentinel, Secret: ""}},
		{"unparsable", Channel{Kind: KindSlack, Address: "https://exa mple.com/%zz" + sentinel, Secret: ""}},
		{"webhook without a secret", Channel{Kind: KindWebhook, Address: "https://example.com/" + sentinel, Secret: ""}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Render(tc.ch, backupFailed, "ndl_1", fixedNow)
			if err == nil {
				t.Fatal("Render succeeded, want an error")
			}
			if strings.Contains(err.Error(), sentinel) {
				t.Errorf("the error holds the address: %v", err)
			}
		})
	}
}

// TestRenderDetail checks the "Detail: " line of the chat kinds (FR-006): there
// when the event has a detail, on one line, cut when long, and absent when not.
func TestRenderDetail(t *testing.T) {
	long := strings.Repeat("x", maxDetail+50)
	tests := []struct {
		name   string
		detail string
		want   string // what follows the text
	}{
		{"none", "", ""},
		{"short", "deadline reached", "\nDetail: deadline reached"},
		{"several lines", "first\n  second\r\nthird", "\nDetail: first second third"},
		{"long", long, "\nDetail: " + strings.Repeat("x", maxDetail) + "…"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev := Event{Type: EventDeployFailed, Title: "t", Text: "text", Detail: tc.detail}
			if got, want := withDetail(ev), "text"+tc.want; got != want {
				t.Errorf("withDetail() = %q, want %q", got, want)
			}
			for _, kind := range []string{KindSlack, KindDiscord, KindNtfy} {
				req, err := Render(Channel{Kind: kind, Address: "https://example.com/x"}, ev, "ndl_1", fixedNow)
				if err != nil {
					t.Fatal(err)
				}
				body, _ := io.ReadAll(req.Body)
				if has := strings.Contains(string(body), "Detail: "); has != (tc.detail != "") {
					t.Errorf("%s: body has detail = %v, want %v: %s", kind, has, tc.detail != "", body)
				}
			}
		})
	}
}

func TestDiskLine(t *testing.T) {
	tests := []struct {
		name string
		ev   Event
		want string
	}{
		{"not a disk", Event{Type: EventProblemOpened}, ""},
		{"the example", diskNearlyFull, "Disk: / is 86% full, 11 GB left"},
		{"cut down, so 94.6 is not 95, where the item turns failed; under 10 GB left", Event{Mount: "/var/lib/docker", UsedPercent: 94.6, FreeBytes: new(int64(3584) << 20)}, "Disk: /var/lib/docker is 94% full, 3.5 GB left"},
		{"no space left", Event{Mount: "/", UsedPercent: 100, FreeBytes: new(int64(0))}, "Disk: / is 100% full, 0 B left"},
		{"free space not known", Event{Mount: "/", UsedPercent: 90}, "Disk: / is 90% full"},
		{"a mount with a line break stays one line", Event{Mount: "/a\nb", UsedPercent: 90}, "Disk: /a b is 90% full"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := diskLine(tc.ev); got != tc.want {
				t.Errorf("diskLine = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{
		-5: "0 B", 0: "0 B", 1023: "1023 B", 1024: "1 KB", 1 << 20: "1 MB", 620 << 20: "620 MB",
		1<<30 - 1: "1024 MB", 1 << 30: "1.0 GB", 3584 << 20: "3.5 GB", 10 << 30: "10 GB", 22528 << 20: "22 GB",
	} {
		if got := Size(n); got != want {
			t.Errorf("Size(%d) = %q, want %q", n, got, want)
		}
	}
}

// The one wording of a nearly full disk, which the console, the API's detail and the notifications
// share: the percent is cut down and the space left is Size's.
func TestDiskSentence(t *testing.T) {
	for _, tc := range []struct {
		mount string
		pct   float64
		free  int64
		want  string
	}{
		{"/var/lib/docker", 87.2, 1126 << 20, "The disk at /var/lib/docker is 87% full: 1.1 GB left."},
		{"/", 86.9, 11 << 30, "The disk at / is 86% full: 11 GB left."},
		{"/data", 94.6, 600 << 20, "The disk at /data is 94% full: 600 MB left."},
		{"/", 100, 0, "The disk at / is 100% full: 0 B left."},
	} {
		if got := DiskSentence(tc.mount, tc.pct, tc.free); got != tc.want {
			t.Errorf("DiskSentence(%q, %v, %d) = %q, want %q", tc.mount, tc.pct, tc.free, got, tc.want)
		}
	}
}

func TestDiskNowSentence(t *testing.T) {
	if got, want := DiskNowSentence("/", 96.4, 429496730), "The disk at / is now 96% full: 410 MB left."; got != want {
		t.Errorf("DiskNowSentence = %q, want %q", got, want)
	}
}

// A problem.worsened is rendered by every kind of channel with the "now" sentence, as a bad
// news message (ntfy: high priority, warning tag), and the webhook's JSON carries its type.
func TestRenderProblemWorsened(t *testing.T) {
	ev := Event{
		Type: EventProblemWorsened, Kind: "disk_nearly_full", Title: "Disk nearly full: / is now 96% full",
		Text:  DiskNowSentence("/", 96.4, 429496730),
		Mount: "/", Holds: []string{"nomad", "docker"}, UsedPercent: 96.4, FreeBytes: new(int64(429496730)), Level: "failed",
		URL: "https://c.example.com/monitoring#host", At: time.Date(2026, 10, 25, 3, 0, 0, 0, time.UTC),
	}
	now := time.Date(2026, 10, 25, 3, 0, 1, 0, time.UTC)
	for _, kind := range []string{KindSlack, KindDiscord, KindNtfy} {
		req, err := Render(Channel{Kind: kind, Address: "https://hooks.example.com/x"}, ev, "ndl_1", now)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), "The disk at / is now 96% full: 410 MB left.") || !strings.Contains(string(raw), "Disk: / is 96% full, 410 MB left") {
			t.Errorf("%s message = %s", kind, raw)
		}
		if kind == KindNtfy && (req.Header.Get("Priority") != "high" || req.Header.Get("Tags") != "warning") {
			t.Errorf("ntfy headers = %v, want high priority and the warning tag", req.Header)
		}
	}
	req, err := Render(Channel{Kind: KindWebhook, Address: "https://hooks.example.com/x", Secret: "s"}, ev, "ndl_1", now)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(req.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["type"] != "problem.worsened" || body["level"] != "failed" || req.Header.Get("Caravana-Event") != "problem.worsened" {
		t.Errorf("webhook = %s, header %q", raw, req.Header.Get("Caravana-Event"))
	}
}

func TestServerLine(t *testing.T) {
	end := time.Date(2026, 11, 29, 14, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		ev   Event
		want string
	}{
		{"not a server", Event{Type: EventProblemOpened}, ""},
		{"a server that is down", Event{Server: "fsn-3"}, "Server: fsn-3"},
		{"a certificate", Event{Server: "fsn-3", ExpiresAt: &end}, "Server: fsn-3, certificate ends 2026-11-29 14:00 UTC"},
		{"a name with a line break stays one line", Event{Server: "a\nb"}, "Server: a b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := serverLine(tc.ev); got != tc.want {
				t.Errorf("serverLine = %q, want %q", got, tc.want)
			}
		})
	}
}

// A problem about a server reaches every channel with its name, and the webhook's JSON has "server".
func TestRenderServerProblem(t *testing.T) {
	ev := Event{
		Type: EventProblemOpened, Kind: "server_down", Title: "Server down: fsn-3", Server: "fsn-3",
		Text: "fsn-3 is down. Its copies are being replaced on other servers; what has a volume there waits for it.",
		URL:  "https://c.example.com/ops/servers/fsn-3", At: time.Date(2026, 11, 10, 3, 0, 0, 0, time.UTC),
	}
	now := time.Date(2026, 11, 10, 3, 0, 1, 0, time.UTC)
	for _, kind := range []string{KindSlack, KindDiscord, KindNtfy} {
		req, err := Render(Channel{Kind: kind, Address: "https://hooks.example.com/x"}, ev, "ndl_1", now)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), "fsn-3 is down.") || !strings.Contains(string(raw), "Server: fsn-3") {
			t.Errorf("%s message = %s", kind, raw)
		}
	}
	req, err := Render(Channel{Kind: KindWebhook, Address: "https://hooks.example.com/x", Secret: "s"}, ev, "ndl_1", now)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(req.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["server"] != "fsn-3" || body["kind"] != "server_down" {
		t.Errorf("webhook body = %s", raw)
	}
}

// A problem about a backup names its destination in the webhook's JSON (feature 052), and an event of
// another kind has no "destination".
func TestRenderBackupDestination(t *testing.T) {
	now := time.Date(2026, 11, 23, 3, 0, 1, 0, time.UTC)
	render := func(ev Event) map[string]any {
		req, err := Render(Channel{Kind: KindWebhook, Address: "https://hooks.example.com/x", Secret: "s"}, ev, "ndl_1", now)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatal(err)
		}
		return body
	}
	ev := Event{Type: EventProblemOpened, Kind: "backup_copy_failed", AppID: "blog", Service: "db", Destination: "offsite",
		Title: "blog: the copy of db's backup to offsite failed", Text: "The copy of blog/db's backup to offsite failed.", At: now}
	if body := render(ev); body["destination"] != "offsite" || body["kind"] != "backup_copy_failed" {
		t.Errorf("webhook body = %v", body)
	}
	ev.Destination, ev.Kind = "", "backup_failed"
	if body := render(ev); body["destination"] != nil {
		t.Errorf("an event with no destination has one: %v", body)
	}
}

// An image_vulnerable problem says its sentence in every channel, and the webhook's JSON has the
// package facts (and none of them on an event of another kind).
func TestRenderImageVulnerable(t *testing.T) {
	ev := Event{
		Type: EventProblemOpened, Kind: "image_vulnerable", AppID: "blog", Service: "web",
		Title:   "blog/web: zlib has CVE-2022-37434 (critical)",
		Text:    "zlib 1.2.11-r3 in blog/web has CVE-2022-37434 (critical), fixed in 1.2.12-r2.",
		Package: "zlib", PackageVersion: "1.2.11-r3", FixedIn: []string{"1.2.12-r2"}, Advisory: "CVE-2022-37434",
		Severity: "critical", Image: "docker.io/library/alpine@sha256:abc", At: fixedNow,
	}
	for _, kind := range []string{KindSlack, KindDiscord, KindNtfy} {
		req, err := Render(Channel{Kind: kind, Address: "https://hooks.example.com/x"}, ev, "ndl_1", fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(req.Body)
		if !strings.Contains(string(raw), ev.Text) {
			t.Errorf("%s message = %s, want the sentence", kind, raw)
		}
	}
	req, err := Render(Channel{Kind: KindWebhook, Address: "https://hooks.example.com/x", Secret: "s"}, ev, "ndl_1", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(req.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	fixed, _ := body["fixedIn"].([]any)
	if body["package"] != "zlib" || body["packageVersion"] != "1.2.11-r3" || body["advisory"] != "CVE-2022-37434" ||
		body["severity"] != "critical" || body["image"] != ev.Image || len(fixed) != 1 || fixed[0] != "1.2.12-r2" {
		t.Errorf("webhook = %s", raw)
	}
	plain := Event{Type: EventProblemOpened, Kind: "backup_failed", Title: "t", Text: "x", At: fixedNow}
	raw, _ = json.Marshal(plain)
	for _, key := range []string{"package", "packageVersion", "fixedIn", "advisory", "severity", "image", "imageName"} {
		if strings.Contains(string(raw), `"`+key+`"`) {
			t.Errorf("an event of another kind has %q: %s", key, raw)
		}
	}
}

// A caravana_image_vulnerable problem (feature 065) is about the installation and says what the image is.
func TestRenderCaravanaImageVulnerable(t *testing.T) {
	ev := Event{
		Type: EventProblemOpened, Kind: "caravana_image_vulnerable",
		Title:   "Caravana's own image caddy@003a97808e78 has CVE-2022-37434 (critical)",
		Text:    "Caravana's own image caddy@003a97808e78 (Caddy for static sites), used by 2 apps, has 11 fixable packages. It clears when a Caravana update pins a fixed image.",
		Package: "zlib", PackageVersion: "1.3.2-r1", FixedIn: []string{"1.4-r0"}, Advisory: "CVE-2022-37434", Severity: "critical",
		Image: "caddy@sha256:003a", ImageName: "Caddy for static sites", At: fixedNow,
	}
	req, err := Render(Channel{Kind: KindWebhook, Address: "https://hooks.example.com/x", Secret: "s"}, ev, "ndl_1", fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(req.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body["imageName"] != "Caddy for static sites" || body["kind"] != "caravana_image_vulnerable" || body["image"] != ev.Image {
		t.Errorf("webhook = %s", raw)
	}
	if _, has := body["app"]; has {
		t.Errorf("the event has an app: %s", raw)
	}
}

func TestLoadSentence(t *testing.T) {
	for _, tc := range []struct {
		server, resource string
		pct              float64
		minutes          int
		threshold        float64
		want             string
	}{
		{"fsn-2", "CPU", 94.9, 12, 90, "The CPU on fsn-2 has been at 94% for 12 minutes (limit 90%)."},
		{"", "memory", 91, 10, 90, "The server's memory has been at 91% for 10 minutes (limit 90%)."},
		{"", "CPU", 80, 1, 80, "The server's CPU has been at 80% for 1 minute (limit 80%)."},
		{"one", "CPU", 99, 119, 95, "The CPU on one has been at 99% for 119 minutes (limit 95%)."},
		{"one", "CPU", 99, 120, 95, "The CPU on one has been at 99% for 2 hours (limit 95%)."},
		{"one", "CPU", 99, 48 * 60, 95, "The CPU on one has been at 99% for 2 days (limit 95%)."},
	} {
		if got := LoadSentenceOn(tc.server, tc.resource, tc.pct, tc.minutes, tc.threshold); got != tc.want {
			t.Errorf("LoadSentenceOn(%q, %q, %v, %d, %v) = %q, want %q", tc.server, tc.resource, tc.pct, tc.minutes, tc.threshold, got, tc.want)
		}
	}
}
