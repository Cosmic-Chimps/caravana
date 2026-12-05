# Output of a task that exits at once (branch `alta/copper-dawn-dwdb`)

Output of a task that exits at once (CodeAlta task `z444`, worktree branch `alta/copper-dawn-dwdb`): a schedule run, a
build, a backup or a backup check that ended within milliseconds sometimes kept no output. No API, migration, module or
policy change; one new setting, `CARAVANA_LINGER_IMAGE`.
- Cause, in Nomad 2.0.7 (hashicorp/nomad#6931, open): the docker driver starts its log reader, docklog, only after the
  container started (`drivers/docker/driver.go:447`), and `run()` stops it as soon as the container exits
  (`drivers/docker/handle.go:282`, `defer h.shutdownLogger()`); `Stop()` cancels docklog's `ContainerLogs` read
  (`drivers/docker/docklog/docker_logger.go:195`) before it copied anything. Lab, 2026-12-04: a bare `echo; exit` batch task
  lost its output 3 times in 24; the same command followed by `sleep 1` or `sleep 2` lost nothing in 60. Hardening (067)
  only made it likelier (the lead measured 5 of 17 hardened, 2 of 17 unhardened).
- Fix, in one place (`internal/nomadjob/linger.go`): the linger wrapper, a POSIX sh script that runs the command as a
  child, forwards TERM (Nomad's stop), sleeps 2 s after it ended and exits with its code. The script has no `${`: Nomad would
  interpolate it in the task's config.
- Schedule runs: a prestart task `caravana-linger` copies a statically linked busybox (`busybox:1.37-musl`, pinned as
  `DefaultLingerImage`) to `/alloc/data/caravana/busybox`, and the run's task runs the wrapper with it, so a run works in
  an image with no shell or `sleep`. The names image's busybox is linked against glibc and doesn't run in other images.
  The wrapper first looks the program up on PATH: a missing one creates `/alloc/data/caravana-not-found` and exits 127, and
  `ScheduleRunState` turns that into `StartProgramNotFound` ("Couldn't start: no `x` in the image", as when Docker refused
  the container). A program found runs by its path, so `echo` or `kill` run the image's program and not the shell's builtin.
- Script tasks whose output Caravana reads after they ended run through the wrapper with their own `/bin/sh` and `sleep`:
  build `source` and `build`, backup `upload`, dump and restore tasks run through a shell, `download`, archive, backup check
  and backup copy. Not wrapped: Postgres's `pg_dump` (runs without a shell in the owner's image), the sidecars, the scanner
  (no shell; a fast scanner failure can still read as "other").
- Not fixed: app copies. A copy that fails at once can lose its "Operation not permitted" line; Nomad restarts a failed
  copy twice, and on the lab 11 of 12 hardened copies kept the line in at least one of their three attempts. Wrapping copies
  needs the image's entrypoint from the registry and a helper task in every service group (constitution II): the
  maintainer's decision.
- Proof: `TestFastRunLab` (`cmd/caravana/fastrun_lab_test.go`, `CARAVANA_LAB=1`): 50 runs through `StartScheduleRun`, 25
  hardened, five at a time, plus one run of a missing program and one past its 32 MB ceiling (still OOMKilled with
  the wrapper as the container's first process); passed 2026-12-05. Ten at a time made the lab node miss
  its heartbeats, and Nomad marked runs lost. `console-schedules` passed in three full `TestLab` runs (it had failed
  in every run on main). Those runs also passed the console steps that run wrapped helper jobs
  (`console-volumes`, `console-backup-daily`, `console-backup-destinations`: backups, backup checks and copies). They
  stopped at `console-ops-updates`, a stale expectation since `cdfcc88f` (task `shf7`), so the gate's steps ran on
  their own: `backup-restore`, `volume-backup-restore`, `build-from-git`, `mysql-backup-restore` and
  `mongodb-backup-restore` passed. The two dump steps fail now and then, on main too, when an `alloc exec` of their
  writer answers exit 0 with no output (main 1 of 10 steps, this branch 4 of 13, then 4 of 4 when the two were run
  turn about; task `pbvw`). Run a command (020.5) reads its output through `alloc exec`, not the task's log, and
  needs no change; `console-app-actions` passed.
- Lessons: busybox runs `busybox sh` only when the file is named `busybox` (a copy named otherwise says "applet not
  found"); the unit tests run the wrapper with the Mac's `/bin/sh`, so only the lab shows such a fault. Read a run's
  output as `runOutput` does, up to three tries a second apart: the log's last bytes can come just after the run ends.
