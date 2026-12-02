### Added
- **Caravana backs itself up, and a backup can be restored.** Every day (03:00 UTC by default) Caravana writes its
  database and the Nomad Variables it owns (your apps' secret values, registry, notification, DNS and destination
  credentials, uploaded certificates) into one encrypted file in your default backup destination, and keeps the newest
  14. The file is encrypted to a **recovery key** you make once in Operator › Caravana backup; Caravana keeps only its
  public half, so neither the bucket nor the server can read a backup, and the key is shown once. A failed backup, no
  recovery key and no good backup for 48 hours reach the needs-you list and your notification channels.
- **`caravana admin restore`** restores such a backup on a host before Caravana starts (`--list`, `--latest`,
  `--object`, `--replace`), and the installer's **`--restore`** does it on a new server. It reads and checks the whole
  file before it writes anything. Caravana then redeploys every app one at a time, and Operator › Caravana backup shows
  the restore and restores each service's newest backup in one step. Starting an app whose job Nomad no longer has
  deploys its last version again. See "Backing up Caravana" in the guide.

### Upgrade
- Make the recovery key in Operator › Caravana backup, and keep it off the server: nothing is backed up until it
  exists.
