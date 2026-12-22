### Changed
- API 0.93.4: saving or removing credentials, certificates and backup destinations, ordering a certificate again,
  changing a project or its previews' settings, and pinning a backup answer within the limit too. A DNS zone's save
  gives the provider 15 seconds for all the records it changes.

### Fixed
- **Saving a secret no longer hangs, or loses its answer, while Nomad stalls.** Credentials, certificates, team and
  preview passwords, Git access, backup destinations, DNS zones, registries, secret providers, notification channels,
  pinning a backup and a domain's **Try again** now wait at most 10 seconds for Nomad and then say what may have
  happened and what to do. When Nomad took a new password without answering, it is shown; when it didn't or can't be
  told, the old password stays and Caravana keeps writing it back until Nomad takes it. A certificate or a
  notification channel that wasn't saved has what was written of it removed afterwards.
- **A Nomad that answers with an error is no longer called unreachable.** Adding or removing a server, the console's
  address, a DNS zone's test, a domain's **Try again**, Git access and Restart say "Nomad answered with an error" and
  what it said. Removing a registry, a DNS zone, a secret provider or a notification channel says what is still listed.
