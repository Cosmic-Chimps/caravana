### Fixed
- **OpenSearch backups and restores no longer report success for a command that never gave an answer.** Nomad sometimes
  reports that a command in the container ended before it started, while it in fact runs on with its output lost.
  Caravana took that for a good snapshot or restore, so a backup could end with no snapshot to upload and a restore
  could restore nothing. It now follows such a step in its result file until it ends, runs a step again only when it
  never started, and says "no answer from the container" when it never gets one.
  Nomad can also start such a command without the input Caravana sends it (the backup destination's credentials or the
  cluster's login), which made a restore fail with a false error about the destination. Each of these steps now checks that
  its input arrived, before it changes anything, and is run again instead of failing when it did not.
