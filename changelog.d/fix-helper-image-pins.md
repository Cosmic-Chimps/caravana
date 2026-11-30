### Security
- **A newer rclone helper image.** The rclone image that backs up databases and volumes, copies backups and downloads
  static sites is now rclone 1.76.0 on Alpine 3.24.4 (it was rclone 1.71.2 on Alpine 3.22.2). Its fixable high or
  critical vulnerabilities go from 139 to 9: all of its Go code's and musl's are gone, and most of zlib's and OpenSSL's.
  The 9 left are zlib's and OpenSSL's newest advisories: Alpine has fixed packages, but no rclone image has them yet.
- **The SQLite helper image moves to the newest `alpine/sqlite`** (Alpine 3.24.4), which fixes none of its 9 fixable
  vulnerabilities: it has the same zlib and OpenSSL as before, and no `alpine/sqlite` image has the fixed packages yet.
  Both images run on amd64 and arm64.

### Upgrade
- An app takes the new helper images at its next deploy: the services that run one (a volume, a SQLite or OpenSearch
  backup, a static site) get new copies once then, and the others keep running. The timed PostgreSQL, MySQL and MongoDB
  backups also move at the app's next deploy; restores, backup copies and destination checks use the new rclone at once.
