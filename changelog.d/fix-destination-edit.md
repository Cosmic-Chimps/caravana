### Fixed
- **A connection's Edit form fits its box.** Editing a backup destination, a secret provider or a DNS zone opened a
  narrow box whose inputs were squeezed to a sliver beside their labels. The labels now sit above full-width inputs.
- **Backup jobs take a destination's new settings without a save.** At each start Caravana points every service's
  backup job at its destination again, writing only what changed. A release that changes how a destination is reached
  (such as the Google Cloud Storage fix) now reaches the scheduled backups already deployed, with no need to open
  Settings › Backup storage and save.
