### Added
- **Updates only by hand** (GitHub issue #50). Install with `--manual-updates` and Caravana is only ever
  updated by running the installer on the server: the Updates page shows that command instead of the
  **Update** button, the API refuses an update with `update_unavailable`, the automatic patch updates
  don't run, and the server's updater refuses every request. `--console-updates` turns it off.

### Security
- **Signed releases.** Every release's `SHA256SUMS` is signed with Caravana's release key
  (`SHA256SUMS.sig`), and every file has a GitHub build provenance attestation. The installer and the
  updater install nothing whose checksums the key didn't sign. The install guide shows how to check a
  release by hand.

### Upgrade
- The updater of an earlier version doesn't check signatures itself; the installer it runs for this
  release fetches the signature and checks it, and the updater this release installs checks every later
  one. A server installed from a build of your own (not a published release) trusts only that build's
  key: run the release's installer on it once.
