### Fixed
- **Stopping a run in a running copy now stops its command.** Stop on a schedule run in the running copy, removing the
  schedule, stopping the app, Caravana stopping, and a closed Run a command request used to end only Caravana's wait:
  Nomad doesn't stop a command when its exec ends, so the command went on in the copy while Caravana said it was
  stopped. Caravana now stops it, with every process it started that stayed with it, as it does at the limit, and
  says "stopped" only when a check finds nothing of it left. When that can't be confirmed, the run fails ("The run
  was stopped, but its command may still be running: Caravana couldn't confirm that it stopped.") and the copy's
  action says "and the command may still be running". A run that Caravana left open when it crashed says the same.
  Caravana waits for these stops when it is stopped normally (up to 45 seconds per command).

### Upgrade
- Stopping or updating Caravana now waits for the commands running in copies to be stopped (45 seconds at most per command, about
  130 seconds for the whole stop).
  Runs and command actions that a Caravana left open when it stopped without settling them are now settled as
  failed, saying the command may still be running: check the copy (for example with `ps` in Run a command).
