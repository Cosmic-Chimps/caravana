# 040 Schedule in a copy (branch `alta/kind-chinchilla-zkvg`)

Feature 040 (`specs/040-schedule-in-copy`, CodeAlta task `5f39`, from the Umbral session) is implemented on the worktree
branch `alta/kind-chinchilla-zkvg`: a schedule may run its command in the service's running copy (`target: copy`) instead of a
fresh one, so a service with volumes can have a timed maintenance command.
- Model: `schedules.target` (`fresh`, the default and 022 unchanged, or `copy`) and `all_copies`; a run keeps its own `target` and
  `copies` (JSON array of copy IDs, `[]` for fresh), migration 0031. `fresh` still refuses a service with volumes; `copy` allows
  one. Every refused combination is a field error: `allCopies` with `fresh`, a `stopAfterSeconds` outside 60/120/300 (0 means 60)
  for `copy`, `memoryMB` other than 0, `skipIfRunning: false` (a copy schedule always skips a slot while its run goes).
- A copy run (`service/schedulecopy.go`) picks the oldest healthy copy (`pickCopies`: Nomad's create time, then the ID; every
  healthy copy with `allCopies`, one after the other, as one run row), writes the row ahead (`claimRun`, so 022's overlap, skip
  streak and `schedule_failed` stay one rule) and runs the execs in a goroutine, off the clock's pass. It registers no Nomad job.
  The run stays in `s.starting` (the watcher skips it) and has a cancel function in `s.copyRuns` (guarded by `runMu`): Stop, an
  app stop and a schedule's removal write the stop intent first and then cancel the exec. The limit is one deadline for the whole
  run (`runLimit`, so the lab's shortcut works). A copy run the watcher finds open that this process isn't running was left by a
  process that ended: it is settled `failed` "lost while Caravana was restarting" (or by its stop reason), with no Nomad call.
- Output is never kept (020.5's R2): the exec's streams are dropped as they come back, so `output_kept` stays 0, `stdout`/`stderr`
  stay NULL, `GET …/output` is 404 `output_not_kept`, and no log line, error, notice or page holds them (a sentinel test searches
  rows, the SQLite file, the log, the answers and the feed). Each copy gets an `app_actions` row `run` with trigger
  `app.TriggerSchedule` ("schedule", "on a schedule" in the console and the feed; not a deployment trigger). Outcomes: exit 0
  `ok`, "exit N" (with `allCopies` "exit N in copy 1a2b3c4d", the first failure; the others still run), the limit
  `stopped_at_limit`, a bare command (image with no shell) Nomad can't start `could_not_start` (an exec of the wrapper that Nomad ends with an error is followed in its result file, gzcc), a vanished copy or Nomad down `failed` in `execFailure`'s words.
- The clock: a copy schedule's slot while the app is stopped is a `skipped` row "the app is stopped" (`skipSlot`), where a fresh
  schedule's slot waits as before; a slot with no healthy copy (`ErrNoRunningCopy`) or a deploy going waits like 022's, until it
  is an hour old. `schedule_skipping` is never raised for a stopped app.
- API 0.43.0: `target`, `allCopies`, `copies`, `schedule` as an action trigger, `runSchedule` can be 409 `no_running_copy`.
  Console: New schedule has "Run in" (radios) and "In every copy"; Stop after is one select with 1, 2, 5 min and 30 min to 2 h (a
  wrong choice for the target is a field error at it), the running copy's form doesn't send Memory or the skip box (the hints say
  so), the list and detail say "in the running copy", and the run page says where it ran, the exit code, and "This run was in the
  running copy: its output isn't kept." "Usual" (0) is the first Stop after choice and what a new form selects: 30 min for a
  new copy, 1 min for the running copy.
- Lab: the gate step `schedule-in-copy` (`gate_schedule_copy_test.go`: a busybox service with a volume; `purge` every minute
  appends to a file on the volume, prints a sentinel on both streams that its command doesn't hold whole and exits 3, `slow`
  sleeps 100 with a 120 s limit; the run is `target: copy`, in that copy, `failed` exit 3, `outputKept` false, the output read is
  404 `output_not_kept`, the file grew, `schedule_failed` is on `/v1/attention`, `listAppActions` has a `run` with trigger
  `schedule`, `slow`'s next slot is `skipped`, and after Stop app the next slot is `skipped` "the app is stopped"; the sentinel
  is in no answer, log or data file) and the console step `console-schedule-in-copy` (`console_schedule_copy_test.go`: the form
  with Run in = the running copy and the Usual limit, Run now, the run page). Both passed in the lab on 2026-11-16 (gate step
  161–195 s over three runs, console step 27 s; run the console step with `-run
  'TestConsoleLab/^console-(sign-in|schedule-in-copy)$'`). The lab stops every run at 40 s (`SetScheduleLimitForTests`), so the
  gate step lifts it with `gateTarget.SetScheduleLimit` while it runs; `scheduleLimit` is atomic for that. One earlier run saw
  an exit 3 read as 0 once (Docker's exec-inspect race, as for Run a command) and did not repeat.

## An early answer is never a run's end (task jjg7, 2026-12-06)

`execOnSchedule` took Nomad's early answer (exit 0, no output, before the command started; see 020.5's history for the
measurements and the wrapper) as the command's end and settled the run `ok`: the command could still be running, and fail
unseen, so no needs-you item or notification followed. A copy run now goes through `Deployer.RunCommand`, with the action's ID
for its result file. A followed exit code is any exit code (`exit 3`, `exit 3 in copy abcd1234`). The command is tried once and
never run again (decided 2026-12-07). One that never marked its start (about 15 s, or the run's limit) fails the run with no exit
code: "its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 15 s later, so it may not
have run yet or may still start"; with several copies "its result in copy abcd1234 couldn't be confirmed: ..." for the first copy
that was unconfirmed or failed. The run's page and its needs-you item read "Its result couldn't be confirmed: ....", and the
notification's title has no "(exit N)". The copy's own action row is stored with the reason without the copy
(`service.ActionResultUnknown`, shown "unknown"). A command in an image with no shell that exits 0 without printing is a success
with a note: its action row is `succeeded` with the note in its `note` (`service.ActionUnconfirmedNoShell`), and the run is `ok`
with exit 0 and the note in its `note`, `error` empty ("its result couldn't be confirmed: the image has no shell to check with", or "its
result in copy abcd1234 couldn't be confirmed: ..." naming the first such copy, only when no copy failed): "Finished in 2 s. Its
result couldn't be confirmed: ...". The run's status is what the feed, the needs-you list and the notifications read, so an ok
run with this note raises none of them. A command answered early, followed and
still running at the run's limit can't be stopped (its exec has returned), so the run fails with "its command didn't finish in
<limit> and may still be running: Nomad answered before the command started, so Caravana couldn't stop it" (`stillRunningWords`),
never "Stopped at the … limit"; it may overlap the schedule's next run (the maintainer's call, not handled). A run in several copies whose limit
passed during an unconfirmed copy is settled with that copy's reason, not "Stopped at the … limit".

Lab, 2026-12-07, on bac51025: `schedule-in-copy` (176 s) and `console-schedule-in-copy` (25 s) passed, one step at a time.

## Stopped at the limit (task pp6d, 2026-12-07)

A run's limit ended the exec, but Nomad doesn't stop the command (020.5's history, pp6d): it ran on while the run said
"Stopped at the … limit". `Deployer.RunCommand` now stops a command past its limit by the wrapper's session and says
`Stopped` only when a check finds none of it left. A stopped copy run is `stopped_at_limit` (also one followed after an
early answer, which replaces R14); one that couldn't be proven stopped is `failed` with no exit code: "its command didn't
finish in 5 minutes and may still be running: Caravana couldn't confirm that it stopped" ("its command in copy abcd1234 …"
with several copies, and the run ends there). The per-copy action row says "timed out after 5 minutes", or "… and may still
be running" in sans. A Stop of a run, a schedule's removal and Caravana stopping stop the command too (b44w, 020.5's history).
Lab, 2026-12-07, from this branch, one step at a time: `schedule-in-copy` (146 s) and `console-schedule-in-copy` (30 s) passed.
