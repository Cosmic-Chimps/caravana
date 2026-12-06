### Fixed
- **An OpenSearch backup whose upload Nomad answered early now records what retention did.** The upload printed the backup's
  name before it removed the old backups, and a backup that followed the command in its result file stopped reading there, so
  the backups that retention deleted stayed listed and its warning was lost. The upload now ends with a line of its own after
  retention, and a backup is taken as uploaded only once that line is read.
