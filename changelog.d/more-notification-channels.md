### Added
- **Four more kinds of notification channel**: Microsoft Teams (a Workflows webhook), Mattermost (an
  incoming webhook), Gotify and Pushover, beside ntfy, Slack, Discord, webhook, email and Telegram. They
  use the same queue, retries, delivery history, Send a test, Pause, Edit and Remove. Gotify and Pushover
  have a priority for what needs you (the calm messages are sent quieter); tokens and keys are kept in
  Nomad's secret store and never shown again.
- **Server load alerts**: a server whose CPU or memory stays at or above 90 % for 10 minutes is now an
  item on the needs-you list (`server_cpu_high`, `server_memory_high`, a warning, one per server), told to
  your channels as "opened" and "resolved" like the disk. The limits (50 to 99 %) are set in Settings ›
  Notifications › Server load, or with `PUT /v1/alerts/settings`.
