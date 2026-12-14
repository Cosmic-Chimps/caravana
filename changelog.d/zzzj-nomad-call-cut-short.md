### Fixed
- **A Nomad call that ran out of time no longer says that Nomad is unreachable.** When Nomad doesn't answer before a
  deploy's or a request's time is up, the error now says that Nomad at its address didn't answer in time, and a call
  cancelled because its page was closed or Caravana stopped says it was cancelled. "Nomad is unreachable" is kept for
  a Nomad that can't be connected to. Both are still answered and recorded as Nomad being unavailable, as before. So a
  Run a command whose call to Nomad was cancelled now ends "cancelled", and a self-backup that reaches its time limit
  while it reads Nomad says that it took too long and was stopped.
