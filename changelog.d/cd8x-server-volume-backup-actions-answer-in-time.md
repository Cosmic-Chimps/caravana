### Changed
- API 0.93.5: saving a server's labels, moving work off a server or letting it take work again,
  deleting a leftover volume, Back up now, Restore, Pin, Unpin and a backup destination's test
  answer within a known limit when Nomad stalls, and say what may have changed. A restore that
  can't reach a place its backup may be in has a code of its own,
  `backup_destination_unreachable`.
- Back up now and Restore of a volume, a SQLite file or an OpenSearch index wait 10 seconds for a
  deploy that is going, then say the app is busy. Scheduled backups and restores wait as before.
- A database restore is on the list of restores as soon as it may have started. A backup
  destination's test and a restore that looks for its backup remove their check job after they
  answer.

### Fixed
- Saving a server's labels with Nomad unreachable says the labels are saved and not yet applied,
  instead of failing.
- Deleting a leftover volume again after Nomad didn't answer finishes it, and the activity feed
  says the data may already be gone instead of that nothing was deleted.
