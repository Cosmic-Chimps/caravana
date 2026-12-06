### Fixed
- **Run a command and a schedule that runs in a running copy no longer count a command as finished when Nomad only said it
  ended.** Nomad sometimes answers "exit 0, no output" before the command has started, and the command then runs on with its
  output lost (about 1 command in 40 on the lab; some of those commands would have exited with another code). Both were
  recorded as succeeded, so a schedule that failed this way never reached you. The command now runs through a short wrapper
  that marks its start and its exit in a file, and Caravana reads its real exit code there: a followed command shows "It
  finished with exit code 3. What it printed was lost" and a schedule run fails as it should.
- **A result that can't be confirmed says so.** In an image with no shell (distroless, scratch) a command that exits 0 without
  printing anything can't be checked, and neither can one Nomad answers early every time: Run a command shows "unknown" and "Its result couldn't be confirmed", and recent actions list it the same way, with no exit code.
  A schedule run in such a copy is a failed run (it appears in needs you and in the notifications, without an exit code).
  The API's `runCommand` answer has `outputLost` and `unconfirmed` for these cases (API 0.88.0).

### Upgrade
- **A schedule that runs in a copy of an image with no shell (distroless, scratch) now fails when its command exits 0 without
  printing anything**, because Caravana can't confirm that it ran; Run a command shows such a command as unknown. Make the
  command print a line when it succeeds, and Caravana takes its answer as real.
