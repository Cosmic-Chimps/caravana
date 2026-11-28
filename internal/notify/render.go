package notify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ErrBadAddress is returned for an address that is not an absolute http or
// https URL. It never carries the address, because a Slack or Discord URL is
// itself a secret and Go's own URL errors quote it.
var ErrBadAddress = errors.New("the address is not an absolute http or https URL")

// ParseAddress parses raw as the address of a channel: an absolute http or
// https URL with a host. The error is always ErrBadAddress, never the text
// of raw.
func ParseAddress(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrBadAddress
	}
	return u, nil
}

// Render builds the request that delivers ev to ch, following research R4 of
// feature 018. deliveryID and now are inputs, not looked up, so the function is
// pure: the webhook's Caravana-Delivery header and the timestamp under its
// signature come from them, and the same input always gives the same request.
//
// The request has no context; Send adds the timeout.
func Render(ch Channel, ev Event, deliveryID string, now time.Time) (*http.Request, error) {
	if ch.Kind == KindEmail {
		// An email channel has no URL address to check and no request to make.
		return nil, errors.New("render an email message: use RenderMail")
	}
	if _, err := ParseAddress(ch.Address); err != nil {
		return nil, fmt.Errorf("render a %s message: %w", ch.Kind, err)
	}

	switch ch.Kind {
	case KindWebhook:
		return renderWebhook(ch, ev, deliveryID, now)
	case KindSlack:
		return renderChat(ch, "text", "*", ev)
	case KindDiscord:
		return renderChat(ch, "content", "**", ev)
	case KindNtfy:
		return renderNtfy(ch, ev)
	case KindTelegram:
		return renderTelegram(ch, ev)
	case KindMattermost:
		return renderChat(ch, "text", "**", ev)
	case KindTeams:
		return renderTeams(ch, ev)
	case KindGotify:
		return renderGotify(ch, ev)
	case KindPushover:
		return renderPushover(ch, ev)
	}
	return nil, fmt.Errorf("render a message: unknown channel kind %q", ch.Kind)
}

// webhookBody is the JSON a webhook receives: the delivery's id, then the event
// itself. Embedding Event puts its fields at the same level in the JSON.
type webhookBody struct {
	ID string `json:"id"`
	Event
}

func renderWebhook(ch Channel, ev Event, deliveryID string, now time.Time) (*http.Request, error) {
	if ch.Secret == "" {
		return nil, errors.New("render a webhook message: the channel has no signing secret")
	}
	body, err := marshal(webhookBody{ID: deliveryID, Event: ev})
	if err != nil {
		return nil, fmt.Errorf("render a webhook message: %w", err)
	}
	req, err := newPost(ch.Address, body, "application/json")
	if err != nil {
		return nil, err
	}
	req.Header.Set("Caravana-Event", ev.Type)
	req.Header.Set("Caravana-Delivery", deliveryID)
	req.Header.Set(SignatureHeader, Sign(ch.Secret, now.Unix(), body))
	return req, nil
}

// renderChat renders the Slack and Discord messages, which differ only in the
// JSON field that holds the text and the markup for bold: the title in bold,
// then the text, then the link when there is one.
func renderChat(ch Channel, field, bold string, ev Event) (*http.Request, error) {
	text := bold + ev.Title + bold + "\n" + withDetail(ev)
	if ev.URL != "" {
		text += "\n" + ev.URL
	}
	body, err := marshal(map[string]string{field: text})
	if err != nil {
		return nil, fmt.Errorf("render a %s message: %w", ch.Kind, err)
	}
	return newPost(ch.Address, body, "application/json")
}

// telegramBody is the JSON of the Bot API's sendMessage. A struct, not a map,
// so the fields keep their order and the golden file stays stable.
type telegramBody struct {
	// ChatID is always a string: the Bot API accepts one for a numeric chat too,
	// and a string cannot lose precision the way a large number can.
	ChatID             string `json:"chat_id"`
	Text               string `json:"text"`
	LinkPreviewOptions struct {
		IsDisabled bool `json:"is_disabled"`
	} `json:"link_preview_options"`
}

// renderTelegram renders a Bot API sendMessage: the title, the same text as
// Slack's and the link, as plain text (no parse_mode), so nothing in an event
// needs escaping. The bot token is part of the URL's path, which is why Send
// never puts a path in an error.
func renderTelegram(ch Channel, ev Event) (*http.Request, error) {
	if ch.Secret == "" {
		return nil, errors.New("render a telegram message: the channel has no bot token")
	}
	if ch.ChatID == "" {
		return nil, errors.New("render a telegram message: the channel has no chat ID")
	}
	text := ev.Title + "\n" + withDetail(ev)
	if ev.URL != "" {
		text += "\n" + ev.URL
	}
	b := telegramBody{ChatID: ch.ChatID, Text: text}
	b.LinkPreviewOptions.IsDisabled = true
	body, err := marshal(b)
	if err != nil {
		return nil, fmt.Errorf("render a telegram message: %w", err)
	}
	return newPost(strings.TrimRight(ch.Address, "/")+"/bot"+ch.Secret+"/sendMessage", body, "application/json")
}

// teamsBody is the message a Microsoft Teams Workflows webhook takes: one
// Adaptive Card attachment. Structs, not maps, so the fields keep their order
// and the golden file stays stable.
type teamsBody struct {
	Type        string            `json:"type"`
	Attachments []teamsAttachment `json:"attachments"`
}

type teamsAttachment struct {
	ContentType string    `json:"contentType"`
	ContentURL  *string   `json:"contentUrl"` // always null
	Content     teamsCard `json:"content"`
}

type teamsCard struct {
	Schema  string         `json:"$schema"`
	Type    string         `json:"type"`
	Version string         `json:"version"`
	Body    []teamsText    `json:"body"`
	Actions []teamsOpenURL `json:"actions,omitempty"`
}

type teamsText struct {
	Type   string `json:"type"`
	Text   string `json:"text"`
	Weight string `json:"weight,omitempty"`
	Size   string `json:"size,omitempty"`
	Wrap   bool   `json:"wrap"`
}

type teamsOpenURL struct {
	Type  string `json:"type"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// renderTeams renders a Teams Workflows message: an Adaptive Card with the
// title in bold, the same text as Slack's and, when the event has a link, an
// "Open in Caravana" button. The URL is the secret (it carries a signature in
// its query), so it is handled like Slack's.
func renderTeams(ch Channel, ev Event) (*http.Request, error) {
	card := teamsCard{
		Schema:  "http://adaptivecards.io/schemas/adaptive-card.json",
		Type:    "AdaptiveCard",
		Version: "1.4",
		Body: []teamsText{
			{Type: "TextBlock", Text: ev.Title, Weight: "Bolder", Size: "Medium", Wrap: true},
			{Type: "TextBlock", Text: withDetail(ev), Wrap: true},
		},
	}
	if ev.URL != "" {
		card.Actions = []teamsOpenURL{{Type: "Action.OpenUrl", Title: "Open in Caravana", URL: ev.URL}}
	}
	body, err := marshal(teamsBody{Type: "message", Attachments: []teamsAttachment{{
		ContentType: "application/vnd.microsoft.card.adaptive", Content: card,
	}}})
	if err != nil {
		return nil, fmt.Errorf("render a teams message: %w", err)
	}
	return newPost(ch.Address, body, "application/json")
}

// bad says an event is one the owner should act on: a problem opened or
// worse, a failed deploy. Resolved problems, successful deploys, tests and a
// new release are the good (or quiet) ones.
func bad(ev Event) bool {
	return ev.Type == EventProblemOpened || ev.Type == EventProblemWorsened || ev.Type == EventDeployFailed
}

// gotifyBody is the JSON of Gotify's POST /message.
type gotifyBody struct {
	Title    string       `json:"title"`
	Message  string       `json:"message"`
	Priority int          `json:"priority"`
	Extras   *gotifyExtra `json:"extras,omitempty"`
}

type gotifyExtra struct {
	Click struct {
		Click struct {
			URL string `json:"url"`
		} `json:"click"`
	} `json:"client::notification"`
}

// gotifyQuietPriority is the most a good or quiet event is sent with.
const gotifyQuietPriority = 4

// renderGotify renders a Gotify message. The application token travels in the
// X-Gotify-Key header, never in the query, so no URL holds it. Bad events (and
// the test) use the channel's priority; the others are never louder than 4.
// The server's address may have a path (a Gotify behind a reverse proxy at
// /gotify).
func renderGotify(ch Channel, ev Event) (*http.Request, error) {
	if ch.Secret == "" {
		return nil, errors.New("render a gotify message: the channel has no application token")
	}
	priority := ch.Priority
	if !bad(ev) && ev.Type != EventTest {
		priority = min(priority, gotifyQuietPriority)
	}
	b := gotifyBody{Title: oneLine(ev.Title), Message: withDetail(ev), Priority: priority}
	if ev.URL != "" {
		b.Extras = &gotifyExtra{}
		b.Extras.Click.Click.URL = ev.URL
	}
	body, err := marshal(b)
	if err != nil {
		return nil, fmt.Errorf("render a gotify message: %w", err)
	}
	req, err := newPost(strings.TrimRight(ch.Address, "/")+"/message", body, "application/json")
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Gotify-Key", ch.Secret)
	return req, nil
}

// What Pushover accepts.
const (
	pushoverMaxTitle   = 250
	pushoverMaxMessage = 1024
	pushoverMaxURL     = 512
)

// renderPushover renders a Pushover message: a form post to /1/messages.json
// with both keys in the body (never the URL). Bad events and the test use the
// channel's priority; the others are never louder than 0 (normal). Title and
// message are cut to Pushover's limits; a link longer than its limit is left
// out, since a cut link points nowhere.
func renderPushover(ch Channel, ev Event) (*http.Request, error) {
	if ch.Secret == "" {
		return nil, errors.New("render a pushover message: the channel has no API token")
	}
	if ch.UserKey == "" {
		return nil, errors.New("render a pushover message: the channel has no user key")
	}
	priority := ch.Priority
	if !bad(ev) && ev.Type != EventTest {
		priority = min(priority, 0)
	}
	form := url.Values{}
	form.Set("token", ch.Secret)
	form.Set("user", ch.UserKey)
	form.Set("title", cutRunes(oneLine(ev.Title), pushoverMaxTitle))
	form.Set("message", cutRunes(withDetail(ev), pushoverMaxMessage))
	form.Set("priority", strconv.Itoa(priority))
	if ev.URL != "" && len(ev.URL) <= pushoverMaxURL {
		form.Set("url", ev.URL)
		form.Set("url_title", "Open in Caravana")
	}
	return newPost(strings.TrimRight(ch.Address, "/")+"/1/messages.json", []byte(form.Encode()), "application/x-www-form-urlencoded")
}

// cutRunes cuts s to at most n characters.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// renderNtfy renders an ntfy publish: the text is the body and everything else
// travels in the headers ntfy documents for publishing. Problems and failures
// are "high" priority with a warning tag; resolved problems, successful
// deploys and tests are default priority with a check mark; a new Caravana
// release is default priority with a package.
func renderNtfy(ch Channel, ev Event) (*http.Request, error) {
	req, err := newPost(ch.Address, []byte(withDetail(ev)), "text/plain; charset=utf-8")
	if err != nil {
		return nil, err
	}
	tags, priority := "white_check_mark", "default"
	if bad(ev) {
		tags, priority = "warning", "high"
	}
	if ev.Type == EventCaravanaRelease {
		tags = "package" // news, not a check mark: nothing was checked, and nothing is wrong
	}
	req.Header.Set("Title", oneLine(ev.Title)) // a header cannot hold a line break
	req.Header.Set("Tags", tags)
	req.Header.Set("Priority", priority)
	if ev.URL != "" {
		req.Header.Set("Click", oneLine(ev.URL))
	}
	if ch.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+ch.Secret)
	}
	return req, nil
}

// newPost builds a POST of body to address. The address was parsed by Render
// already, so an error here is reported without it.
func newPost(address string, body []byte, contentType string) (*http.Request, error) {
	req, err := http.NewRequest(http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return nil, ErrBadAddress // http's own error would quote the address
	}
	req.Header.Set("Content-Type", contentType)
	return req, nil
}

// marshal encodes v as JSON without escaping "<", ">" and "&", so a message
// body reads as written: the default encoding turns them into < and
// friends, which receivers decode but a human reading a log does not enjoy.
func marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// maxDetail is how many characters of the raw detail a chat message carries.
// The webhook's JSON has the whole detail; a chat message stays readable.
const maxDetail = 500

// withDetail is the text of a Slack, Discord or ntfy message: the event's text,
// then, for a deploy that came from CI, a line saying from where ("From CI:
// ..."), for a problem about a schedule its name and exit code ("Schedule:
// ..."), then the raw reason on a line of its own ("Detail: ..."), so the
// message says what went wrong and not only that something did (FR-006). For a
// problem about a filesystem it adds "Disk: / is 86% full, 11 GB left". The
// detail is put on one line and cut at maxDetail characters.
func withDetail(ev Event) string {
	text := ev.Text
	if line := originLine(ev.Origin); line != "" {
		text += "\n" + line
	}
	if line := scheduleLine(ev); line != "" {
		text += "\n" + line
	}
	if line := domainLine(ev); line != "" {
		text += "\n" + line
	}
	if line := diskLine(ev); line != "" {
		text += "\n" + line
	}
	if line := serverLine(ev); line != "" {
		text += "\n" + line
	}
	detail := strings.Join(strings.Fields(ev.Detail), " ")
	if detail == "" {
		return text
	}
	if r := []rune(detail); len(r) > maxDetail {
		detail = string(r[:maxDetail]) + "…"
	}
	return text + "\nDetail: " + detail
}

// scheduleLine is "Schedule: rates-sync, exit code 3" for an event about a
// schedule (the exit code when its run exited with one), or "" for another.
func scheduleLine(ev Event) string {
	if ev.Schedule == "" {
		return ""
	}
	line := "Schedule: " + oneLine(ev.Schedule)
	if ev.ExitCode != nil {
		line += fmt.Sprintf(", exit code %d", *ev.ExitCode)
	}
	return line
}

// domainLine is "Domain: shop.example.com, points at 198.51.100.9" or
// "Domain: shop.example.com, certificate expires 2026-11-03 09:00 UTC" for an
// event about a domain, or "" for another.
func domainLine(ev Event) string {
	if ev.Domain == "" {
		return ""
	}
	line := "Domain: " + oneLine(ev.Domain)
	if ev.AddressSeen != "" {
		line += ", points at " + oneLine(ev.AddressSeen)
	}
	if ev.ExpiresAt != nil {
		line += ", certificate expires " + ev.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return line
}

// serverLine is "Server: fsn-3" or "Server: fsn-3, certificate ends 2026-11-29 14:00 UTC" for an event
// about a server, or "" for another.
func serverLine(ev Event) string {
	if ev.Server == "" {
		return ""
	}
	line := "Server: " + oneLine(ev.Server)
	if ev.ExpiresAt != nil {
		line += ", certificate ends " + ev.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")
	}
	return line
}

// diskLine is "Disk: / is 86% full, 11 GB left" for an event about a
// filesystem (the space left when it was sent), or "" for another.
func diskLine(ev Event) string {
	if ev.Mount == "" {
		return ""
	}
	line := fmt.Sprintf("Disk: %s is %d%% full", oneLine(ev.Mount), int(ev.UsedPercent))
	if ev.FreeBytes != nil {
		line += ", " + Size(*ev.FreeBytes) + " left"
	}
	return line
}

// DiskTail is " is 87% full: 1.1 GB left." The percent is cut down, not
// rounded, so a disk at 94.6 % isn't called 95 %, where the item turns failed.
func DiskTail(usedPercent float64, freeBytes int64) string {
	return fmt.Sprintf(" is %d%% full: %s left.", int(usedPercent), Size(freeBytes))
}

// DiskSentence is the one wording of a nearly full disk, in the console, the
// API's detail and every notification: "The disk at /var/lib/docker is 87%
// full: 1.1 GB left." (the console sets the mount in code style).
func DiskSentence(mount string, usedPercent float64, freeBytes int64) string {
	return "The disk at " + mount + DiskTail(usedPercent, freeBytes)
}

// DiskSentenceOn is DiskSentence for a server that is one of several (feature 031): "The disk at /
// on fsn-2 is 87% full: 1.1 GB left." An empty server is DiskSentence.
func DiskSentenceOn(server, mount string, usedPercent float64, freeBytes int64) string {
	if server == "" {
		return DiskSentence(mount, usedPercent, freeBytes)
	}
	return "The disk at " + mount + " on " + server + DiskTail(usedPercent, freeBytes)
}

// DiskNowSentenceOn is DiskNowSentence for a server that is one of several.
func DiskNowSentenceOn(server, mount string, usedPercent float64, freeBytes int64) string {
	if server == "" {
		return DiskNowSentence(mount, usedPercent, freeBytes)
	}
	return "The disk at " + mount + " on " + server + " is now" + strings.TrimPrefix(DiskTail(usedPercent, freeBytes), " is")
}

// DiskNowSentence is DiskSentence for a disk that got worse, the words of a
// problem.worsened: "The disk at / is now 96% full: 0.4 GB left."
func DiskNowSentence(mount string, usedPercent float64, freeBytes int64) string {
	return "The disk at " + mount + " is now" + strings.TrimPrefix(DiskTail(usedPercent, freeBytes), " is")
}

// LoadTail is " has been at 94% for 12 minutes (alert at 90%)." The percent is cut down, not rounded,
// so a load at 89.6 % is never called 90 %, the line where the item opens.
func LoadTail(usedPercent float64, minutes int, threshold float64) string {
	return fmt.Sprintf(" has been at %d%% for %s (alert at %d%%).", int(usedPercent), LoadDuration(minutes), int(threshold))
}

// LoadDuration says how long a load has been high: minutes up to two hours, then hours up to two days,
// then days. It is cut down, like the rest.
func LoadDuration(minutes int) string {
	plural := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return fmt.Sprintf("%d %ss", n, unit)
	}
	switch {
	case minutes < 120:
		return plural(minutes, "minute")
	case minutes < 48*60:
		return plural(minutes/60, "hour")
	}
	return plural(minutes/(24*60), "day")
}

// LoadSentenceOn is the one wording of a server whose CPU or memory stays high, in the console, the
// API's detail, the activity feed and every notification: "Server fsn-2's CPU has been at 94% for 12
// minutes (alert at 90%)." resource is "CPU" or "memory"; a cluster of one server has no name to say:
// "The server's memory has been at ...".
func LoadSentenceOn(server, resource string, usedPercent float64, minutes int, threshold float64) string {
	lead := "The server's " + resource
	if server != "" {
		lead = "Server " + server + "'s " + resource
	}
	return lead + LoadTail(usedPercent, minutes, threshold)
}

// Size writes a number of bytes as the console does: "11 GB", "3.5 GB",
// "620 MB", with 1024 as the unit (Nomad's megabytes are mebibytes).
func Size(n int64) string {
	const kb, mb, gb = 1 << 10, 1 << 20, 1 << 30
	switch {
	case n >= 10*gb:
		return fmt.Sprintf("%.0f GB", float64(n)/gb)
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/gb)
	case n >= mb:
		return fmt.Sprintf("%.0f MB", float64(n)/mb)
	case n >= kb:
		return fmt.Sprintf("%.0f KB", float64(n)/kb)
	}
	return fmt.Sprintf("%d B", max(n, 0))
}

// originLine is "From CI: abc1234 on main by ana, run https://...": the short
// commit, the branch or tag, who pushed and the run, whichever were sent. It is
// "" for no origin.
func originLine(o *Origin) string {
	if o == nil {
		return ""
	}
	line := "From CI:"
	if o.Commit != "" {
		line += " " + o.Commit[:min(len(o.Commit), 7)]
	}
	ref := strings.TrimPrefix(strings.TrimPrefix(o.Ref, "refs/heads/"), "refs/tags/")
	if ref != "" {
		line += " on " + oneLine(ref)
	}
	if o.Actor != "" {
		line += " by " + oneLine(o.Actor)
	}
	if o.Run != "" {
		line += ", run " + oneLine(o.Run)
	}
	if line == "From CI:" {
		return ""
	}
	return line
}

// oneLine replaces line breaks with spaces, for values that go into headers.
func oneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}
