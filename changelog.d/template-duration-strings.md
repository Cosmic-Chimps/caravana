### Changed
- **Template health checks take readable durations.** A catalog template's `health` may write
  `interval`, `timeout` and `startPeriod` as duration strings such as `"30s"` or `"10m"`, as well as
  the nanoseconds it took before. `caravana template bundle` still writes nanoseconds, so a catalog
  bundled from strings is read by older Caravana releases too.
