### Fixed
- **A command that runs past its limit is now stopped.** Run a command (after a minute) and a schedule that runs in a
  copy (at its "Stop after") used to leave the command running in the copy while saying it was stopped: Nomad doesn't
  stop a command when its time runs out. Caravana now stops it, and every process it started that stayed with it (a
  daemon that detaches itself into a session of its own is not stopped), and says "stopped" only when a check finds
  nothing of it left. When that can't be proven, the result says the command "didn't finish in
  time and may still be running: Caravana couldn't confirm that it stopped", and a schedule run in that state is a
  failed run. `runCommand` answers `stopped` (API 0.89.0).
- **Run a command's answer arrives when the command takes more than 30 seconds.** The server cut every answer at 30
  seconds, so a command that ran longer (up to its one-minute limit) answered nothing, in the console and through the
  API.
