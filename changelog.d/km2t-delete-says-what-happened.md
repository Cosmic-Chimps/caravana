### Fixed
- **Delete says what happened.** A delete that stopped partway, after Nomad had already taken the app's job or
  volumes, no longer says nothing was deleted. It says the delete didn't finish and that the app's copies may
  already be gone, and a second Delete finishes it.
- **Delete finishes even if you leave the page, within a limit.** Once Delete holds the app, it runs for at most
  20 seconds on its own, whether or not the page is still open. It says "Nomad didn't answer in time" when Nomad
  stalled, and when a deploy, a volume backup or another action of the app still runs after a 5-second wait, it
  says the app is busy and deletes nothing. API 0.93.0: `DELETE /v1/apps/{id}` answers 409 `app_busy` in that case,
  and its 502 can leave part of the app gone.
- **Files says when Nomad refused to read a copy's files.** A Nomad policy without the `read-fs` capability now
  shows its own message, apart from "Nomad can't be reached."
- **Stop and Start say when Nomad didn't answer in time.** A Nomad that stalled past Caravana's limit is no longer
  reported as one that couldn't be reached.
