### Fixed
- **Backups to Google Cloud Storage work.** A backup destination at `storage.googleapis.com` failed every Test and
  every backup with "SignatureDoesNotMatch" or "Forbidden", whatever the key's rights: Google rewrites a header after
  rclone signs the request. Caravana now gives rclone its Google Cloud Storage settings for that endpoint. Other
  S3-compatible destinations are unchanged.

### Upgrade
- After updating, open Settings › Backup storage and save each Google Cloud Storage destination once (the secret
  key can stay empty), so the scheduled backup jobs already deployed get the new settings. Test works at once.
