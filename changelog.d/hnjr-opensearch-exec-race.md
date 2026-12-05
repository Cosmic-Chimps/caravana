### Fixed
- **OpenSearch backups and restores no longer report success when their command never ran.** Nomad sometimes says a
  command in the container ended before it started, with no output at all. Caravana used to take that for a good
  snapshot or restore, so a backup could end with no snapshot to upload and a restore could restore nothing. It now asks
  again, up to five times, and says "no answer from the container" when it never gets one.
