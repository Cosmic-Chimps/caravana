# 020.5 App actions

Feature 020.5 (`specs/020.5-app-actions`, Phase 2.6's first piece) is implemented on branch
`020.5-app-actions` (stacked on 019.5): Run a command in a running copy, and Stop, Start and
Restart per app.
- Run a command: `Service.RunCommand` takes the program and its arguments (1 to 64 items, each at
  most 4 KiB, no NUL), runs them with Nomad's alloc exec (`deploy.Exec`; no shell, no TTY, no
  stdin) in the copy's service task, 60 s timeout, each of stdout and stderr cut at 64 KiB, and
  returns a `CommandResult` (exit code, the two streams, `TimedOut`, `FailedToStart` with Nomad's
  reason in `Stderr`). The output exists only in that return value: it is never logged, stored,
  put in an error, a notice, a live event, a URL or a cache (research R2). Every run leaves an
  `app_actions` row with the first word of the command, the exit code or a reason in Caravana's
  words ("timed out after 1m0s", "failed to start"), the copy, the service and the trigger,
  never the arguments or the output. Tests search every store row, log line and page for a
  sentinel the command prints (`s3cret-sentinel-0205…`).
- Stop is `Deregister` without purge for the app's job and its backup periodic jobs
  (`deploy.StopApp`); Start reads the stopped job and registers it again with `Stop=false`
  (`deploy.StartApp`), so the same job and the same digests run with no tag lookup. `apps.stopped_at`
  (migration `0012_app_actions.sql`, with the `app_actions` table) is the owner's decision, so the
  app's `revision` doesn't move. `statusOfRecord` makes the state `stopped` over every other state,
  Attention ignores a stopped app, the scheduler skips its volume backups, and `ErrAppStopped` (409
  `app_stopped`) refuses every deploy path (`saveAndDeploy`, `Redeploy`, `RedeployVersion`,
  `Promote` into it, `BackUpNow`, `Restore`, and so the webhook). Stop, Start and Restart take the
  app's deploy lock with `TryLock`, so a deploy or a volume run in progress is `ErrAppBusy` (409
  `app_busy`), not a wait. Restart answers at once with a `running` action and a goroutine (lock held)
  restarts the live version's copies one at a time (`RestartCopy`, then `WaitCopyRestarted`: running
  again and passing its checks when the service has a health check, 2 minutes each); an interrupted
  one is settled as failed at the next start (`FailRunningActions`). `Copy.RequestedRestarts`
  keeps these restarts off the crash-loop rule.
- API 0.18.0: `runCommand` (`Cache-Control: no-store`), `stopApp`, `startApp`, `restartApp` (202),
  `listAppActions` (last 20), `AppStatus.state` `stopped`, `stoppedAt` on `AppRecord` and
  `AppSummary`, codes `app_stopped`, `app_not_stopped`, `app_busy`, `copy_not_running`. The policy
  `deploy/install/caravana-policy.hcl` gained `alloc-exec` (rerun the installer; without it the
  form says Nomad refused and to run the installer again).
- Console (`internal/ui/actions.go`): the app header has Restart (post), "Stop…" (a link to the
  confirmation page `GET /apps/{id}/stop`, then post) and, for a stopped app, Start; each answers
  303 to `/apps/{id}?did=stop|start|restart`, whose notice is only drawn while it is still true,
  and a refusal draws the Running tab again with the reason and its status (409, 502), never a
  redirect. The Running tab has a "Run a command" section outside the live regions (so a refresh
  never replaces what is being typed or the result), a form per live copy; `splitCommand` reads the
  line like a shell's words (quotes, backslash; no pipes, variables or globs: use `sh -c '...'`);
  `POST /apps/{id}/copies/{copyId}/run` answers 200 with the tab and the result panel (exit code,
  stdout and stderr in `<pre>`, cut and timed-out notes, "This output is shown once; it isn't
  kept."). The "Recent actions" list is its own live region (`/parts/apps/{id}/actions`, refreshed on
  the `actions` notice, which the app's stream now forwards) and shows the action, the program, the
  exit code or outcome, the trigger and when, never output or arguments. A stopped app is the idle
  ring "stopped" in lists and the header, the Apps headline counts it ("1 app stopped") and not
  as trouble, and the deploy form, Configure, secrets, backups and promotion say "The app is
  stopped: start it first." (the header's Start is the way out).
- The gate has a step `app-actions` (`gate_actions_test.go`: a two-copy busybox app with a domain;
  echo a sentinel, `sh -c 'exit 3'`, restart while the domain is called every 200 ms, stop, start,
  same job shape, delete) and `TestConsoleLab` a step `console-app-actions`
  (`console_actions_test.go`). Both passed in the lab (`TestLab` on 2026-10-18; the QA pass ran it green again at
  v0.12.0 on 2026-10-24: `app-actions` 42 s, `console-app-actions` 31 s).

## An early answer is never a result (task jjg7, 2026-12-06)

Cause. Nomad's Docker driver can answer an alloc exec "exit 0, no output" before the process has started, and the command
goes on running with its output lost, or with the exit code of another command (CLAUDE.md "Exec"). `RunCommand` recorded that
answer as `succeeded` with exit 0, so a command that was still running, or that was going to fail, looked finished. Measured on
the lab (2026-12-06, `TestExecEarlyLab` in `cmd/caravana/execearly_lab_test.go`): 8 of 320 busybox execs, one at a time, were
answered early (7 of them unhardened); 2 of them were `sh -c 'exit 3'` answered "exit 0"; all 4 early answers of a command that
marks a file had run; 0 of 80 five at a time. An image with no shell answers an exec of `sh` with exit 127 and Docker's OCI
text. Early answers took 1018-1037 ms against about 1127 ms for real ones, but a real Docker refusal took 1048 ms: timing can't
tell them apart.

Fix. Any output, or an exit code other than 0, proves an answer is real; only "exit 0 and nothing at all" is ambiguous. The
command now runs through a POSIX sh wrapper (`nomadjob/commandrun.go`) in the way the backup steps do (hnjr, kxgd, z8pd, 3gbb):
it reads the input end line (`StepInputEnd`), marks "caravana-started <try>" in `/alloc/data/caravana-run-<unix>-<action>.result`
and as the first line on stderr, runs the command as a child with no input, and marks "caravana-exit <try> <code>". The
wrapper removes the result files older than a day. `Deployer.RunCommand` (`deploy/commandrun.go`) runs it: a marker first on
stderr means the answer is real (the line is taken off); an answer with output or an exit code and no marker is real when the
file shows the try started (Nomad closed the streams before the marker was copied: `OutputLost` when nothing came, and the command
is never run again), else it means no shell in the image, and the command runs once more bare; exit 0 with nothing is followed in the file to its exit code (`OutputLost`). The owner's
command is tried once and never run again (the maintainer's decision, 2026-12-07): a wrapper that marked no start within
`Timing.UnansweredWaits` (about 15 s) or before the command's time limit may still start, and its result is `Unconfirmed` "not started",
worded with the time waited (`ExecResult.Waited`); only a wrapper that proved it ran nothing (its input never arrived) is tried again, and the backup steps keep their own
retries. A bare answer that is again exit 0 with nothing is exit 0 with `Unconfirmed` "no shell": the maintainer takes
it for the success it nearly always is, with a note. An exec, not a helper task: principle II's list does
not change. A program the wrapper can't find is exit 127 from `sh`, as Docker's own refusal was (the API had said `failedToStart`,
which only a refusal of Nomad's gives). A no-shell command that fails silently after exit 0 never reaches the owner (accepted).

What the user sees. A followed run: "It finished with exit code 3. What it printed was lost: Nomad answered before the command
started." with no output blocks and no "shown once" footer. No shell, exit 0, nothing printed: the healthy pill "finished", "It
finished with exit code 0. Its result couldn't be confirmed: the image has no shell to check with.", no output blocks; the action is
stored `succeeded` with exit 0 and the note in its `note` (`reason` stays the scale step's; `service.ActionUnconfirmedNoShell` tells it), and its row says "exit 0"
with the note as detail in sans. A command that never marked its start: the warning pill "unknown" and "Its result couldn't be
confirmed: Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still
start. Check whether it ran before you run it again."; the action is stored `failed` (the API's status) with the reason,
`service.ActionResultUnknown` tells it, and its row says "unknown" with the reason as detail. API 0.88.0: `CommandResult.outputLost`
and `unconfirmed` (`no_shell` with exit 0, `not_started` with none). A followed command still running at the 60 s limit isn't
stopped (its exec has returned): it answers `timedOut` and `outputLost`, and the page says "It didn't finish in time and may still
be running: … so Caravana couldn't stop it, …" (review, 2026-12-06). The Operator overview's Live activity says of an unknown run
"Couldn't confirm that `php` ran in whoami from the console." (warning, R31, the maintainer's ruling of 2026-12-07), and of a no-shell success the plain exit 0 line. The
wrapper's marker line gets its own room above the 64 KiB stderr limit.

Lab, 2026-12-06, from this branch, one run at a time: `TestExecEarlyLab` passed (338 s). In the same copies, `sh -c 'exit 3'` by
`Exec` was answered "exit 0" 2 times in 40 (unhardened); through `RunCommand`, 160 runs of `sh -c 'echo out; exit 3'` (80 hardened)
all ended exit 3, one of them followed after an early answer (output lost); `echo`, a missing program (exit 127, "not found")
and whoami's bare `--help` came back as they should. `app-actions` (60 s), `schedule-in-copy` (161 s), `console-app-actions`
(44 s) and `console-schedule-in-copy` (27 s) passed.
Lab, 2026-12-07, on bac51025 (the maintainer's decisions: no retry after a missing start, the no-shell note), one step at a time:
`app-actions` (61 s), `schedule-in-copy` (176 s), `console-app-actions` (44 s) and `console-schedule-in-copy` (25 s) passed;
`TestExecEarlyLab` was not run again.
