### Fixed
- **A new reading of the host's files no longer shows a needed reboot without who installed it.** Caravana stored
  the reboot before the apt run that caused it, so for a moment the Updates page could show the reboot without
  "Installed by …".
