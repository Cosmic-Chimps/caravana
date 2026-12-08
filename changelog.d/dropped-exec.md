### Fixed
- **A command whose exec Nomad ends with an error is no longer called "couldn't start".** Nomad sometimes ends
  the exec of Run a command, or of a schedule that runs in the running copy, with an error after the command has
  started. Caravana now reads how the command ended from its result file, as it does when Nomad answers too early:
  a schedule run shows the command's real exit code instead of "could not start", and the command is never run twice.
