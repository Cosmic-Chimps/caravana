# Nomad's event stream (branch `alta/balmy-bunting-7wtt`)

Nomad's event stream (CodeAlta task `f6r6`, worktree branch `alta/balmy-bunting-7wtt`): one subscription replaces
the fast polls. No API, page, migration, module or policy change (the token's `read-job` and `node` rules cover the
topics).
- `deploy.FollowEvents` reads the topics Job, Allocation, Deployment and Node, takes only job IDs out of the payloads
  (`EventBatch{Copies, Deployments, Rollouts, Jobs, Nodes, Resync}`), coalesces what is queued, resumes from the last
  index plus one, backs off after a failure, and renews each connection after `Timing.StreamLifetime` (10 min; the
  client swallows Nomad's heartbeats, so a dead connection would go unseen). Any connect that isn't a renewal hands
  out `Resync`. `Rollouts` leaves out Nomad's per-copy health updates (type `AllocationUpdated`) unless they carry
  a final status. Nomad replays its buffer (100 events) on index 0 too (lab, observed).
- `service/events.go` turns batches into notices (copies; deployments only for an app whose copies didn't change in
  the same batch, since both regions refresh on either; servers) and wakes the watchers through `wakeHub`
  (`wake.go`, the closed-channel broadcast; a waiter takes its channel before it reads). A Resync wakes everything
  and publishes copies and deployments for every app. `deploy.WatchCopies` and the subscriber-driven watcher are gone;
  `deploy.Watch` became `RolloutOutcome` (one plain read) and the loop is `Service.awaitRollout`.
- Safety nets: a rollout is read at least every 30 s (`rolloutResync`), schedule runs every 30 s
  (`scheduleWatchGap`, plus the earliest due time from `runDue`: a limit, a start deadline, a stop's grace), backups
  every 2 min (`backupPoll`), a Logs place's copies every 30 s (and on a copies wake, at most once per 2 s). The lab
  no longer shortens the run watcher.
- Lab, 2026-11-18, through a counting proxy: 20 apps with a Postgres backup policy, one page open, 180 s idle went from
  297 to 77 Nomad requests; three deploys with a page open from 435 to 221 (the stream adds about 80 KB per deploy of
  allocation payloads). A killed copy reached the Running tab's stream 0.4 s after `docker kill`; a Nomad restart
  logged the loss once, reconnected with a Resync 7 s later and the next deploy was followed normally.
