### Added
- **A newer version of a pinned image is told, even with version checks off.** When a service runs a
  version tag such as `2.5.12` and its newer versions are off, the daily image check (and Check now)
  still looks at the registry and the Security tab says when a newer patch (`2.5.13`) or a newer minor
  (`2.6.1`) is out, with a link to turn newer versions on for that service. It is only a hint: that
  version is not scanned, not offered as an update and not listed under Needs you. The API shows it as
  `newerVersion` on the app's scan and on its image updates.
