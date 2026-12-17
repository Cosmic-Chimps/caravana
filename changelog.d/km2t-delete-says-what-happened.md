### Changed
- **Delete and Close preview say when a volume backup, a restore or another action still holds the app.** Delete
  now waits up to 35 seconds for the app to be free, long enough for a deploy to end. If a volume backup, a restore
  or another action of the app still holds it after that, Delete deletes nothing and says the app is busy (409
  `app_busy` over the API). Close preview says the same about an app of the preview: the apps before it are already
  deleted, and closing again finishes it. The archives of a deleted static site are deleted in the background, after
  Delete answers.

### Fixed
- **Delete says what happened.** A delete that stopped partway, after Nomad had already taken the app's job or
  volumes, no longer says nothing was deleted. It says the delete didn't finish and that the app's copies may
  already be gone, and a second Delete finishes it.
- **Delete waits out a deploy, then finishes on its own within a limit.** Once Delete holds the app, it runs on its
  own whether or not the page is still open, for at most 15 seconds, plus the time the app's copies with volumes take
  to stop (at most 35 seconds) and 5 seconds for the steps that only log. It says "Nomad didn't answer in time" when
  Nomad stalled. API 0.93.0: `DELETE /v1/apps/{id}` can answer 409 `app_busy` (nothing touched), 502 (part of the app
  may be gone) and 503 `stopping` (Caravana stopped while the delete waited for the app, nothing touched).
- **Close preview keeps its answer past the 30 second write timeout.** A preview whose apps wait out a deploy
  or take long to stop now gets its answer out, instead of a dropped connection.
- **Close preview says when Caravana is stopping.** Caravana stopping before a close has deleted every app is answered
  503 `stopping` (with `Retry-After`) in the API and on the console's page: not every app was deleted and the
  environment stays. Close it again once Caravana is back. A stop during the delete of the last app lets the
  close finish: the preview is closed.
- **Files says when Nomad refused to read a copy's files.** A Nomad policy without the `read-fs` capability now
  shows its own message, apart from "Nomad can't be reached."
- **Stop and Start say when Nomad didn't answer in time.** A Nomad that stalled past Caravana's limit is no longer
  reported as one that couldn't be reached.

### Upgrade
- API clients that delete an app (`DELETE /v1/apps/{id}`) or close a preview (`closePreview`) while a volume backup or
  a restore runs now get 409 `app_busy` after 35 seconds instead of waiting for it. Retry when it ends.
