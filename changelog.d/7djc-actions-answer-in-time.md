### Changed
- API 0.93.3: the description says that a write that asks Nomad answers within the limit too.
- Saving an app that no longer builds from a repository waits at most 3 seconds for its build cache to be deleted. If a
  build is still stopping, the save warns and the cache is deleted with the app.

### Fixed
- **An action no longer hangs, or loses its answer, while Nomad stalls.** A button or an API write that asks Nomad
  now waits at most 10 seconds for it, in total, and then answers: the deploy didn't start, the app wasn't
  restarted, the command wasn't run, a server can't be removed or joined, the console's address can't be changed,
  or a secret provider, a notification channel or a DNS zone wasn't tested, each with "Nomad didn't answer in time". Stop, Start, deploy
  and Run now still run to their end on their own time, with what was already spent waiting taken off. Servers'
  reports no longer queue behind each other when Nomad stalls. A secret provider's test now gives the provider 15
  seconds (30 before), and so does a DNS zone's test. Saving credentials and certificates, a domain's **Try
  again**, changing a server's labels or moving its work, and backups and restores still wait as long as before.
- A deploy that used all its time on a stalled Nomad now answers before the server's 30 s limit: putting the old
  secrets back could add 10 seconds after it, and now ends at most 3 seconds past the deploy's time.
- A DNS zone's Test no longer says Cloudflare could not be reached when it was Nomad that didn't give the zone's
  token; nothing is stored as that test's result.
