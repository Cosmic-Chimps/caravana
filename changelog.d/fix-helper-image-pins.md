### Security
- **A newer rclone helper image.** The rclone image that backs up databases and volumes, copies backups and downloads
  static sites is now rclone 1.76.0 on Alpine 3.24.4 (it was rclone 1.71.2 on Alpine 3.22.2). It drops 130 fixable high
  or critical vulnerabilities: all of its Go code's and musl's, and most of zlib's and OpenSSL's. The SQLite image of
  SQLite file backups moves to the newest `alpine/sqlite`, on Alpine 3.24.4. Both still have zlib's and OpenSSL's newest
  advisories: Alpine has fixed packages, but neither image has been rebuilt with them yet. Both run on amd64 and arm64.

### Upgrade
- An app takes the new helper images at its next deploy: the services that run one (a volume, a SQLite or OpenSearch
  backup, a static site) get new copies once then, and the others keep running. The timed PostgreSQL, MySQL and MongoDB
  backups also move at the app's next deploy; restores, backup copies and destination checks use the new rclone at once.
