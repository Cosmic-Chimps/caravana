# Notifications

Caravana tells you when something needs you, so you don't have to keep the console open. You add one or more **channels**; each one receives the events you tick.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/settings-notifications-dark.png">
  <img alt="The Channels list of Settings, Notifications: a Gotify channel, an ntfy channel and a Microsoft Teams channel, each with its masked address, what it sends, when it last sent, and its Send a test, Pause, Edit and Remove buttons." src="../../images/settings-notifications-light.png" width="640">
</picture>

## What is sent

- **Problems (opened and resolved).** Every item of the [needs-you list](monitoring.md#the-needs-you-list) is sent once when it appears ("opened") and once when it goes away ("resolved"). A disk that goes from warning to failed sends one more message ("worsened"). The console sums up all the [image findings](monitoring.md#image-findings) in one row, but a channel is not told about the row: it gets one message for each app, service and package the row raises: a fixable vulnerability in a service that has an offered update (a newer image that fixes at least one of its critical or high findings; see [Keep images current](image-updates.md)), or a known exploited one. Findings with neither are not sent. A domain whose certificate the issuer refused is one of the items (kind `domain_cert_refused`). A finding in an image Caravana pins itself is one message for the image, not for each app: see [Caravana's own images](../../image-scanning.md#caravanas-own-images).
- **Failed deploys** and **Successful deploys.** Each deployment that ends is one message, with the outcome (healthy, failed, reverted, superseded) and what started it (an automatic image update reads "started by image updates"). If the deploy came from CI, the message says which commit, branch and run.
- **A new Caravana release.** When a newer release is out, every channel that isn't paused gets one message ("caravana 0.16.0 is out. You run 0.15.0."), whatever it has ticked.
- **A test**, when you ask for one.

A channel gets only the events ticked in its form: **Problems (opened and resolved)**, **Failed deploys**, **Successful deploys**. A message never contains a secret value or a command's output.

## Channels

Open **Settings › Notifications** and use **Add a channel**. Choose a **Kind**, give it a **Name** (for example `phone`) and tick what it should **Send**.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/settings-notifications-add-dark.png">
  <img alt="The Add a channel form with Kind set to Gotify: Name, Server, Application token, Priority at 8 high (default), the Send checkboxes with Problems (opened and resolved) and Failed deploys ticked, and the Add channel button." src="../../images/settings-notifications-add-light.png" width="640">
</picture>

| Kind | What you enter | What you get |
| --- | --- | --- |
| **ntfy** | **URL**: the topic URL, like `https://ntfy.sh/my-topic`. **ntfy access token**: only for a protected topic. | A push message with a title, a priority and a link to the console when Caravana knows its address. |
| **Slack** | **URL**: an incoming webhook URL from Slack. | A short text message. |
| **Discord** | **URL**: a Discord webhook URL. | A short text message. |
| **Webhook** | **URL**: where Caravana posts signed JSON. | The event as JSON, signed. See below. |
| **Email** | **Mail server** and **Port**, **Security**, **User name** and **Password** if the server needs a login, **From** (one address) and **To** (one to ten addresses, separated by commas, spaces or line breaks). | A message with a plain-text part and an HTML part. |
| **Telegram** | **Chat ID** (a number like `-1001234567890`, or a public channel's `@name`) and **Bot token** (the one BotFather gave). **Bot API server** only if you run your own. | A plain-text message. |
| **Microsoft Teams** | **URL**: the address of a Workflows flow that starts with "When a Teams webhook request is received" and posts to a channel. In Teams, open the channel's **More options (…)**, choose **Workflows** and pick the template **Send webhook alerts to a channel** (Microsoft's name for it as of writing). It is an `https` address. | A card with a bold title, the text and an **Open in Caravana** button when Caravana knows its address. |
| **Mattermost** | **URL**: an incoming webhook URL (in Mattermost, **Integrations › Incoming Webhooks**). | A short text message with the title in bold. |
| **Gotify** | **Server**: your Gotify server's address, with its path if it has one, like `https://example.com/gotify`. **Application token**: the token of an application you made in Gotify. **Priority**, from 0 to 10 (8 by default). | A push message; tapping it opens the console when Caravana knows its address. |
| **Pushover** | **User or group key** (on your Pushover dashboard) and **API token** (the token of an application you made on pushover.net), both 30 letters and digits. **Priority**, from -2 to 1 (1 by default). | A push message with an **Open in Caravana** link when Caravana knows its address. |

For email, **Security** is **STARTTLS (port 587)**, **TLS (port 465)** or **None, for a mail server on this host**. A login is only sent over TLS or to a server on the same host, and **None** is accepted only for a mail server on this host (localhost or a loopback address).

### Priorities of Gotify and Pushover

The **Priority** you choose is the one used for what needs you: problems (opened or worsened), failed deploys and the test message. Resolved problems, successful deploys and new releases are sent at 4 or lower on Gotify (a sound, but no pop-up or vibration on Android) and at 0 or lower on Pushover (normal: silent during your quiet hours). Pushover's priority 2 (emergency) is not offered: it needs a retry and an expiry that Caravana doesn't send. For Pushover, Caravana cuts a title to 250 characters and a message to 1,024, Pushover's limits, and leaves out a link longer than 512.

A Slack, Discord, Teams or Mattermost URL, an ntfy topic, tokens, a Pushover user key and passwords are secrets: Caravana stores them in Nomad's secret store, never shows them again, and an empty field in Edit keeps the saved one. A Pushover channel shows only the start and end of its user key (`user u…4f2a`) and a Teams channel only the host of its URL. A webhook's address and a Gotify server's address are shown in full.

## Send a test

Choose **Send a test** on a channel's row. It sends a message of type `test` to that channel only, and the row shows "sent" or "failed" with the reason. Do this after adding a channel to know the address and the secret work.

## Pause, edit, remove

- **Pause** stops messages to a channel without removing it; **Resume** brings them back. Messages waiting for a paused channel are dropped, not sent later.
- **Edit** changes the name, address and events. Leave a secret field empty to keep it.
- **Remove** deletes the channel and its delivery history.

## Recent deliveries and retries

Each row has **Recent deliveries**: the last 20 messages sent to that channel and how each ended. Sending has a 10-second limit and any 2xx answer counts as delivered. A message that fails is tried again after 30 seconds, then after 2 minutes, then marked failed with the reason; the row then says "Messages to this channel aren't getting through." A slow receiver doesn't delay other channels, and a message waiting for retry survives a restart of Caravana.

## The signed webhook

A **Webhook** channel receives `POST <url>` with `Content-Type: application/json` and three headers:

| Header | Value |
| --- | --- |
| `Caravana-Event` | the event's type: `problem.opened`, `problem.worsened`, `problem.resolved`, `deploy.succeeded`, `deploy.failed`, `caravana.release` or `test` |
| `Caravana-Delivery` | the delivery's ID. A retry sends the same one. |
| `Caravana-Signature` | `t=<unix seconds>,v1=<hex>` |

`v1` is the HMAC-SHA256, using the channel's **signing secret**, of the text `<t>.<raw body>`. Caravana makes the signing secret (64 hex characters) when you add the channel and shows it **once**; copy it then. **New signing secret** (under Edit) replaces it; the old one stops working at once.

To check a message, compute the HMAC over the raw body bytes (before any JSON parsing), compare it with each `v1` in constant time, and refuse a `t` more than 5 minutes from your clock, so a captured message can't be replayed. For example, in Python:

```python
import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.split("=", 1) for p in header.split(","))
    t = int(parts["t"])
    if abs(time.time() - t) > tolerance:
        return False
    expected = hmac.new(secret.encode(), f"{t}.".encode() + body, hashlib.sha256).hexdigest()
    return hmac.compare_digest(expected, parts["v1"])
```

The body is one JSON object. Some fields are always there: `id`, `type`, `title`, `text` and `at`. Others appear when they apply. A deploy event looks like this:

```json
{
  "id": "ndl_3f9a1c2b4d5e",
  "type": "deploy.failed",
  "app": "shop--staging--web",
  "project": "shop",
  "environment": "staging",
  "appName": "web",
  "title": "shop--staging--web: deploy v8 was reverted",
  "text": "shop--staging--web's deploy v8 was reverted, started by its webhook.",
  "deployment": "9f2c41b7a0d3",
  "version": 8,
  "outcome": "reverted",
  "trigger": "webhook",
  "url": "https://caravana.example.com/apps/shop--staging--web/deployments#deployment-9f2c41b7a0d3",
  "at": "2026-11-26T09:30:00Z"
}
```

`title` and `text` are the console's own wording. A `detail` field, when there is one, is the raw reason (the registry's or Nomad's message). (The body is sent as a single line; it is laid out here to read.) For a problem, `kind` is the needs-you kind (`deploy_failed`, `backup_failed`, `disk_nearly_full` and so on) and some kinds add their own fields (`schedule` and `exitCode`, `domain` (also for `domain_cert_refused`, with `acmeProblem` and, for a rate limit, `retryAfter`), `server`, `mount`, `destination`, `threshold`, and others). Receivers should accept kinds and fields they don't know. The full list is the `NotificationEvent` schema in [`api/openapi.yaml`](https://github.com/Cosmic-Chimps/caravana/blob/main/api/openapi.yaml).

## Server load

A server whose CPU or memory stays near its limit is a problem on the [needs-you list](monitoring.md#the-needs-you-list), so a channel with **Problems (opened and resolved)** ticked is told about it: "The CPU on one has been at 94% for 12 minutes (limit 90%)." It is a warning, and one item is open at a time for each server and each of CPU and memory.

Under the channels, **Server load** sets the limits: **CPU** and **Memory**, each from 50 to 99 percent (90 by default), then **Save limits**. There is no switch to turn them off; 99 is the quietest. Memory is what the operating system counts as in use, once free, buffer and cache memory are taken out.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/settings-notifications-load-dark.png">
  <img alt="The Server load section of Settings, Notifications: CPU at 90 percent and Memory at 90 percent, each with its range of 50 to 99, and the Save limits button." src="../../images/settings-notifications-load-light.png" width="640">
</picture>

- The item opens when the readings have been at or above the limit for 10 minutes, with none under it in between. If Caravana or its sampler was down for more than 3 minutes, the 10 minutes start again.
- It stays open while the readings are at or above the limit less 5 points, and closes at the first reading under that. A load that wobbles around the line sends one "opened", not many.
- A server whose readings are older than 5 minutes isn't judged: its item is neither opened nor resolved.

A change of the limits applies at the next check; there is nothing to restart. Only admins can change them. The same limits are `GET` and `PUT /v1/alerts/settings`.

## Timing, and links in messages

- Caravana checks the needs-you list every 30 seconds. The first check comes 30 seconds after it starts.
- A problem that goes away is "resolved" only after it has stayed away for a while, so a problem that flaps sends one "opened" and not many. The default is 5 minutes (`CARAVANA_NOTIFY_RESOLVE_AFTER`, at least 10 seconds).
- If more than 10 problems open (or resolve) in one check, each channel gets one summary message instead.
- Messages link to the console when Caravana knows its address: `CARAVANA_PUBLIC_URL` (the installer sets it from the console's domain). On a host installed before that setting existed, rerun the installer to get it. Without it messages have no link. See [Settings](../reference/settings.md).

## See also

- [Monitoring and the needs-you list](monitoring.md)
- [Schedules](schedules.md) and [Backups](backups.md): their failures are problems too.
