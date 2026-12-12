### Fixed
- **A command whose wrapper never got its input is now stopped, and Caravana says so.** When Nomad started a
  command's wrapper without delivering its input, the wrapper waited past the limit and Caravana could neither
  stop it nor prove anything: the run said it "may still be running" and the wrapper stayed in the copy. The
  wrapper now marks itself before it waits, and Caravana stops it and finds none of it left. The command itself
  never ran, and is still never run twice.
- **A copy that Nomad lost, or that is still pending, no longer proves a command stopped.** Caravana took any copy
  that wasn't running as "nothing of the command is left" and called the command stopped, though a lost copy's
  container can still run on a server Nomad can't reach. Only a copy that is gone, or whose allocation completed or
  failed, counts now; otherwise the run says the command may still be running.

### Changed
- **Run a command answers 503 `stopping` while Caravana is stopping, not 500.** A command asked for as Caravana goes
  down, or one that was running when it did, gets the code `stopping`, with words that say whether the command was
  never run or was stopped as Caravana went down. Only a command that was never run gets a `Retry-After` of 30
  seconds: one that was cut short ran, so check its recent actions before asking for it again. The console's Run a
  command says the same, with the same header. API 0.90.0.
- **A copy's ID in the needs-you list is set in the mono face** where a failed schedule's run names it ("its command
  in copy 1a2b3c4d didn't finish in …"), as the other names in those sentences are. The words are unchanged.

### Upgrade
- **The installer rewrites Caravana's systemd unit with a longer stop timeout.** A clean stop can take up to about
  130 seconds while Caravana stops the commands it runs in copies and settles their runs, past systemd's default of
  90 seconds, so systemd killed Caravana before the runs were settled. The unit now has `TimeoutStopSec=150`; rerunning
  the installer writes it and reloads systemd, nothing else is needed.
