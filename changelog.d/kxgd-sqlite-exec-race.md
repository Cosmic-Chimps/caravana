### Fixed
- **SQLite backups and restores follow a command Nomad answered before it ran.** Nomad sometimes reports that a command
  in the container ended before it started, while it in fact runs on with its output lost. A SQLite backup could then fail with
  "the size of the copy is unreadable" or "the object of the backup is unreadable" although the upload went on, and a
  restore's staging step could be taken for a success without having run. These steps now follow the command in its result
  file until it ends (an upload until its old backups are removed too), run it again only when it never started or
  never got the destination's credentials, and say "no answer from the container" when it never gives one.
