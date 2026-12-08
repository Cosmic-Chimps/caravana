### Fixed
- **A command whose exec Nomad ends with an error is no longer called "couldn't start".** Nomad sometimes ends
  the exec of Run a command, or of a schedule that runs in the running copy, with an error after the command has
  started. Caravana now reads how the command ended from its result file, as it does when Nomad answers too early:
  a schedule run shows the command's real exit code instead of "could not start", and the command is never run twice.
  An exec Nomad refuses outright is now reported as unconfirmed (`not_started`) after about 15 seconds instead of at once
  as "couldn't start": for a command in a running copy, `failedToStart` and `could_not_start` now mean only a program
  that couldn't start in an image with no shell.
