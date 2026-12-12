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

## Stopped at the limit (task pp6d, 2026-12-07)

Nomad never stops a command whose exec reaches its deadline: on the lab (2026-12-07, busybox, hardened and not) a `sleep
301` whose exec timed out was still running afterwards. So an ordinary timed-out Run a command ran on too, while the page
said "so it was stopped", and a command followed after an early answer could only say "may still be running" (jjg7).

Fix. Each alloc exec runs as a session of its own: the wrapper's shell has session id = its PID, and everything the command
starts keeps that session id, also a grandchild left behind when its parent dies (reparented to PID 1). Linux gives no new
process a PID that is still a live session id, so "the processes whose session id is the wrapper's PID, the wrapper apart" are
exactly the command's, with no PID-reuse risk; signalling one PID isn't enough (TERM to `sh -c 'a; b'` leaves `b` running).
The wrapper marks "caravana-session <try> <pid>" in its result file when it leads its session (`/proc/$$/stat`). When a
command runs past its limit, in its exec or followed in the file, `Deployer.stopCommand` runs a stop script by exec: TERM,
`Timing.StopGrace` (5 s), KILL, one `PollGap`, then a round that only counts. Each round walks `/proc`, signals the
session's processes and marks "caravana-stop <try> <round> <n>" (n found before signalling) on stdout and in the file; an
early-answered round is followed in the file, one that never marked or lost its input is run again with a new round number
(it only signals the one session, so running it again is safe). `ExecResult.Stopped` is set only when a round finds none
left; the whole stop is bounded by `Timing.StopWait` (45 s) on a context of its own. A bare command (no shell) has no
session mark and is never called stopped. A process that starts a session of its own (setsid, a daemon that detaches
itself) is outside the stop and its check: the one limit of "stopped". The stop waits for the wrapper's start mark, not only
its session mark, since in between the command hasn't started (review). A second exec of the same user can read `/proc` and signal in a hardened copy
(067 keeps `kill`; same uid needs no capability).

The words (designer rulings R35–R51, pp6d's task file): "stopped" only when proven ("It didn't finish in time, so it was
stopped."; with a lost output "… What it printed was lost: Nomad answered before the command started."); otherwise "It didn't
finish in time and may still be running: Caravana couldn't confirm that it stopped." with what to check. The action is
stored "timed out after 1 minute" or "timed out after 1 minute and may still be running" (`service.ActionMayStillRun`, drawn
in sans), and Live activity adds "and may still be running". API 0.89.0: `CommandResult.stopped`.

The server's `WriteTimeout` (30 s) dropped any answer written later (the client got EOF), so a command that ran longer than
30 s never answered at all; both run-command handlers now set their own write deadline (the command's limit, the stop's
budget and a margin).

Lab, 2026-12-07 (`TestStopAtLimitLab`, `cmd/caravana/stopatlimit_lab_test.go`: busybox copies, a 4 s limit, commands whose
`sh` leaves a grandchild or that ignore TERM, `ps` afterwards). Run 2 stopped 23 of 24 (4 of them followed after an early
answer, one ignoring TERM); the 24th, hardened, gave up 2.7 s after its limit and said "not stopped" while its processes ran:
an exec can start after its deadline, and the stop read the result file once. Now `sessionOf` waits for the session mark
(the `UnansweredWaits` window), a stop exec Nomad refuses or drops is looked for in the file and run again, and a copy that
ended has nothing left. Run 3 passed: 24 of 24 stopped and none left, 12 to 18 s each (4 s limit, 5 s grace, the rounds).
Lab steps, 2026-12-07, from this branch, one at a time: `app-actions` (65 s), `schedule-in-copy` (146 s),
`console-app-actions` (45 s) and `console-schedule-in-copy` (30 s) passed.

Kept by the maintainer, 2026-12-07: `stopped` is always in `CommandResult` (`false` for a command that ended on its own); the stop's
timing (TERM, 5 s, KILL, 45 s budget, so Run a command can answer after about 2 minutes); and a stop that isn't proven may let the
next run of a schedule in a copy overlap the old command, which is said as "may still be running" and not held back.

## An exec Nomad ends with an error may have run (tasks gzcc and r3wk, 2026-12-08)

On main on 2026-12-07 two console lab steps failed once each, with no change near Run a command.

- gzcc, `console-schedule-in-copy`: the run of `sh -c '… exit 3'` in a copy was settled `could_not_start` about 1 s after it
  began. The lab VM's journal: Nomad's client logged "task exec session starting" for the wrapper at 22:21:52.525 and "task exec
  session ended with an error: io: read/write on closed pipe" 5 ms later; at .561 Docker logged "exec attach failed: error
  attaching stderr stream: … write: broken pipe". The wrapper writes its start marker on stderr first, so it was running when
  Nomad gave up. Nomad's API client turns that websocket close text into a plain error, `Exec` wraps it as `ErrExecFailed`, and
  `RunCommand` returned it at once: the outcome was misnamed, since the command had most likely run. `RunCommand` now follows
  an `ErrExecFailed` of the wrapper's exec in its result file as it follows an early answer: an exit mark is the exit code
  (`OutputLost`), a no-input mark runs the wrapper again (the one try allowed), a start still running at the limit is
  `TimedOut` and stopped, and nothing marked within the window is `not_started`. The owner's command is still never run twice.
  The bare command of an image with no shell keeps its `ErrExecFailed`, so `FailedToStart` and `could_not_start` come only
  from there now (for a copy run; a schedule's own job can still be refused, 022).
- r3wk, `console-app-actions`: the answer to `echo <sentinel>` was "It finished with exit code 0. What it printed was lost:
  Nomad answered before the command started.", the right answer (jjg7). The test, not the product, changed: the console step
  and the TestLab `app-actions` step run the echo again, up to 3 times, when the answer says the output was lost or the
  result couldn't be confirmed, and log it.

Lab, 2026-12-08: before the fix (main at 1fe589fb) the r3wk steps passed 8 of 8 and the gzcc steps 8 of 8: neither flake came
back. With the fix (e0d84212) the r3wk steps passed 10 of 10, the gzcc steps 10 of 10, and the TestLab steps `app-actions` and
`schedule-in-copy` passed, and a full `TestConsoleLab` passed (56 subtests, 48 min; earlier full runs stopped on a 30 min
`-timeout` that is now too short for it, on a Docker Hub token timeout, and on the `con042` job the timed-out run left); no run
needed the step's second echo or hit a dropped exec. The dropped exec's shapes are covered by unit tests (`TestRunCommand`,
`TestCopyRun`, the API's and the console's Run a command tests).

Kept by the maintainer, 2026-12-08: an exec Nomad refuses outright waits about 15 s and is said as unconfirmed (`not_started`),
never "couldn't start" at once; and the words stay "Nomad answered before the command started" (console and `api/openapi.yaml`)
for a dropped exec too, as the guide says the sentence covers both. Changed by the maintainer on 2026-12-12 (task 4n6f,
below): a followed wrapper that marked a session and no start is stopped with the wrapper counted, and when the stop
proves none of it left the run says the command never ran; `not_started` ("may still start") stays for a stop that
can't prove it and for a try with no session mark.

## A cancelled command is stopped too (task b44w, 2026-12-11)

pp6d stopped a command only at its deadline. Every cancel still ended only the exec, and Nomad left the command running in
the copy while Caravana said it was stopped: Stop on a schedule run in a copy and removing its schedule (`cancelCopyRun`
cancels the exec's context), Caravana's process ending during a copy run (its background context), and Run a command whose
request ends (the browser closes, or Caravana stopping cancels every request). In each, `Exec` returned `context.Canceled`
and `RunCommand` returned it with no stop.

Fix. `RunCommand` treats a cancel like its deadline: on every path where the caller's context is cancelled (the wrapper's
exec, following an early answer or a dropped exec, reading the result file, the wait before another try, the bare command)
it stops the command with `stopCommand` on a context of its own and returns `ExecResult.Cancelled` with `Stopped` only when a
check finds none of it left. A wrapper that said its input never arrived ran nothing and is stopped with no stop exec; a
bare command (no shell) can't be stopped; a copy that is gone or has ended has nothing left (`copyEnded`). The owner's
command is never run again. A copy run is settled by its goroutine from the cause read after the stop (the run's stop
reason; a row gone with its schedule; none: Caravana ending), and Caravana's process now settles its copy runs itself before
`Wait` returns; `Wait` also waits for Run a command calls in flight (a closing flag and a WaitGroup under one mutex, so no
Add races Wait; a late call is `ErrStopping`). The server cancels requests with the cause `service.ErrStopping`, which tells
Caravana stopping from a client that went away. A crash still can't stop anything: the next process says the command may
still be running (it has no way to find the wrapper's result file).

The words (designer rulings R52–R73, b44w's task file): a proven Stop is unchanged ("Stopped by you."); one that isn't
proven is a failed run, "The run was stopped, but its command may still be running: Caravana couldn't confirm that it
stopped." (the app's stop, the schedule's removal and "the run ended when Caravana stopped" take the same shape, with the copy
named when the run has several). A run being stopped reads "Stopping." with no Stop button (the stop can take 45 s), and
Stop's confirmation says what it does for a running-copy schedule. The copy's action row is stored `failed` (the API's
status is unchanged) with its cause (`its run was stopped`, `its schedule was removed`, `the app was stopped`, `Caravana
stopped`, `the request was closed before it finished`), drawn idle "stopped" when proven (`service.ActionStoppedEarly`) and
with ", and the command may still be running" when not (`ActionMayStillRun`). After a crash, a copy run is "lost while
Caravana was restarting, and its command may still be running: …" (a job run keeps "lost while Caravana was restarting"),
and a run action "Caravana restarted during it, and the command may still be running". API 0.89.1 (descriptions only).

Lab, 2026-12-11, from this branch, one run at a time: `schedule-in-copy` (160 s, with two new checks: after `slow` is
removed no `sleep 100` is left in the copy; `hold`, a `sleep 300` run now and stopped, is `stopped`, its action says "its run
was stopped", and `ps` shows no `sleep 300`), `app-actions` (67 s), `console-app-actions` (55 s) and
`console-schedule-in-copy` (29 s) passed. `TestStopAtLimitLab` with a new loop of commands cancelled after 3 s: run 1 stopped
24 of 24 cancelled runs and 23 of 24 at the limit; run 2 passed, 24 of 24 and 24 of 24. Cancelled runs took 3 to 16 s; the two
of 3 s needed no stop round (their wrapper had said its input never arrived, so nothing ran). Run 1's limit failure is not
b44w's: try 1's wrapper got no input, try 2's wrapper was still blocked reading its input at the limit, marked no start and
no session, and so could not be stopped or proven ("may still be running", the honest answer; the owner's command never ran).
Follow-up task.

## A wrapper held at its input is stopped, and what b44w left (tasks pgrh and ggb9, 2026-12-12)

pgrh. The case b44w's lab run left: Nomad can start the wrapper with its input open and never delivered, so it sits at
`read` past the limit. It marked its session only after the read, so it marked neither a session nor a start, and
`stopCommand` could neither stop nor prove anything ("may still be running", the wrapper left in the copy). The wrapper now
marks its session before it reads its input. `sessionOf` returns the session with `started` false when no start mark comes
within the window, and the stop then runs with the wrapper itself counted and signalled (`stopScript`'s leader argument).
Chosen over a timed `read` (`read -t` is not in dash, and a `sleep` timer would be another process in the session) because
the proof stays one count: the wrapper is the only process that could start the command, so a count of none, wrapper
included, means the command never ran and never will; a wrapper that marks its start after `sessionOf` gave up is still
covered, as every round signals and counts the whole session. The wrapper's PID can't be reused while any process of the
session lives, the wrapper included; a round after the session emptied relies, as the other rounds do, on PIDs not
wrapping round within the stop's few seconds. A try that marked its start
is stopped as before, the wrapper left out (it marks the command's exit).

ggb9, the rest of b44w's review (the lead's picks):
- `stopRound` took any `ErrCopyNotRunning` for "the container ended", but `Exec` returns it for a lost or pending
  allocation too, whose container may still run. Only `copyEnded` (gone, complete or failed) is proof now.
- A clean stop can take 130 s (`longestCleanStop` in `cmd/caravana/main.go`: the HTTP drain 55 s, then the copy runs'
  stops in parallel 45 s, their settling 25 s, the store's last answer 5 s), past systemd's default 90 s. The unit has
  `TimeoutStopSec=150`, and a test ties it to the constant. The shutdown order stays (b44w's reviewer: a request in flight
  could start a watcher on a cancelled context).
- A Run a command refused while Caravana stops (`ErrStopping`), or cut short by it, answers 503 `stopping` in the API
  and the console, instead of 500 (API 0.90.0). Only the refused one has `Retry-After: 30` and keeps its typed line
  (`service.StoppingRetryAfter`): one cut short ran, and may still be running, so a client that retried it would run
  the owner's command twice (review finding). The console's page for a command cut short is read on a context of its
  own: Caravana stopping cancels every request's context before the handler answers, and reading the page on it gave a
  500 (found by docs-task, `TestRunCommandCutShortByCaravanaStopping`). The refused case is hard to reach over HTTP, as
  `Wait` begins only once the servers have shut down; the contract keeps it.
- Kept: a wrapper held at its input whose exec Nomad answered early or dropped, and that marks no start before the
  limit, still ends `not_started` ("may still start") with no stop, as the maintainer kept for that path on
  2026-12-08; only the paths that stop already (the limit inside the exec, a cancel) take the new leader stop. Making
  the followed path stop it too would change that ruling's words, so it is a follow-up for the maintainer (done in
  4n6f, below).
- The copy ID of a failed run's detail ("its command in copy 1a2b3c4d …") is a mono part in the needs-you list.

Lab, 2026-12-12, one run at a time: `TestStopAtLimitLab` passed 3 of 3 runs (72 of 72 runs stopped at their limit, 72 of
72 cancelled runs stopped; 5 followed after an early answer; the logs don't show whether a wrapper was held at its input,
which happened once in 48 before), and the TestLab steps `schedule-in-copy` (200 s) and `app-actions` (69 s) passed. `deploy/dev/install-test.sh` passed on
ubuntu-24.04 (27 min), with its new check that an upgrade rewrites a unit without `TimeoutStopSec` (1min 30s before, 2min
30s after).

## A held wrapper is stopped on the followed paths too (task 4n6f, 2026-12-12)

Cause. pgrh stopped a wrapper held at its input only where a stop already ran (the limit inside the wrapper's exec, a
cancel). Two followed paths of `RunCommand` still ended `not_started` ("may still start") with no stop, and the held
wrapper stayed in the copy: an early answer or a dropped exec whose file showed no start by the end of the wait for one
(`followCommand`'s window), and the same when the caller's deadline came first.

The maintainer's decision (2026-12-12, changing the gzcc ruling of 2026-12-08): such a wrapper is stopped with the
wrapper counted (leader mode), and when the stop proves none of it left the run and the action say the command never
ran. When the stop can't prove it, the `not_started` words stay; a try with no session mark is not stopped.

Fix. `stopCommand` returns what the stop found (`stopOutcome`: stopped, started, never ran), and its rounds are
`stopSession`'s. After a proven stop in leader mode the result file is read once more: the wrapper marks its start
before it runs the command, so only a try that still has no start mark never ran (a failed read proves nothing). At
the window's end, with the caller's context alive, the wrapper is stopped at once with the session `followCommand` read
(`stopUnstarted`), never after another wait for a start mark, which would stop a command running within its limit; a
wrapper that marks its start in the instant before that stop is not proven, and keeps `not_started`. At the deadline the
stop waits for a late start as at the limit: a start found then is the command stopped at its limit (`TimedOut`,
`OutputLost`). `ExecResult.NeverRan` (with `Stopped`, no exit code, `Waited`; `TimedOut` when the limit passed first)
says it, on these paths, on a wrapper held at its read through its own exec's limit (pgrh's open point), and on the
endings where every try said its input never arrived. The owner's command is still never run twice.

The words (designer rulings R74–R89, 4n6f's task file): the console's result is the failed pill "not started", "It never
ran: Nomad didn't deliver it to its copy within 15 s, and Caravana made sure it won't start later. You can run it
again.", no output blocks; also at the limit, never "didn't finish in time" or "stopped at the limit". The action is
`failed` with `never ran: Nomad didn't deliver the command to its copy within 15 s` (`service.ActionNeverRan`), its row
failed "not started" with the cause in sans; Live activity "`php` never ran in whoami from the console.". A schedule run
in a copy in that state is `could_not_start` ("Couldn't start: Nomad didn't deliver the command to its copy within
15 s."), a failure that raises its needs-you item. A cancel keeps the stop words (R52–R68). API 0.91.0:
`CommandResult.neverRan`.

Lab, 2026-12-12, from this branch, one run at a time: `TestStopAtLimitLab` passed 3 of 3 runs (72 of 72 runs stopped at
their limit, 72 of 72 cancelled runs stopped; 2 followed after an early answer). The test now logs each run held at its
input (it says `NeverRan`, or its file has stop marks and no start for its last try) with its whole result file; none
was held in these runs, so the new paths are covered by the unit tests only (`TestRunCommandStopsAWrapperHeldAtItsInput`,
`TestRunCommandNeverRanWhenTheInputNeverArrives`). The TestLab steps `schedule-in-copy` (175 s) and `app-actions` (62 s)
passed.
