package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/notify"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Notification channels (feature 018). SQLite keeps what the console shows;
// the secret parts (a Slack, Discord, Teams, Mattermost or ntfy URL, an ntfy,
// Telegram, Gotify or Pushover token, a Pushover user key, an SMTP password, a
// webhook's signing secret) live in a Nomad Variable (package
// deploy), written before the row that lists the channel, so a listed channel
// always has what it needs.

// The events a channel can ask for.
const (
	EventProblems        = "problems"         // a needs-you item opened or resolved
	EventDeployFailed    = "deploy_failed"    // a deploy ended failed, reverted or superseded
	EventDeploySucceeded = "deploy_succeeded" // a deploy ended healthy
)

// NotificationEvents lists the events in the order the console shows them.
var NotificationEvents = []string{EventProblems, EventDeployFailed, EventDeploySucceeded}

// The items of a channel's secret variable.
const (
	secretURL           = "url"            // slack, discord, teams, mattermost and ntfy: the whole URL
	secretToken         = "token"          // ntfy: the access token; telegram: the bot token; gotify: the application token; pushover: the API token
	secretUserKey       = "user_key"       // pushover: the user or group key
	secretSigningSecret = "signing_secret" // webhook
)

// recentDeliveries is how many deliveries a channel keeps and lists (FR-010).
const recentDeliveries = 20

// ErrNotAWebhook is returned when a signing secret is asked for a channel that
// is not a webhook.
var ErrNotAWebhook = errors.New("only a webhook channel has a signing secret")

// NotificationChannel is a channel as the console and the API show it: no
// secret, only whether one is set. HasToken is whether an ntfy token or an SMTP
// password is set; it is always true for Telegram, Gotify and Pushover, which
// can't work without their token. The kinds with settings (email, Telegram,
// Gotify, Pushover) carry them, decoded from the row; a Gotify's priority is
// always set.
type NotificationChannel struct {
	store.NotificationChannel
	HasToken bool
	Email    *EmailSettings
	Telegram *TelegramSettings
	Gotify   *GotifySettings
	Pushover *PushoverSettings
}

// channelView is the view of a stored channel: the row with its settings read.
func channelView(row store.NotificationChannel, hasToken bool) NotificationChannel {
	settings := decodeSettings(row.Settings)
	v := NotificationChannel{NotificationChannel: row, HasToken: hasToken}
	switch row.Kind {
	case notify.KindEmail:
		v.Email = settings.Email
	case notify.KindTelegram:
		v.Telegram = settings.Telegram
		v.HasToken = true
	case notify.KindGotify:
		v.Gotify = settings.Gotify
		v.HasToken = true
	case notify.KindPushover:
		v.Pushover = settings.Pushover
		v.HasToken = true
	}
	return v
}

// NotificationChannelInput is what adding a channel takes. URL is the address of
// a webhook, Slack, Discord, Teams, Mattermost or ntfy channel. Token is the
// access token of an ntfy channel (optional), the bot token of a Telegram one,
// the application token of a Gotify one or the API token of a Pushover one
// (required for those). Email and Password are for an email channel (the
// password is optional), Telegram for a Telegram one, Gotify for a Gotify one
// (its server and priority), Pushover and UserKey for a Pushover one; those
// kinds have no URL.
type NotificationChannelInput struct {
	Kind     string
	Name     string
	URL      string
	Token    string
	Password string
	UserKey  string
	Email    *EmailSettings
	Telegram *TelegramSettings
	Gotify   *GotifySettings
	Pushover *PushoverSettings
	Events   []string
	Paused   bool
}

// NotificationChannelPatch is what editing a channel takes; a nil field keeps
// the stored value. Token set to "" removes the ntfy token; a Telegram, Gotify or
// Pushover channel can't lose its token, so "" is refused there, and so is an
// empty UserKey. Password set to "" removes the SMTP password. Email, Telegram,
// Gotify and Pushover replace the channel's settings whole. URL may not be
// empty: leave it nil to keep the address (which for Slack, Discord, Teams,
// Mattermost and ntfy is the secret and is never shown).
type NotificationChannelPatch struct {
	Name     *string
	URL      *string
	Token    *string
	Password *string
	UserKey  *string
	Email    *EmailSettings
	Telegram *TelegramSettings
	Gotify   *GotifySettings
	Pushover *PushoverSettings
	Events   *[]string
	Paused   *bool
}

// CreatedNotificationChannel is the answer to adding a channel: the channel,
// and for a webhook its signing secret, shown this once.
type CreatedNotificationChannel struct {
	NotificationChannel
	SigningSecret string
}

// NotificationChannels returns every channel, oldest first, without secrets.
// When the secret store can't be read, HasToken is false rather than the whole
// list failing, so the page that lists channels still opens.
func (s *Service) NotificationChannels(ctx context.Context) ([]NotificationChannel, error) {
	rows, err := s.store.ListNotificationChannels(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]NotificationChannel, 0, len(rows))
	for _, c := range rows {
		hasToken := false
		if c.Kind == notify.KindNtfy || c.Kind == notify.KindEmail {
			items, err := s.deployer.NotificationSecret(ctx, c.ID)
			if err != nil {
				s.log.Warn("read the secrets of a notification channel", "channel", c.ID, "error", err)
			} else if c.Kind == notify.KindEmail {
				hasToken = items[secretPassword] != ""
			} else {
				// A channel made before the topic was a secret moves now.
				if err := s.moveNtfyTopic(ctx, &c, items); err != nil {
					s.log.Warn("move the topic of an ntfy channel into the secret store", "channel", c.ID, "error", err)
				}
				hasToken = items[secretToken] != ""
			}
		}
		// Whatever happened above, the list never returns a whole topic.
		if wholeURL(c.Address) {
			c.Address = shownAddress(c.Kind, c.Address)
		}
		out = append(out, channelView(c, hasToken))
	}
	return out, nil
}

// CreateNotificationChannel adds a channel. Errors are *app.FieldError naming
// "kind", "name", "url", "token", "password", "userKey", "email.…", "telegram.…",
// "gotify.…", "pushover.…" or "events", or the secret store's.
func (s *Service) CreateNotificationChannel(ctx context.Context, in NotificationChannelInput) (CreatedNotificationChannel, error) {
	if !slices.Contains(notify.Kinds, in.Kind) {
		return CreatedNotificationChannel{}, app.NewFieldError("kind", "must be one of: %s", strings.Join(notify.Kinds, ", "))
	}
	name, err := channelName(in.Name)
	if err != nil {
		return CreatedNotificationChannel{}, err
	}
	if err := checkKindFields(in); err != nil {
		return CreatedNotificationChannel{}, err
	}
	events, err := channelEvents(in.Events)
	if err != nil {
		return CreatedNotificationChannel{}, err
	}

	// What is shown, what is kept in the row, and what is secret, by kind.
	var shown string
	var settings channelSettings
	secrets := map[string]string{}
	var signing string
	hasToken := false
	switch in.Kind {
	case notify.KindEmail:
		email, err := checkEmail(*in.Email)
		if err != nil {
			return CreatedNotificationChannel{}, err
		}
		if err := checkSMTPPassword(in.Password); err != nil {
			return CreatedNotificationChannel{}, err
		}
		settings.Email = &email
		shown = emailAddress(email)
		secrets[secretPassword] = in.Password
		hasToken = in.Password != ""
	case notify.KindTelegram:
		if err := checkBotToken(in.Token); err != nil {
			return CreatedNotificationChannel{}, err
		}
		telegram, err := checkTelegram(*in.Telegram)
		if err != nil {
			return CreatedNotificationChannel{}, err
		}
		settings.Telegram = &telegram
		shown = telegramAddress(telegram)
		secrets[secretToken] = in.Token
	case notify.KindGotify:
		if err := checkGotifyToken(in.Token); err != nil {
			return CreatedNotificationChannel{}, err
		}
		gotify, err := checkGotify(*in.Gotify)
		if err != nil {
			return CreatedNotificationChannel{}, err
		}
		settings.Gotify = &gotify
		shown = gotify.ServerURL
		secrets[secretToken] = in.Token
	case notify.KindPushover:
		if err := checkPushoverToken(in.Token); err != nil {
			return CreatedNotificationChannel{}, err
		}
		if err := checkPushoverUserKey(in.UserKey); err != nil {
			return CreatedNotificationChannel{}, err
		}
		pushover, err := checkPushover(*in.Pushover)
		if err != nil {
			return CreatedNotificationChannel{}, err
		}
		settings.Pushover = &pushover
		shown = pushoverAddress(in.UserKey)
		secrets[secretToken] = in.Token
		secrets[secretUserKey] = in.UserKey
	default:
		address, err := channelURL(in.Kind, in.URL)
		if err != nil {
			return CreatedNotificationChannel{}, err
		}
		shown = shownAddress(in.Kind, address)
		switch in.Kind {
		case notify.KindSlack, notify.KindDiscord, notify.KindTeams, notify.KindMattermost:
			secrets[secretURL] = address
		case notify.KindNtfy:
			secrets[secretURL] = address
			secrets[secretToken] = in.Token
			hasToken = in.Token != ""
		case notify.KindWebhook:
			if signing, err = newSigningSecret(); err != nil {
				return CreatedNotificationChannel{}, err
			}
			secrets[secretSigningSecret] = signing
		}
	}

	id, err := newID("nch_")
	if err != nil {
		return CreatedNotificationChannel{}, err
	}
	// The secret first: a channel listed in the console always has one.
	if err := s.deployer.SaveNotificationSecret(ctx, id, secrets); err != nil {
		if NomadTimedOut(err.Error()) {
			s.forgetNotificationSecret(id) // it may have landed
		}
		return CreatedNotificationChannel{}, err
	}
	now := time.Now().UTC()
	row := store.NotificationChannel{
		ID: id, Kind: in.Kind, Name: name, Address: shown,
		Events: events, Paused: in.Paused, Settings: encodeSettings(settings), CreatedAt: now, UpdatedAt: now,
	}
	if err := s.store.SaveNotificationChannel(ctx, row); err != nil {
		s.forgetNotificationSecret(id)
		return CreatedNotificationChannel{}, err
	}
	s.noteSetting(ctx, audit.ActionCreated, channelResource(row), nil,
		diffMaps(nil, channelAuditView(row, channelSecrets{}, channelSecretsOf(secrets)))...)
	return CreatedNotificationChannel{NotificationChannel: channelView(row, hasToken), SigningSecret: signing}, nil
}

// forgetNotificationSecret removes, in the background, the secret of a channel that wasn't made: nobody could
// reach it. The ID is new, so nothing else can own it.
func (s *Service) forgetNotificationSecret(id string) {
	s.keepTrying("remove the secret of a notification channel that wasn't saved", func(ctx context.Context) error {
		return s.deployer.DeleteNotificationSecret(ctx, id)
	}, "channel", id)
}

// kindFields says which fields each kind of channel takes besides its name and events; an input
// that carries another is refused naming it. The fields are "url", "token", "password", "userKey",
// "email", "telegram", "gotify" and "pushover".
var kindFields = map[string][]string{
	notify.KindWebhook:    {"url"},
	notify.KindSlack:      {"url"},
	notify.KindDiscord:    {"url"},
	notify.KindTeams:      {"url"},
	notify.KindMattermost: {"url"},
	notify.KindNtfy:       {"url", "token"},
	notify.KindEmail:      {"email", "password"},
	notify.KindTelegram:   {"telegram", "token"},
	notify.KindGotify:     {"gotify", "token"},
	notify.KindPushover:   {"pushover", "token", "userKey"},
}

// The kinds that take the field, for the messages of a refusal.
var fieldKinds = map[string]string{
	"url":      "a webhook, Slack, Discord, Teams, Mattermost or ntfy",
	"token":    "an ntfy, Telegram, Gotify or Pushover",
	"password": "an email",
	"userKey":  "a Pushover",
	"email":    "an email",
	"telegram": "a Telegram",
	"gotify":   "a Gotify",
	"pushover": "a Pushover",
}

// checkKindFields refuses an input that carries a field of another kind, naming
// it, so a form that sent too much (or the wrong thing) is told at once, and one
// that left out what its kind needs. It checks which fields are present, not
// their values.
func checkKindFields(in NotificationChannelInput) error {
	present := map[string]bool{
		"url": strings.TrimSpace(in.URL) != "", "token": in.Token != "", "password": in.Password != "", "userKey": in.UserKey != "",
		"email": in.Email != nil, "telegram": in.Telegram != nil, "gotify": in.Gotify != nil, "pushover": in.Pushover != nil,
	}
	return checkFields(in.Kind, present, true)
}

// checkFields refuses the fields that are present and not the kind's; with
// required, it refuses a settings object the kind needs and is missing.
func checkFields(kind string, present map[string]bool, required bool) error {
	allowed := kindFields[kind]
	for _, f := range []string{"url", "email", "telegram", "gotify", "pushover", "password", "userKey", "token"} {
		if present[f] && !slices.Contains(allowed, f) {
			if f == "url" {
				return app.NewFieldError(f, "is not used by %s channel", fieldKindOf(kind))
			}
			return app.NewFieldError(f, "is only for %s channel", fieldKinds[f])
		}
	}
	if required {
		for _, f := range []string{"email", "telegram", "gotify", "pushover"} {
			if slices.Contains(allowed, f) && !present[f] {
				return app.NewFieldError(f, "is required for %s channel", fieldKinds[f])
			}
		}
	}
	return nil
}

// fieldKindOf names a kind with its article, for "is not used by …".
func fieldKindOf(kind string) string {
	switch kind {
	case notify.KindEmail:
		return "an email"
	case notify.KindTelegram:
		return "a Telegram"
	case notify.KindGotify:
		return "a Gotify"
	case notify.KindPushover:
		return "a Pushover"
	}
	return "a " + kind
}

// UpdateNotificationChannel changes what the patch names and keeps the rest. An
// unknown channel is store.ErrNotFound. The kind never changes.
func (s *Service) UpdateNotificationChannel(ctx context.Context, id string, p NotificationChannelPatch) (NotificationChannel, error) {
	row, err := s.store.GetNotificationChannel(ctx, id)
	if err != nil {
		return NotificationChannel{}, err
	}
	if err := checkPatchFields(row.Kind, p); err != nil {
		return NotificationChannel{}, err
	}
	was := row
	if p.Name != nil {
		if row.Name, err = channelName(*p.Name); err != nil {
			return NotificationChannel{}, err
		}
	}
	if p.Events != nil {
		if row.Events, err = channelEvents(*p.Events); err != nil {
			return NotificationChannel{}, err
		}
	}
	if p.Paused != nil {
		row.Paused = *p.Paused
	}

	// The settings of an email, Telegram, Gotify or Pushover channel are replaced
	// whole, and the address the list shows follows them.
	settings := decodeSettings(row.Settings)
	if p.Email != nil {
		email, err := checkEmail(*p.Email)
		if err != nil {
			return NotificationChannel{}, err
		}
		settings.Email = &email
		row.Address = emailAddress(email)
	}
	if p.Telegram != nil {
		telegram, err := checkTelegram(*p.Telegram)
		if err != nil {
			return NotificationChannel{}, err
		}
		settings.Telegram = &telegram
		row.Address = telegramAddress(telegram)
	}
	if p.Gotify != nil {
		gotify, err := checkGotify(*p.Gotify)
		if err != nil {
			return NotificationChannel{}, err
		}
		settings.Gotify = &gotify
		row.Address = gotify.ServerURL
	}
	if p.Pushover != nil {
		pushover, err := checkPushover(*p.Pushover)
		if err != nil {
			return NotificationChannel{}, err
		}
		settings.Pushover = &pushover
	}
	if p.Email != nil || p.Telegram != nil || p.Gotify != nil || p.Pushover != nil {
		row.Settings = encodeSettings(settings)
	}

	// Work out the new secret items, if any change. The kinds that show whether
	// a secret is set (ntfy, email) read them every time.
	var items map[string]string
	if p.URL != nil || p.Token != nil || p.Password != nil || p.UserKey != nil || row.Kind == notify.KindNtfy || row.Kind == notify.KindEmail {
		if items, err = s.deployer.NotificationSecret(ctx, id); err != nil {
			return NotificationChannel{}, err
		}
	}
	// A channel made before the topic was a secret moves with this save.
	stored := channelSecretsOf(items)
	changed := carryNtfyTopic(&row, items)
	sent := channelSecrets{}
	if p.URL != nil {
		if strings.TrimSpace(*p.URL) == "" {
			return NotificationChannel{}, app.NewFieldError("url", "is empty; leave it out to keep the address set before")
		}
		address, err := channelURL(row.Kind, *p.URL)
		if err != nil {
			return NotificationChannel{}, err
		}
		row.Address = shownAddress(row.Kind, address)
		if row.Kind != notify.KindWebhook {
			items[secretURL] = address
			changed = true
			sent.url = true
		}
	}
	if p.Token != nil {
		var err error
		switch row.Kind {
		case notify.KindTelegram:
			err = checkBotToken(*p.Token)
		case notify.KindGotify:
			err = checkGotifyToken(*p.Token)
		case notify.KindPushover:
			err = checkPushoverToken(*p.Token)
		}
		if err != nil {
			return NotificationChannel{}, err
		}
		items[secretToken] = *p.Token
		changed = true
		sent.token = *p.Token != ""
	}
	if p.UserKey != nil {
		if err := checkPushoverUserKey(*p.UserKey); err != nil {
			return NotificationChannel{}, err
		}
		items[secretUserKey] = *p.UserKey
		row.Address = pushoverAddress(*p.UserKey)
		changed = true
		sent.userKey = true
	}
	if p.Password != nil {
		if err := checkSMTPPassword(*p.Password); err != nil {
			return NotificationChannel{}, err
		}
		items[secretPassword] = *p.Password
		changed = true
		sent.password = *p.Password != ""
	}
	if changed {
		if err := s.deployer.SaveNotificationSecret(ctx, id, items); err != nil {
			return NotificationChannel{}, err
		}
	}

	row.UpdatedAt = time.Now().UTC()
	if err := s.store.SaveNotificationChannel(ctx, row); err != nil {
		return NotificationChannel{}, err
	}
	if changes := diffMaps(channelAuditView(was, stored, channelSecrets{}), channelAuditView(row, stored.with(sent), sent)); len(changes) > 0 {
		action := audit.ActionUpdated
		s.noteSetting(ctx, action, channelResource(row), nil, changes...)
	} else {
		s.noChange(ctx)
	}
	hasToken := false
	switch row.Kind {
	case notify.KindNtfy:
		hasToken = items[secretToken] != ""
	case notify.KindEmail:
		hasToken = items[secretPassword] != ""
	}
	return channelView(row, hasToken), nil
}

// checkPatchFields refuses a patch that names a field of another kind than the
// channel's, naming it, and a token or user key set to nothing where the kind
// can't work without it.
func checkPatchFields(kind string, p NotificationChannelPatch) error {
	present := map[string]bool{
		"url": p.URL != nil, "token": p.Token != nil, "password": p.Password != nil, "userKey": p.UserKey != nil,
		"email": p.Email != nil, "telegram": p.Telegram != nil, "gotify": p.Gotify != nil, "pushover": p.Pushover != nil,
	}
	if err := checkFields(kind, present, false); err != nil {
		return err
	}
	switch {
	case p.Token != nil && *p.Token == "" && kind != notify.KindNtfy:
		return app.NewFieldError("token", "is required for %s channel", fieldKindOf(kind))
	case p.UserKey != nil && *p.UserKey == "":
		return app.NewFieldError("userKey", "is required for a Pushover channel")
	}
	return nil
}

// DeleteNotificationChannel removes a channel, its secrets and its deliveries.
// An unknown channel is store.ErrNotFound.
func (s *Service) DeleteNotificationChannel(ctx context.Context, id string) error {
	row, err := s.store.GetNotificationChannel(ctx, id)
	if err != nil {
		return err
	}
	// The secret first, so a failure leaves the channel listed and the delete
	// can be tried again.
	if err := s.deployer.DeleteNotificationSecret(ctx, id); err != nil {
		return err
	}
	if err := s.store.DeleteNotificationChannel(ctx, id); err != nil {
		return err
	}
	s.noteSetting(ctx, audit.ActionDeleted, channelResource(row), nil)
	return nil
}

// RotateNotificationSecret makes a new signing secret for a webhook channel and
// returns it, this once; the old one stops working at once. A channel of
// another kind is ErrNotAWebhook, an unknown one store.ErrNotFound.
func (s *Service) RotateNotificationSecret(ctx context.Context, id string) (string, error) {
	row, err := s.store.GetNotificationChannel(ctx, id)
	if err != nil {
		return "", err
	}
	if row.Kind != notify.KindWebhook {
		return "", ErrNotAWebhook
	}
	signing, err := newSigningSecret()
	if err != nil {
		return "", err
	}
	if err := s.deployer.SaveNotificationSecret(ctx, id, map[string]string{secretSigningSecret: signing}); err != nil {
		return "", err
	}
	row.UpdatedAt = time.Now().UTC()
	if err := s.store.SaveNotificationChannel(ctx, row); err != nil {
		return "", err
	}
	s.noteSetting(ctx, audit.ActionRotated, channelResource(row), nil)
	return signing, nil
}

// TestNotificationChannel sends a sample message to a channel at once, records
// the delivery (sent, or failed with the reason) and returns it. A receiver
// that refuses the message is an outcome, not an error. A paused channel can
// be tested too. An unknown channel is store.ErrNotFound.
func (s *Service) TestNotificationChannel(ctx context.Context, id string) (store.Delivery, error) {
	row, err := s.store.GetNotificationChannel(ctx, id)
	if err != nil {
		return store.Delivery{}, err
	}
	ch, err := s.notifyChannel(ctx, row)
	if err != nil {
		return store.Delivery{}, err
	}

	now := time.Now().UTC()
	ev := notify.Event{
		Type:  notify.EventTest,
		Title: "Test message from Caravana",
		Text:  fmt.Sprintf("If you can read this, the channel %q is set up.", row.Name),
		At:    now,
	}
	if s.PublicURL() != "" {
		ev.URL = s.PublicURL() + "/settings/notifications"
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return store.Delivery{}, fmt.Errorf("encode the test message: %w", err)
	}
	deliveryID, err := newID("ndl_")
	if err != nil {
		return store.Delivery{}, err
	}

	d := store.Delivery{
		ID: deliveryID, ChannelID: row.ID, EventType: ev.Type, Title: ev.Title, Payload: string(payload),
		Status: store.DeliverySent, Attempts: 1, NextAt: now, CreatedAt: now,
	}
	// notify's errors never hold the address or a secret, so this is safe to store.
	if err := notify.Deliver(ctx, s.notifyClient, ch, ev, deliveryID, now); err != nil {
		d.Status, d.Error = store.DeliveryFailed, err.Error()
	}
	finished := time.Now().UTC()
	d.FinishedAt = &finished
	if err := s.store.EnqueueDelivery(ctx, d); err != nil {
		return store.Delivery{}, err
	}
	s.noteSetting(ctx, audit.ActionTested, channelResource(row), nil)
	if err := s.store.PruneDeliveries(ctx, row.ID, recentDeliveries); err != nil {
		s.log.Warn("prune notification deliveries", "channel", row.ID, "error", err)
	}
	return d, nil
}

// NotificationDeliveries returns the last 20 deliveries of a channel, newest
// first. An unknown channel is store.ErrNotFound.
func (s *Service) NotificationDeliveries(ctx context.Context, id string) ([]store.Delivery, error) {
	if _, err := s.store.GetNotificationChannel(ctx, id); err != nil {
		return nil, err
	}
	return s.store.ListDeliveries(ctx, id, recentDeliveries)
}

// notifyChannel reads a channel's secrets and returns what notify needs to
// send to it. The secrets are held only for the call.
func (s *Service) notifyChannel(ctx context.Context, row store.NotificationChannel) (notify.Channel, error) {
	items, err := s.deployer.NotificationSecret(ctx, row.ID)
	if err != nil {
		return notify.Channel{}, err
	}
	if err := s.moveNtfyTopic(ctx, &row, items); err != nil {
		return notify.Channel{}, err
	}
	ch := notify.Channel{Kind: row.Kind, Address: row.Address}
	settings := decodeSettings(row.Settings)
	switch row.Kind {
	case notify.KindEmail:
		e := settings.Email
		if e == nil {
			return notify.Channel{}, fmt.Errorf("the mail settings of channel %q are missing", row.Name)
		}
		// No password is fine: not every server asks for a login.
		ch.Address = ""
		ch.Secret = items[secretPassword]
		ch.SMTP = &notify.SMTP{Host: e.Host, Port: e.Port, Security: e.Security, Username: e.Username, From: e.From, To: e.To}
	case notify.KindTelegram:
		t := settings.Telegram
		if t == nil {
			return notify.Channel{}, fmt.Errorf("the settings of channel %q are missing", row.Name)
		}
		if items[secretToken] == "" {
			return notify.Channel{}, fmt.Errorf("the bot token of channel %q is missing from the secret store", row.Name)
		}
		ch.Address = notify.DefaultTelegramAPI
		if t.APIURL != "" {
			ch.Address = t.APIURL
		}
		ch.ChatID = t.ChatID
		ch.Secret = items[secretToken]
	case notify.KindGotify:
		g := settings.Gotify
		if g == nil || items[secretToken] == "" {
			return notify.Channel{}, fmt.Errorf("the settings or the application token of channel %q are missing", row.Name)
		}
		ch.Address, ch.Secret, ch.Priority = g.ServerURL, items[secretToken], g.priority()
	case notify.KindPushover:
		p := settings.Pushover
		if p == nil || items[secretToken] == "" || items[secretUserKey] == "" {
			return notify.Channel{}, fmt.Errorf("the settings, the API token or the user key of channel %q are missing", row.Name)
		}
		ch.Address = s.pushoverAddress()
		ch.Secret, ch.UserKey, ch.Priority = items[secretToken], items[secretUserKey], p.priority()
	case notify.KindSlack, notify.KindDiscord, notify.KindNtfy, notify.KindTeams, notify.KindMattermost:
		if items[secretURL] == "" {
			return notify.Channel{}, fmt.Errorf("the address of channel %q is missing from the secret store", row.Name)
		}
		ch.Address = items[secretURL]
		if row.Kind == notify.KindNtfy {
			ch.Secret = items[secretToken]
		}
	case notify.KindWebhook:
		if items[secretSigningSecret] == "" {
			return notify.Channel{}, fmt.Errorf("the signing secret of channel %q is missing from the secret store", row.Name)
		}
		ch.Secret = items[secretSigningSecret]
	}
	return ch, nil
}

// channelName trims and checks a channel's name.
func channelName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", app.NewFieldError("name", "is required")
	case len(name) > 80:
		return "", app.NewFieldError("name", "is too long: at most 80 characters")
	}
	return name, nil
}

// channelURL checks a channel's address and returns it trimmed. It never
// echoes the address in an error, because a Slack or Discord URL is a secret.
// The address of a webhook is shown in the console, and an ntfy topic may not
// carry a user name and password because the token has its own field.
func channelURL(kind, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", app.NewFieldError("url", "is required")
	}
	u, err := notify.ParseAddress(raw)
	if err != nil {
		return "", app.NewFieldError("url", "must be an absolute http or https URL")
	}
	if kind == notify.KindTeams && u.Scheme != "https" {
		return "", app.NewFieldError("url", "must be an https URL: the one the Workflows webhook trigger gave")
	}
	if u.User != nil && (kind == notify.KindWebhook || kind == notify.KindNtfy) {
		return "", app.NewFieldError("url", "must not hold a user name or password; an ntfy token has its own field")
	}
	return raw, nil
}

// channelEvents checks and normalizes the events a channel wants: at least one,
// all known, no repeats, in the order of NotificationEvents.
func channelEvents(events []string) ([]string, error) {
	for _, e := range events {
		if !slices.Contains(NotificationEvents, e) {
			return nil, app.NewFieldError("events", "has an unknown event; use %s", strings.Join(NotificationEvents, ", "))
		}
	}
	var out []string
	for _, e := range NotificationEvents {
		if slices.Contains(events, e) {
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, app.NewFieldError("events", "needs at least one event")
	}
	return out, nil
}

// shownAddress is what the console lists for a channel's address. A webhook's
// is shown whole. A Slack or Discord incoming-webhook URL is itself the secret,
// so only the host and the start of the path remain. An ntfy topic is the only
// access control of a public topic, so only its host is shown:
//
//	https://hooks.slack.com/services/T000/B000/XXXX → hooks.slack.com/services/T…/••••
//	https://discord.com/api/webhooks/123/abc        → discord.com/api/webhooks/1…/••••
//	https://ntfy.sh/my-topic                        → ntfy.sh/••••
//	https://chat.example.com/hooks/abc123           → chat.example.com/hooks/a…/••••
//	https://prod-12.logic.azure.com:443/workflows/… → prod-12.logic.azure.com:443/••••
//
// A webhook's and a Gotify server's address are shown whole: neither is a secret.
func shownAddress(kind, address string) string {
	if kind == notify.KindWebhook || kind == notify.KindGotify {
		return address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return "••••" // can't happen after channelURL; never show the raw text
	}
	if kind == notify.KindNtfy || kind == notify.KindTeams {
		return u.Host + "/••••"
	}
	path := strings.Trim(u.Path, "/")
	if path == "" {
		return u.Host
	}
	anchor := "services"
	switch kind {
	case notify.KindDiscord:
		anchor = "webhooks"
	case notify.KindMattermost:
		anchor = "hooks"
	}
	segments := strings.Split(path, "/")
	if i := slices.Index(segments, anchor); i >= 0 && i+1 < len(segments) && segments[i+1] != "" {
		first := []rune(segments[i+1])[0] // one character of the next part, to tell channels apart
		return u.Host + "/" + strings.Join(segments[:i+1], "/") + "/" + string(first) + "…/••••"
	}
	return u.Host + "/••••"
}

// wholeURL reports whether address is still a whole URL rather than the masked
// form the row keeps.
func wholeURL(address string) bool {
	_, err := notify.ParseAddress(address)
	return err == nil
}

// carryNtfyTopic moves the topic of an ntfy channel made before the topic was
// a secret, whose row still holds the whole URL, into items (unless the
// variable already has one) and masks the row. It reports whether it moved
// anything; the caller writes the variable and the row.
func carryNtfyTopic(row *store.NotificationChannel, items map[string]string) bool {
	if row.Kind != notify.KindNtfy || !wholeURL(row.Address) {
		return false
	}
	if items[secretURL] == "" {
		items[secretURL] = row.Address
	}
	row.Address = shownAddress(row.Kind, row.Address)
	return true
}

// moveNtfyTopic finishes the move of an ntfy topic into the secret store for
// a channel made before the topic was a secret: the variable gets the url
// item and the row the masked address. A channel already moved, or of
// another kind, is left alone.
func (s *Service) moveNtfyTopic(ctx context.Context, row *store.NotificationChannel, items map[string]string) error {
	if !carryNtfyTopic(row, items) {
		return nil
	}
	if err := s.deployer.SaveNotificationSecret(ctx, row.ID, items); err != nil {
		return err
	}
	return s.store.SaveNotificationChannel(ctx, *row)
}

// newID returns prefix and 12 random hex digits.
func newID(prefix string) (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("make an ID: %w", err)
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

// newSigningSecret returns 32 random bytes in hex, the secret a webhook's
// receiver checks signatures with.
func newSigningSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("make a signing secret: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// defaultNotifyClient is the HTTP client deliveries go through. Send adds the
// 10-second timeout per delivery.
func defaultNotifyClient() *http.Client { return &http.Client{} }
