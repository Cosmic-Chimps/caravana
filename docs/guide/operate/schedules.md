# Schedules

A schedule runs a command on a timer: clear a cache every night, sync a feed every 15 minutes, send a weekly report. You give it an app and a service, a command, and a time. Caravana keeps the clock and starts each run.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/schedules-dark.png">
  <img alt="The Schedules page: the shop project's schedules, each with its next run, its last run and a strip of the last 14 runs." src="../../images/schedules-light.png" width="760">
</picture>

Open **Schedules** in the sidebar. Each row opens to show what the schedule did last, how long its runs usually take, its settings, and its buttons. For one app, the **Schedules** panel on the app's **Configure › Overview** lists its schedules and has **Manage schedules** and **New schedule**.

## In a new copy or in the running copy

Every schedule has a **Run in** choice.

**A new copy** starts a separate copy of the service for each run, from the image of the live version, with the service's variables and secrets. The copy takes no traffic. When the command ends, the copy stops. Use it for batch work that doesn't need the service's data on disk: a report, a sync, a clean-up that talks to a database over the network.

**The running copy** runs the command inside the copy that is serving now, the way **Run a command** does (see [Stop, start, restart, Run a command, Terminal, Files](commands.md)). Use it when the command needs the service's volumes, for example a clean-up of files in `/data`. A service that mounts a volume can only use this choice: the form says "Every service of this app mounts a volume, so a schedule there can run only in the running copy."

With the running copy, **In every copy** runs the command in each healthy copy of the service, one after the other, instead of only in the oldest one.

| | A new copy | The running copy |
| --- | --- | --- |
| Starts | a separate copy for each run, stopped after it | nothing: runs inside the copy that is serving |
| Service has volumes | refused | allowed |
| Sees the service's variables and secrets | yes | yes (it is the same copy) |
| Sees the service's volumes | no | yes |
| Memory | its own, set by **Memory** | the copy's own |
| **Stop after** | 5 min, 30 min, 1 h or 2 h (usual: 30 min) | 1, 2 or 5 min (usual: 1 min) |
| Output | kept for the last 100 runs | never kept |
| Skips a slot while the last run is going | your choice | always |

## Make a schedule

1. Open **Schedules** and choose **New schedule**.
2. Fill in the form:
   - **Name**: lowercase letters, digits and dashes, at most 31, unique in the app.
   - **Run inside**: the app, and the service if the app has more than one. It uses the live version's image and variables and doesn't take traffic.
   - **Run in**: **A new copy** or **The running copy**, and **In every copy** if you want it.
   - **Command**: the program, then its arguments, quoted like a shell's words. No shell is implied, so pipes and variables don't work; to use them, run `sh -c '…'`.
   - **When**: in words (for example `every day at 03:00`) or as a five-field cron line. See below.
   - **Stop after**, **Memory** and **Skip a run if the last one is still going**.
3. Choose **Check** to see how Caravana read the time, then the submit button.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/schedule-new-dark.png">
  <img alt="The New schedule form: name, app, run in a new copy or the running copy, command, when, and limits." src="../../images/schedule-new-light.png" width="760">
</picture>

### When

Times are UTC. The **When** field takes words such as `every 15 minutes`, `every 2 hours`, `weekdays at 09:00`, `Mondays at 08:30`, `first of the month at 06:00`, or a cron line such as `0 3 * * *`. The four preset links under the field fill it with **every 15 minutes**, **every day at 03:00**, **weekdays at 09:00** and **first of the month**.

**Check** redraws the form with the cron line Caravana understood, the next three run times and the timezone (always UTC). If it can't read the text it says so and suggests `every 2 hours` or a cron line. Caravana shows each time in UTC and, in your browser, also in your local time (for example `14:15 UTC · 16:15 local`). There is no timezone setting.

### Stop after, memory, skip

**Stop after** is a hard limit on one run. A run that goes past it is stopped and counted as failed: "Stopped at the 5 min limit."

A run in a new copy is stopped with its copy. In the running copy, the copy keeps serving, so Caravana stops the command alone, with every process it started, the way it stops a [command that runs past its limit](commands.md#when-a-command-runs-past-its-limit). The run says "Stopped at the 1 min limit." only when a check found no process of the command left. When Caravana can't confirm that, the run fails, with no exit code: "Its command didn't finish in 1 minute and may still be running: Caravana couldn't confirm that it stopped." It reaches you like any failed run, and the command may still be running when the next run starts. In an image with no shell, a command still going at the limit always ends this way, because Caravana has no way to tell which processes are the command's. With **In every copy**, the limit is one time for all the copies together, and the run ends in the copy where it passed. A run that fails this way names that copy: "Its command in copy 1a2b3c4d didn't finish in 5 minutes and may still be running: …".

**Memory** applies to a new copy only (256 MB, 512 MB, 1 GB or 2 GB). If you don't choose, it is the service's memory reservation rounded up to one of those. The running copy keeps its own memory.

**Skip a run if the last one is still going** is on by default: when the time comes and the previous run hasn't finished, the slot is recorded as skipped. Turned off for a new copy, runs may overlap, up to 3 at once; a fourth slot is skipped with "3 runs already going". A schedule in the running copy always skips.

## Run now and Stop

Open a schedule's row and use:

- **Run now** starts one run at once, outside the timer. It is refused if the schedule's rule doesn't allow another run now.
- **Stop this run** (shown while a run goes) asks for confirmation, then stops it. A run you stop counts as stopped by you, not as a failure, and sends nothing. For a run in the running copy, Caravana stops the command with every process it started, as it does [at the limit](#stop-after-memory-skip), which can take up to 45 seconds. When it can't confirm that the command stopped, the run fails instead: "The run was stopped, but its command may still be running: Caravana couldn't confirm that it stopped." It reaches you like any failed run. When the run goes in several copies, the sentence names the copy the command was going in: "The run was stopped, but its command in copy 1a2b3c4d may still be running: …". While Caravana stops a run, the row and the run's page say "Stopping." and **Stop this run** is not shown.
- **Pause** and **Resume** keep the schedule but skip its timer.
- **Edit** and **Delete…**. Deleting removes the schedule and its run history. A run in progress is stopped. In the running copy, Caravana stops its command the same way. The run's record goes with the schedule, so the app's [**Recent actions**](commands.md#recent-actions) list says how the stop went: "Its schedule was removed.", or "Its schedule was removed, and the command may still be running."

A change to a schedule applies from its next run. Earlier runs keep the command they ran.

## A run's page and its output

The strip of marks at the right of each row is the last 14 runs, oldest to newest; each mark links to that run's page. The page says when the run started, how long it took, which service and version it ran, and its **Output**.

- For a **new copy**, the output (the last 64 KiB of each of standard output and standard error) is kept for the schedule's last 100 runs. Caravana removes any of the service's secret values (six or more characters) from it before it is stored. The output is shown only on the run's own page, and the page is never cached.
- For **the running copy**, the output is never kept: the run's page says "This run was in the running copy: its output isn't kept." It records the exit code and the outcome only. If you need the output, run the command with **Run a command** and read it there. Sometimes Caravana can't confirm how such a run ended: see [When a run in the running copy can't be confirmed](#when-a-run-in-the-running-copy-cant-be-confirmed).

A run in a new copy stays alive for two seconds after its command ends, and then ends with the command's own exit code. Without the wait, the output of a command that ends within milliseconds is sometimes lost. The run's time includes the wait, so a command that ends at once reads about two seconds, for example "Finished in 2 s."

A run's page is a record, not a live view. If the run is still going it says "Still running: reload for more." **Logs of last run** opens the Logs page for the run's copy.

## When a run in the running copy can't be confirmed

A run in the running copy starts its command the way **Run a command** does, so it meets the same problem: now and then Nomad answers "exit code 0, no output" before the command has started, or ends the call with an error of its own although the command may have started. Caravana never counts either answer as a finished run, it does not take the error for a command that couldn't start, and it never runs the command a second time. [When Nomad answers before the command starts](commands.md#when-nomad-answers-before-the-command-starts) says how it finds the real exit code. For a schedule the outcomes are:

- **The command ran and its exit code was read afterwards.** The run ends as any run does: "Finished in 48 s." for exit code 0, "Exited with code 3." for another one.
- **The command hadn't started about 15 seconds later.** Caravana stops what was waiting to start it. When it can't stop it, or can't confirm that nothing of it is left, the run fails, with no exit code: "Its result couldn't be confirmed: Nomad answered before the command started, and it hadn't started 15 s later, so it may not have run yet or may still start." Nobody is watching a schedule, so this reaches you like any failed run: a needs-you item and a notification. Check whether the command ran before you use **Run now**.
- **The command never ran.** When Caravana can stop what was waiting to start the command and confirm that nothing of it is left, the run couldn't start instead: "Couldn't start: Nomad didn't deliver the command to its copy within 15 s." It has no exit code, and it reaches you like any failed run. The command didn't run and can't start later, so you can use **Run now** without looking first. A command that waited this way until the run's limit says the same with the time it waited, and never "Stopped at the 1 min limit."
- **The command ran after the early answer and was still going at the run's limit.** Caravana stops it as it stops any run in the running copy at its limit: "Stopped at the 1 min limit." when it checked that nothing of the command is left, a failed run that "may still be running" otherwise. See [Stop after, memory, skip](#stop-after-memory-skip).
- **The image has no shell.** A command that exits with code 0 and prints nothing counts as a finished run, with a note: "Finished in 2 s. Its result couldn't be confirmed: the image has no shell to check with." It opens no needs-you item and sends no notification. Nothing can check such a command, so if it fails after that answer you are not told. When you need to know, have the command print a line when it succeeds, or use an image that has `sh`.

With **In every copy**, the sentence names the first copy with the problem: "Its result in copy 1a2b3c4d couldn't be confirmed: …", or "Couldn't start: Nomad didn't deliver the command to copy 1a2b3c4d within 15 s."

An error from Nomad makes a run in the running copy say it couldn't start only where Caravana runs the command without the script that notes its start, as in an image with no shell. There is then no file to read, and when Nomad refuses to run the command the run says "Couldn't start: the command couldn't start in its copy."

## What a run sees

A run in a new copy has the live version's image and the service's variables and secrets, and the service-name addresses of the app's other services work as in the app. It runs with the [container security](../configure/security.md) the service's copies have. It has no volumes, no ports and takes no traffic. It reads the secrets from a copy Caravana makes for that run and deletes afterwards. It can't read anything the app itself can't.

Caravana starts the command of such a run with a small BusyBox of its own, which a helper task named `caravana-linger` copies into the run before it starts. The image needs no shell for that, and the command is still the image's own program, found on the image's `PATH`. If the program isn't in the image, the run says "Couldn't start: no `rake` in the image." The BusyBox is one of Caravana's [helper images](../reference/settings.md#helper-images): it is pinned by digest, and a server pulls it from Docker Hub the first time a run needs it there.

A run in the running copy is the same environment the service has, volumes included.

## While the app is stopped or deploying

- If the app is **stopped**, a slot for a new-copy schedule waits and is tried again for up to an hour; a slot for a running-copy schedule is recorded as skipped with "the app is stopped". Stopping the app also stops its runs: "Stopped: the app was stopped." For a run in the running copy, Caravana stops the command too, and the run fails when it can't confirm that: "The app was stopped, but its command may still be running: Caravana couldn't confirm that it stopped."
- While a deploy is going, or the app has no healthy version yet, a new run waits until the deploy ends (then it uses the new version). A slot waits for up to an hour and is then dropped.
- A running-copy schedule also waits for a healthy copy to exist.
- If Caravana itself was down when a slot came, it runs the slot once if it is less than an hour late.

## When Caravana stops or restarts

Caravana stops when its service is stopped or restarted, and when it is updated.

When Caravana stops during a run in the running copy, it stops the command first, and the run fails with "The run ended when Caravana stopped." Caravana waits for that stop before it ends, up to 45 seconds. When it can't confirm that the command stopped, the run says so: "The run ended when Caravana stopped, but its command may still be running: Caravana couldn't confirm that it stopped."

If Caravana ended without stopping (a crash, a power loss), the run fails with "Lost while Caravana was restarting, and its command may still be running: Caravana couldn't confirm that it stopped." Nothing stopped the command, so it may have gone on in the copy.

When a run says its command may still be running, look for it in the copy before you use **Run now**: see [When a command runs past its limit](commands.md#when-a-command-runs-past-its-limit).

A **Run a command** that is going when Caravana stops is stopped the same way: see [When Caravana stops during a command](commands.md#when-caravana-stops-during-a-command). Stopping the commands and recording their runs makes Caravana itself slower to stop, up to about 130 seconds: see [On an installed host](../reference/settings.md#on-an-installed-host).

A run in a new copy doesn't depend on Caravana: Nomad keeps running it, and Caravana reads how it ended when it is back. If Nomad no longer has the run by then, it fails with "Lost while Caravana was restarting."

## Built-in backup schedules

Each service with a backup policy appears in the list as `<service> backup`. It is read-only here: it has no **Run now**, **Pause**, **Edit** or **Delete…**, only **Change in Backups**. Its time and retention are set on the app's Backups tab. See [Backups and restore](backups.md).

## Needs you and notifications

- A schedule whose newest finished run failed (exit code other than 0, stopped at its limit, a command that may still be running after its limit or after a stop, a run that ended when Caravana stopped, could not start, or a result that couldn't be confirmed) puts an item on the Apps home's needs-you list: "the last run of `<schedule>` failed", with the reason in Caravana's words, never the command's output. The next successful run clears it.
- A schedule that skipped its last 3 slots in a row is a warning item.
- A run stopped by you is not a failure, unless Caravana couldn't confirm that its command stopped.
- Both go out through your [notification channels](notifications.md) as opened and resolved problems. The Schedules page's footer reminds you of that when you have channels.

See [Monitoring and the needs-you list](monitoring.md) for the list.

## See also

- [Stop, start, restart, Run a command, Terminal, Files](commands.md)
- [Backups and restore](backups.md)
- [Notifications](notifications.md)
