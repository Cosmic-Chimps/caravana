# More channels and server load alerts (branch `alta/lush-magpie-n32v`)

More channels and server load alerts (CodeAlta task `pntg`, worktree branch `alta/lush-magpie-n32v`). Migrations 0050
and 0051, API 0.72.0, no new module, no policy change.
- Channels: `teams` (a Workflows webhook, one Adaptive Card), `mattermost` (`renderChat` with `**`), `gotify` (POST
  `<server>/message`, the app token in `X-Gotify-Key`, never the query) and `pushover` (form post to
  `<DefaultPushoverAPI>/1/messages.json`, `Service.SetPushoverAPI` for tests). Gotify (0–10, default 8) and Pushover
  (−2..1, default 1; 2 refused) take the channel's priority for problems, failed deploys and the test, and at most 4 / 0
  for the calm events. Secrets in `caravana/notifications/<id>`: `url` (Teams, Mattermost; masked like Slack), `token`,
  `user_key`; `Deliver` blanks the token and the user key from errors, and `answerSuffix` blanks a receiver's echo of one
  path segment or query value of the address. Migration 0050 rebuilds only `notification_channels`, with foreign keys
  off (as 0048), so deliveries and pre-054 orphans are untouched. `kindFields` is the one table of which fields a kind takes.
- Load alerts: `server_cpu_high` and `server_memory_high`, warnings derived on every read from the minute host rows like
  `disk_nearly_full`: the pure `metrics.LoadRun` opens after 10 minutes at or above the threshold (a gap over 3 minutes
  breaks a run not yet open; counted in time, not samples) and closes at the first sample below threshold − 5. CPU is
  used/total MHz, memory used/total MB (the OS's used, without cache). `judgeHosts` is the freshness both kinds share
  (`Attention.DisksUnknown`/`DisksUnjudged` cover the load kinds too); the key is `kind|||<slot>` ("" for the server
  Caravana runs on), so it doesn't move when a second server joins. `notify.Event.Threshold`; one wording,
  `notify.LoadTail` through `ProblemParts`. Thresholds in `server_load_settings` (cpu/memory 50–99, default 90),
  `GET/PUT /v1/alerts/settings` (admin), Settings › Notifications › Server load (`POST
  /settings/notifications/alerts`).
