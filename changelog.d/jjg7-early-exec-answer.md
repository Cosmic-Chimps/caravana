### Fixed
- **Run a command and a schedule that runs in a running copy no longer count a command as finished when Nomad only said it
  ended.** Nomad sometimes answers "exit 0, no output" before the command has started, and the command then runs on with its
  output lost (about 1 command in 40 on the lab; some of those commands would have exited with another code). Both were
  recorded as succeeded, so a schedule that failed this way never reached you. The command now runs through a short wrapper
  that marks its start and its exit in a file, and Caravana reads its real exit code there: a followed command shows "It
  finished with exit code 3. What it printed was lost" and a schedule run fails as it should. A command is never run twice:
  one that never started within about 15 seconds shows "unknown" ("Its result couldn't be confirmed ... it may not have run
  yet or may still start") in Run a command, and fails the schedule run, which reaches you like any failed run, with no exit code.
- **A command in an image with no shell (distroless, scratch) that exits 0 without printing anything keeps counting as
  succeeded**, now with a note that its result couldn't be confirmed: "the image has no shell to check with". Nothing
  can check such a command, so a schedule run stays ok (no needs-you item, no notification) and Run a command shows
  "finished" with the note.
- The API's `runCommand` answer has `outputLost` and `unconfirmed` for these cases, and the action and the schedule run
  have the note in their own `note` field, never in `reason` or `error` (API 0.88.0).
