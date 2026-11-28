### Added
- **Four more kinds of notification channel**: Microsoft Teams (a Workflows webhook), Mattermost (an
  incoming webhook), Gotify and Pushover, beside ntfy, Slack, Discord, webhook, email and Telegram. They
  use the same queue, retries, delivery history, Send a test, Pause, Edit and Remove. Gotify and Pushover
  have a priority for what needs you (the calm messages are sent quieter); tokens and keys are kept in
  Nomad's secret store and never shown again.
