### Added
- **A service can have longer than 3 minutes to pass its first health check** (GitHub issue #53). An app that runs
  database migrations when it starts used to be marked unhealthy after 3 minutes and its first deploy failed. A service
  now has a start period, from 30 seconds to 30 minutes: **Configure › Services** has **Allow up to … minutes before
  the first check**, the API has `health.startPeriod`, and a Compose file's `healthcheck.start_period` is used when it
  is more than 3 minutes. The rollout's progress deadline grows with it. A service that doesn't set one is deployed
  exactly as before.
