# Changelog

What changed in each release, for people who run Caravana. Newest first. A release's notes on
GitHub are its section here: `tools/release.sh notes <version>` prints it.

Notes are not written here. Each change adds one file in `changelog.d/` (see its README), and the
release gathers those files into the new version's section below and deletes them, so this file holds
released sections only. `tools/release.sh unreleased` shows what the next release will say.

Each section has the changes that matter to a user, in this order and only as needed: Added,
Changed, Fixed, Security, then **Upgrade** when an upgrade needs more than rerunning the installer.

## 0.28.1 - 2026-12-22

### Fixed
- **The page of the server Caravana runs on works when the machine's hostname is longer than the server's name**, as on
  Google Cloud, where a hostname is like `web-1.us-central1-c.c.project.internal`. The page used the hostname, so its
  "SSH and open ports" link said "Server not found", and its banners about SSH logins and open ports, its history of
  clean-ups and problems, and its roles could be missing. The page, the Operator overview and an app's Running tab now
  use the server's name, the one the Servers list shows. The page still opens at the hostname's address.

## 0.28.0 - 2026-12-22

### Added
- **A page for each server that says what on it is open to the internet and who logs in over SSH.** Open a server in
  Operator › Servers and follow "SSH and open ports". It lists the ports that listen on a public address, whose each
  is (SSH, Caravana's own, Docker's, an app's published port, or neither Caravana's nor an app's) and whether the
  firewall lets it in; how SSH is set (password login, root login, key login, tries and port); what Fail2ban holds
  (its jails and the addresses it bans); and the last SSH logins, with the addresses that failed most in the last day.
  Caravana's agent on the server reads it every 5 minutes and nothing on the page changes the server: it shows the
  command to run when something should change. A server Caravana doesn't manage, or whose agent is older, says so;
  rerun the installer on a server to get an agent that reads it.
- **Two new needs-you items for a server.** "SSH on `hel-1` accepts password logins", and "Port `5432/tcp` on `hel-1` is
  open to the internet, and it isn't Caravana's or an app's". Each links to the page, and neither names an address. A
  port an app publishes is its owner's own choice: it is listed on the page and raised nowhere.
- **`GET /v1/servers/{name}/security`** answers the same for the API (owners and admins; deploy tokens are refused),
  and the two items are new kinds of `GET /v1/attention`. API 0.92.0.
- **A deploy token for a whole project, from the project.** A project's settings page has a Deploy token section: give
  the token a name, pick an expiry date if you want one, and choose Every environment or one environment, and it makes the
  same token Settings › API tokens makes with Deploy only. It is shown once, and listed and revoked in Settings › API
  tokens. An app's Deploy token panel points to it.

### Changed
- **A command Nomad never delivered, which Caravana stopped and proved never ran, now says so.** When Nomad answered
  a command early or dropped it and the command never started, Caravana waited about 15 seconds and said it "may still
  start", leaving whatever waited for it in the copy. It now stops what waited for it and, when it finds nothing of it
  left, says "not started": "It never ran: Nomad didn't deliver it to its copy within 15 s, and Caravana made sure it
  won't start later. You can run it again." The copy's action row says "not started" with the cause. A command that
  waited that way until its time limit says the same, instead of "stopped at the limit". A schedule run in a copy in
  that state is `could_not_start`, not `failed`. When Caravana can't prove that nothing is left, the old words stay.
  API 0.91.0 adds `CommandResult.neverRan`.
- API 0.93.3: the description says that a write that asks Nomad answers within the limit too.
- Saving an app that no longer builds from a repository waits at most 3 seconds for its build cache to be deleted. If a
  build is still stopping, the save warns and the cache is deleted with the app.
- API 0.93.4: saving or removing credentials, certificates and backup destinations, ordering a certificate again,
  changing a project or its previews' settings, and pinning a backup answer within the limit too. A DNS zone's save
  gives the provider 15 seconds for all the records it changes.
- **An app's back arrow leads to its project.** The arrow above an app's name now reads
  "← <project> / <environment>" and opens the project on the app's environment, on every tab and at
  every width, instead of going to Home. A long project name is cut so the row stays on one line. The
  page of a deleted app or project says "Back to Home".
- API 0.93.5: saving a server's labels, moving work off a server or letting it take work again,
  deleting a leftover volume, Back up now, Restore, Pin, Unpin and a backup destination's test
  answer within a known limit when Nomad stalls, and say what may have changed. A restore that
  can't reach a place its backup may be in has a code of its own,
  `backup_destination_unreachable`.
- Back up now and Restore of a volume, a SQLite file or an OpenSearch index wait 10 seconds for a
  deploy that is going, then say the app is busy. Scheduled backups and restores wait as before.
- A database restore is on the list of restores as soon as it may have started. A backup
  destination's test and a restore that looks for its backup remove their check job after they
  answer.
- **Delete and Close preview say when a volume backup, a restore or another action still holds the app.** Delete
  now waits up to 35 seconds for the app to be free, long enough for a deploy to end. If a volume backup, a restore
  or another action of the app still holds it after that, Delete deletes nothing and says the app is busy (409
  `app_busy` over the API). Close preview says the same about an app of the preview: the apps before it are already
  deleted, and closing again finishes it. The archives of a deleted static site are deleted in the background, after
  Delete answers.
- **A deploy that Nomad didn't answer in time now says so.** When Nomad was reached but didn't answer within Caravana's
  time limit, the needs-you list, the app's summary and the Deployments tab say "This deploy didn't start: Nomad didn't
  answer in time", and the deploy forms refuse with "Nomad didn't answer in time, so the deploy didn't start", instead
  of "Nomad couldn't be reached". A Nomad that can't be reached still says "couldn't be reached".
- **Run a command answers 503 `stopping` while Caravana is stopping, not 500.** A command asked for as Caravana goes
  down, or one that was running when it did, gets the code `stopping`, with words that say whether the command was
  never run or was stopped as Caravana went down. Only a command that was never run gets a `Retry-After` of 30
  seconds: one that was cut short ran, so check its recent actions before asking for it again. The console's Run a
  command says the same, with the same header. API 0.90.0.
- **A copy's ID in the needs-you list is set in the mono face** where a failed schedule's run names it ("its command
  in copy 1a2b3c4d didn't finish in …"), as the other names in those sentences are. The words are unchanged.

### Fixed
- **Delete says Caravana is stopping, also at its very first step.** A delete that Caravana's stop caught before
  it had read the app answered a server error (500); it now answers 503 `stopping` with a `Retry-After`, as a
  delete caught waiting for the app does. Nothing was deleted.
- **A deploy whose register Nomad answered too late gets 2 minutes before it is called failed.** Nomad can answer
  that it doesn't have a new version and still take it a moment later. Caravana used to believe the first answer: the
  deploy ended failed and the old secret values were put back while Nomad ran the new version. Now Caravana keeps
  checking for 2 minutes after Nomad didn't answer. If Nomad takes the version, the deploy goes on as usual; if not,
  it fails with "This deploy didn't start: Nomad didn't answer in time." Meanwhile the Deployments tab reads "Nomad
  didn't answer in time. Caravana keeps checking whether it took this deploy.", the deploy form shows no message and
  the API answers `202`. The failed-deploy notification comes up to 2 minutes later. API 0.93.1: the description of a
  deployment's `error` says how long it is held.
- A schedule run where Nomad didn't answer in time now says "Couldn't start: Nomad didn't answer in time." instead of
  failing later as "lost while Caravana was restarting". Caravana also removes the run's job and its secrets from Nomad,
  and, while Caravana runs, keeps removing the job for 10 minutes in case Nomad takes the late request.
- When Nomad doesn't answer in time, the alert after Run now, Stop this run, Pause, Resume or Delete on a schedule says
  "Nomad didn't answer in time. Try again in a moment." instead of "Nomad couldn't be reached, or refused. Nothing was
  changed; try again."
- **A page no longer loads for as long as Nomad stalls.** Every page of the console and every read of the API that
  asks Nomad now waits at most 10 seconds for it, in total, and then answers. The page says "Nomad didn't answer in
  time, so …" where it used to say "Nomad can't be reached right now, so …" (the copies, the Deploying now card,
  Files in a copy, the Terminal page, Logs, Requests, the Operator overview and server pages, and the needs-you
  notice), and the API answers 502 `nomad_unavailable` with the same words. A Nomad that can't be reached at all
  keeps its words. Logs Live, a download and the terminal are not cut by the limit.
  API 0.93.2: the description says that a GET that asks Nomad waits at most 10 seconds for it.
- **An action no longer hangs, or loses its answer, while Nomad stalls.** A button or an API write that asks Nomad
  now waits at most 10 seconds for it, in total, and then answers: the deploy didn't start, the app wasn't
  restarted, the command wasn't run, a server can't be removed or joined, the console's address can't be changed,
  or a secret provider, a notification channel or a DNS zone wasn't tested, each with "Nomad didn't answer in time". Stop, Start, deploy
  and Run now still run to their end on their own time, with what was already spent waiting taken off. Servers'
  reports no longer queue behind each other when Nomad stalls. A secret provider's test now gives the provider 15
  seconds (30 before), and so does a DNS zone's test. Changing a server's labels or moving its work, and backups and
  restores still wait as long as before.
- A deploy that used all its time on a stalled Nomad now answers before the server's 30 s limit: putting the old
  secrets back could add 10 seconds after it, and now ends at most 3 seconds past the deploy's time.
- A DNS zone's Test no longer says Cloudflare could not be reached when it was Nomad that didn't give the zone's
  token; nothing is stored as that test's result.
- **Saving a secret no longer hangs, or loses its answer, while Nomad stalls.** Credentials, certificates, team and
  preview passwords, Git access, backup destinations, DNS zones, registries, secret providers, notification channels,
  pinning a backup and a domain's **Try again** now wait at most 10 seconds for Nomad and then say what may have
  happened and what to do. When Nomad took a new password without answering, it is shown; when it didn't or can't be
  told, the old password stays and Caravana keeps writing it back until Nomad takes it. A certificate or a
  notification channel that wasn't saved has what was written of it removed afterwards.
- **A Nomad that answers with an error is no longer called unreachable.** Adding or removing a server, the console's
  address, a DNS zone's test, a domain's **Try again**, Git access and Restart say "Nomad answered with an error" and
  what it said. Removing a registry, a DNS zone, a secret provider or a notification channel says what is still listed.
- **Stopping a run in a running copy now stops its command.** Stop on a schedule run in the running copy, removing the
  schedule, stopping the app, Caravana stopping, and a closed Run a command request used to end only Caravana's wait:
  Nomad doesn't stop a command when its exec ends, so the command went on in the copy while Caravana said it was
  stopped. Caravana now stops it, with every process it started that stayed with it, as it does at the limit, and
  says "stopped" only when a check finds nothing of it left. When that can't be confirmed, the run fails ("The run
  was stopped, but its command may still be running: Caravana couldn't confirm that it stopped.") and the copy's
  action says "and the command may still be running". A run that Caravana left open when it crashed says the same.
  Caravana waits for these stops when it is stopped normally (up to 45 seconds per command).
- Saving a server's labels with Nomad unreachable says the labels are saved and not yet applied,
  instead of failing.
- Deleting a leftover volume again after Nomad didn't answer finishes it, and the activity feed
  says the data may already be gone instead of that nothing was deleted.
- **A command whose exec Nomad ends with an error is no longer called "couldn't start".** Nomad sometimes ends
  the exec of Run a command, or of a schedule that runs in the running copy, with an error after the command has
  started. Caravana now reads how the command ended from its result file, as it does when Nomad answers too early:
  a schedule run shows the command's real exit code instead of "could not start", and the command is never run twice.
  An exec Nomad refuses outright is now reported as unconfirmed (`not_started`) after about 15 seconds instead of at once
  as "couldn't start": for a command in a running copy, `failedToStart` and `could_not_start` now mean only a program
  that couldn't start in an image with no shell.
- **A Team-only password shown by a deploy that Nomad didn't answer in time now stays when that deploy fails.** Such
  a deploy shows the domain's new password at once; if Nomad still had no new version 2 minutes later, the deploy
  failed and the password was deleted, so the one you had copied no longer worked and the next deploy showed another.
  Now the password stays: the next deploy uses it and shows nothing new.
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
- **A command that runs past its limit is now stopped.** Run a command (after a minute) and a schedule that runs in a
  copy (at its "Stop after") used to leave the command running in the copy while saying it was stopped: Nomad doesn't
  stop a command when its time runs out. Caravana now stops it, and every process it started that stayed with it (a
  daemon that detaches itself into a session of its own is not stopped), and says "stopped" only when a check finds
  nothing of it left. When that can't be proven, the result says the command "didn't finish in
  time and may still be running: Caravana couldn't confirm that it stopped", and a schedule run in that state is a
  failed run. `runCommand` answers `stopped` (API 0.89.0).
- **Run a command's answer arrives when the command takes more than 30 seconds.** The server cut every answer at 30
  seconds, so a command that ran longer (up to its one-minute limit) answered nothing, in the console and through the
  API.
- **The Updates page shows who installed what a needed reboot is for, also on its first load and while the host's
  files are read again.** It could show the reboot without "Installed by …", or, when apt's history couldn't be read,
  with the previous reboot's.
- **A command whose wrapper never got its input is now stopped, and Caravana says so.** When Nomad started a
  command's wrapper without delivering its input, the wrapper waited past the limit and Caravana could neither
  stop it nor prove anything: the run said it "may still be running" and the wrapper stayed in the copy. The
  wrapper now marks itself before it waits, and Caravana stops it and finds none of it left. The command itself
  never ran, and is still never run twice.
- **A copy that Nomad lost, or that is still pending, no longer proves a command stopped.** Caravana took any copy
  that wasn't running as "nothing of the command is left" and called the command stopped, though a lost copy's
  container can still run on a server Nomad can't reach. Only a copy that is gone, or whose allocation completed or
  failed, counts now; otherwise the run says the command may still be running.
- When Nomad stalls, Run now on a schedule (in the console and through the API) now answers with "Nomad didn't answer in
  time" instead of the request being cut off with no answer at all. Caravana removes the run's job and its secrets from
  Nomad in the background, after the answer, and keeps trying while Caravana runs.
- **A deploy whose register Nomad answered too late is followed, not called failed.** When Nomad took the job but
  answered after Caravana's time limit, the deploy said "Nomad didn't answer in time" and put the old secret values
  back while the new version rolled out. Caravana now checks whether Nomad has the job. If it does, the deploy goes on
  as usual. If Nomad can't say yet, the Deployments tab says "Nomad didn't answer in time. Caravana keeps checking
  whether it took this deploy." until it can. API 0.92.1: a pending deployment may hold that error meanwhile.
- **A Nomad call that ran out of time no longer says that Nomad is unreachable.** When Nomad doesn't answer before a
  deploy's or a request's time is up, the error now says that Nomad at its address didn't answer in time, and a call
  cancelled because its page was closed or Caravana stopped says it was cancelled. "Nomad is unreachable" is kept for
  a Nomad that can't be connected to. Both are still answered and recorded as Nomad being unavailable, as before. So a
  Run a command whose call to Nomad was cancelled now ends "cancelled", and a self-backup that reaches its time limit
  while it reads Nomad says that it took too long and was stopped.

### Upgrade
- **Rerun the installer on each server to get an agent that reads SSH and open ports.** On the first server, Update in
  Operator › Updates (or the installer command); on a joined server, its join command again. Until then its page says
  the agent is older. After the rerun, a server that accepts password logins over SSH, or has a port open to the
  internet that isn't Caravana's or an app's, shows the new needs-you items and notifies its channels at once.
- **Once the agents are updated, roll the console back only together with the installer of the same version on every
  server.** A console older than this one refuses the syncs of a newer agent, so its servers would read as not
  reporting.
- Stopping or updating Caravana now waits for the commands running in copies to be stopped (45 seconds at most per command, about
  130 seconds for the whole stop).
  Runs and command actions that a Caravana left open when it stopped without settling them are now settled as
  failed, saying the command may still be running: check the copy (for example with `ps` in Run a command).
- API clients that delete an app (`DELETE /v1/apps/{id}`) or close a preview (`closePreview`) while a volume backup or
  a restore runs now get 409 `app_busy` after 35 seconds instead of waiting for it. Retry when it ends.
- **The installer rewrites Caravana's systemd unit with a longer stop timeout.** A clean stop can take up to about
  130 seconds while Caravana stops the commands it runs in copies and settles their runs, past systemd's default of
  90 seconds, so systemd killed Caravana before the runs were settled. The unit now has `TimeoutStopSec=150`; rerunning
  the installer writes it and reloads systemd, nothing else is needed.

## 0.27.0 - 2026-12-07

### Added
- **A deploy token for a whole project.** In Settings › API tokens, "Deploy only" now takes a project, optionally one
  environment and optionally one app (`scope: {project, environment?, app?}` in `POST /v1/tokens`). With no app, the
  token deploys, creates, reads and promotes every app of the project, also ones made later, and lists the project's
  apps. With an environment it stays there: it is refused on the other environments, promotes only into its own, and
  opens no previews. It can't do anything a deploy token couldn't (stop, delete, terminal, run a command, tokens,
  settings, people), and it never does more than the person who made it. Tokens made before keep meaning one app in
  every environment of its project.
  A token for one environment may only use the secret references the apps of that environment already have, so it
  can't define an app in staging that reads a production secret.
- **Where Caravana connects** (GitHub issue #54): a new page of the guide lists every address Caravana, its jobs and
  Traefik connect to on their own, why and when, and how to turn each off or point it elsewhere, for a firewall's
  allow list or a restricted network.
- **`CARAVANA_DNS_RESOLVERS`** (`-dns-resolvers`) chooses the DNS resolvers the domain checks ask besides the
  server's system resolver: `system` for the system resolver only, or a comma list such as `10.0.0.53,10.0.0.54:5353`.
  Empty keeps `1.1.1.1` and `8.8.8.8`. Set it in a second environment file, since the installer rewrites
  `caravana.env`.

### Changed
- **The template catalog built into Caravana is now catalog 2026.12.04.** Wazuh's `manager` service asks for
  `SYS_CHROOT` with `cap_add`, which hardened defaults leave out and without which Wazuh's daemons don't start, and
  its health check waits up to 10 minutes for the manager's API. Wazuh now needs Caravana 0.27.0. A Wazuh app
  installed from an earlier catalog needs `sys_chroot` added to its `manager` service before you turn hardening on
  for it. Weblate is built in.
- **Template health checks take readable durations.** A catalog template's `health` may write
  `interval`, `timeout` and `startPeriod` as duration strings such as `"30s"` or `"10m"`, as well as
  the nanoseconds it took before. `caravana template bundle` still writes nanoseconds, so a catalog
  bundled from strings is read by older Caravana releases too.

### Fixed
- **An OpenSearch backup or restore no longer fails at its first step on a busy server.** Nomad sometimes reports that a
  command in the container ended before it started, while it in fact runs on with its output lost. The two short steps
  that prepare the snapshot folder were then run again, and when every try was answered that way the run failed with
  "no answer from the container". They now keep a result file, as the other steps do, and Caravana reads there how they
  ended.
- **The project page offers Promote to only where you may deploy.** Its environment panel listed a "Promote to"
  button for every promotable app, so a person with only view on the target environment pressed one and was refused.
  It now lists an app only when you may deploy on its counterpart in the target environment, as the app's header does.
- **A task that ends at once no longer loses its output now and then.** Nomad's Docker driver sometimes drops what a
  container printed when it exits within milliseconds, so a schedule run, a build, a backup or a backup check that
  ended at once could show no output, or no reason for its failure. Caravana now keeps such a task alive for two seconds
  after its command ended, with the command's own exit code, so its output is kept. A schedule run adds a small helper
  task that copies a busybox into the run (`CARAVANA_LINGER_IMAGE` pins another one by digest), and a run whose program
  isn't in the image still says "Couldn't start: no `x` in the image".
- **The promotion preview refuses what the promotion would refuse.** Opening a promotion's page in the console, or
  calling `POST /v1/apps/{id}/promote/preview`, used to answer as if the promotion would work for a person
  without deploy on the target environment, or for a deploy token that would bring in a secret reference it may not
  use. The preview now answers with the same refusal, on the promote page and as `403 not_allowed`.
- **OpenSearch backups and restores no longer report success for a command that never gave an answer.** Nomad sometimes
  reports that a command in the container ended before it started, while it in fact runs on with its output lost.
  Caravana took that for a good snapshot or restore, so a backup could end with no snapshot to upload and a restore
  could restore nothing. It now follows such a step in its result file until it ends, runs a step again only when it
  never started, and says "no answer from the container" when it never gets one.
  Nomad can also start such a command without the input Caravana sends it (the backup destination's credentials or the
  cluster's login), which made a restore fail with a false error about the destination. Each of these steps now checks that
  its input arrived, before it changes anything, and is run again instead of failing when it did not.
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
- **SQLite backups and restores follow a command Nomad answered before it ran.** Nomad sometimes reports that a command
  in the container ended before it started, while it in fact runs on with its output lost. A SQLite backup could then fail with
  "the size of the copy is unreadable" or "the object of the backup is unreadable" although the upload went on, and a
  restore's staging step could be taken for a success without having run. These steps now follow the command in its result
  file until it ends (an upload until its old backups are removed too), run it again only when it never started or
  never got the destination's credentials, and say "no answer from the container" when it never gives one.
- **An OpenSearch backup whose upload Nomad answered early now records what retention did.** The upload printed the backup's
  name before it removed the old backups, and a backup that followed the command in its result file stopped reading there, so
  the backups that retention deleted stayed listed and its warning was lost. The upload now ends with a line of its own after
  retention, and a backup is taken as uploaded only once that line is read.

### Security
- **Apps run with a documented minimum** (GitHub issue #49). A new app's containers keep 8 Linux capabilities
  (chown, dac_override, fowner, fsetid, kill, setgid, setuid, net_bind_service) instead of Docker's 13, can't
  gain privileges through setuid programs, and may run at most 4096 processes. A service that needs more asks for
  it in its definition (Compose `cap_add`, `cap_drop`, `read_only`, `security_opt: [no-new-privileges:false]`,
  `pids_limit`, or the API's `security`); each deploy names what a service asks for beyond the default, and the
  app's Services page lists it. Caravana's own helper tasks (service names, volumes, backups, SQLite copies,
  sites, scans) run with their own smaller set.

### Upgrade
- Apps that exist when you upgrade keep running with Docker's defaults, also after their next deploy, until you
  turn hardening on in the app's Services page (or `PUT /v1/apps/{id}/hardening`). The deploy after that replaces
  every service; a service that fails its health check reverts as any failed deploy does, and you can add the
  capability it needs or turn hardening off again.
- The first deploy of each app after the upgrade replaces the services that have a helper task (most have the
  service-names one), once, because the helpers' settings changed. The apps' own containers run as before.
- Schedule runs now pull BusyBox 1.37 (musl) from Docker Hub on their first run. A host that keeps Caravana's own
  images in a registry of its own sets `CARAVANA_LINGER_IMAGE` to its copy, pinned by digest. Backup jobs take the
  change at each app's next deploy.

## 0.26.0 - 2026-12-03

### Added
- **Updates only by hand** (GitHub issue #50). Install with `--manual-updates` and Caravana is only ever
  updated by running the installer on the server: the Updates page shows that command instead of the
  **Update** button, the API refuses an update with `update_unavailable`, the automatic patch updates
  don't run, and the server's updater refuses every request. `--console-updates` turns it off.
- **A newer version of a pinned image is told, even with version checks off.** When a service runs a
  version tag such as `2.5.12` and its newer versions are off, the daily image check (and Check now)
  still looks at the registry and the Security tab says when a newer patch (`2.5.13`) or a newer minor
  (`2.6.1`) is out, with a link to turn newer versions on for that service. It is only a hint: that
  version is not scanned, not offered as an update and not listed under Needs you. The API shows it as
  `newerVersion` on the app's scan and on its image updates.

### Fixed
- The Security tab labels the list of findings with the right word for one finding: "1 finding", not
  "All 1 findings".
- **Every app shows how many critical findings its images have again, and how many an update fixes.**
  Since image updates, an app's tag under its status counted only the findings an update fixes or that
  are known exploited, so an app with many critical findings and no update showed nothing. The tag now
  counts every package with a fixable critical finding (else the high ones), whatever the notify level, adds
  "update fixes 120" when a scanned update exists, and is marked only when there is something to act on at the
  notify level: an update, or a known exploited finding. Without either it is a plain count with no mark. The
  needs-you list still raises only what can be acted on.
- **A narrow screen no longer scrolls sideways because of an app's tabs.** The words a screen reader hears for a
  tab's mark could reach past the tab row and widen the page on a phone.

### Security
- **Signed releases.** Every release's `SHA256SUMS` is signed with Caravana's release key
  (`SHA256SUMS.sig`), and every file has a GitHub build provenance attestation. The installer and the
  updater install nothing whose checksums the key didn't sign. The install guide shows how to check a
  release by hand.

### Upgrade
- The updater of an earlier version doesn't check signatures itself; the installer it runs for this
  release fetches the signature and checks it, and the updater this release installs checks every later
  one. A server installed from a build of your own (not a published release) trusts only that build's
  key: run the release's installer on it once.

## 0.25.2 - 2026-12-02

### Added
- **A service can have longer than 3 minutes to pass its first health check** (GitHub issue #53). An app that runs
  database migrations when it starts used to be marked unhealthy after 3 minutes and its first deploy failed. A service
  now has a start period, from 30 seconds to 30 minutes: **Configure › Services** has **Start-up time** in its health
  check, the API has `health.startPeriod`, and a Compose file's `healthcheck.start_period` is used when it
  is more than 3 minutes. The rollout's progress deadline grows with it. A service that doesn't set one is deployed
  exactly as before.

### Fixed
- **A service reaches any other service of its app by name, even one that declares no port**
  (GitHub issue #51). A Compose file whose `db` or `redis` has no `ports` or `expose` used to leave
  that service without a name, so `db:5432` didn't resolve, unlike in Docker Compose. Every service
  now answers to its name inside its app and to `<app>-<service>` across its project and
  environment, and you write the port the container listens on. An app with no service that
  declares a port now claims its own name too, when it has a single service. An app gets this at its next
  deploy, which replaces the copies of its services that declare no port once.
- **"Saved." sits inside its settings form.** The notice at the top of a settings form (an app's Image updates, Operator ›
  Security, Caravana backup) had its mark against the panel's left edge; it now has the rows' inset.

### Upgrade
- The first deploy of each app after upgrading replaces, once, the copies of its services that declare
  no port (workers, a database without `expose`), even when nothing else changed. A port-less service
  with a volume stops and starts again then, so deploy such apps at a quiet moment.

## 0.25.1 - 2026-12-02

### Added
- **Caravana backs itself up, and a backup can be restored.** Every day (03:00 UTC by default) Caravana writes its
  database and the Nomad Variables it owns (your apps' secret values, registry, notification, DNS and destination
  credentials, uploaded certificates) into one encrypted file in your default backup destination, and keeps the newest
  14. The file is encrypted to a **recovery key** you make once in Operator › Caravana backup; Caravana keeps only its
  public half, so neither the bucket nor the server can read a backup, and the key is shown once. A failed backup, no
  recovery key and no good backup for 48 hours reach the needs-you list and your notification channels.
- **`caravana admin restore`** restores such a backup on a host before Caravana starts (`--list`, `--latest`,
  `--object`, `--replace`), and the installer's **`--restore`** does it on a new server. It reads and checks the whole
  file before it writes anything. Caravana then redeploys every app one at a time, and Operator › Caravana backup shows
  the restore and restores each service's newest backup in one step. Starting an app whose job Nomad no longer has
  deploys its last version again. See "Backing up Caravana" in the guide.

### Upgrade
- Make the recovery key in Operator › Caravana backup, and keep it off the server: nothing is backed up until it
  exists.

## 0.25.0 - 2026-12-01

### Added
- **A weekly check of the images Caravana pins.** Every image Caravana runs for you (Caddy for static sites, rclone, BusyBox, SQLite,
  Grype, BuildKit, Git) is scanned each week, and an issue in Caravana's repository lists any fixable vulnerability and whether
  upstream already has a fixed image. Caravana's own build of Caddy for static sites (`ghcr.io/cosmic-chimps/caravana-static`, no
  operating system packages, published with an SBOM and a build attestation) is made by the same repository every week.
- **Newer images that fix the findings.** With the image scanner installed, Caravana looks every day (and on Check now) for a newer
  image of each running service: the tag now points to another image, or, when you turn it on for a service, a newer patch or minor
  version is out (never a new major version). It scans the newer image before anything runs, and when it fixes critical or high
  findings and adds no critical one, the app's Security tab offers **Update**, which deploys exactly the image it scanned and
  replaces only that service's copies.
- **Automatic image updates, per app.** Image updates on an app's Security tab can update on their own when the tag points to a
  newer image, or also to a newer patch version, optionally only in one UTC hour. A failed update is rolled back as any deploy and
  isn't tried again until the tag points elsewhere; the history says "by image updates", and notifications go out as for any deploy.
- **Rebuilds for your own images.** A service built from Git offers **Build again**, and every build now takes the newest base image
  (`FROM` is always looked up). A service your CI builds links to the guide's recipe for a weekly rebuild in CI.
- **API 0.77.0**: `getImageUpdates`, `putImageUpdateSettings`, `checkAppImageUpdates`, `checkImageUpdates` and `updateImages` (a
  deploy token may update its own app); the newer image on scans, needs-you items and deployments.
- **A domain that stays on "waiting for Let's Encrypt" now says why, and has Try again.** Traefik orders a
  certificate when a route appears and not again until its configuration changes, so an order that failed while DNS still pointed at an
  old server left the domain on Traefik's own certificate for good, with nothing said. Caravana now reads the failed
  orders from Traefik's log and keeps only the kind of problem, its status, the address the issuer reached and the
  time (never the issuer's text). The row says **certificate refused** ("refused 14:20 UTC"), its banner and detail say the reason and what to check, and **Try again** makes Traefik order again
  without a restart or a deploy (for a person who may deploy the app). It makes Traefik retry every certificate it
  lacks, each failed order counts against its own domain's limit of 5 failed checks an hour (shown, with the time to try
  again), and orders are at least five minutes apart.
  Caravana also orders again by itself, at most once an hour for a domain, when its DNS starts pointing here, and the
  Add domain panel says "ordered once DNS points here" for a domain whose DNS isn't. The needs-you list and the
  notification channels get a new item, `domain_cert_refused`. API 0.80.0: `orderCertificate`
  (`POST /v1/domains/{host}/certificate/order`, 202), `certificate.lastError`, `orderedAt` and `orderedBy` on a domain,
  the codes `no_certificate_issuer`, `domain_not_served`, `certificate_present`, `domain_dns_not_here`,
  `certificate_rate_limited` and `certificate_order_too_soon`.
- **A static site gets its address from CI.** The API's site upload takes `?domain=<host>`, and `caravana deploy --site`
  takes `--domain`: a new site is made with that domain, and a site that doesn't have it yet gains it, so a site made from
  CI is served at its address without a visit to the console. Adding a domain needs maintain on the app's environment,
  as it does anywhere else; a host another app has is `409 domain_taken`.

### Changed
- **A site follows Caravana's image.** A site on an image Caravana pinned takes the newer one at its next deploy, and after an update
  Caravana redeploys each running site on it by itself (the history says "by Caravana"). A site made with your own
  `CARAVANA_STATIC_IMAGE` keeps it.
- **Findings in Caravana's own images say so.** On an app's Security tab they read "Caravana's own image (Caddy for static sites)",
  with no "rebuild the image" advice, and they no longer mark the app. Admins see one needs-you item per image instead of one per
  app and package. A deploy is never refused for a fixable critical in Caravana's own image: it warns instead.
- **Needs-you raises only what can be acted on.** A vulnerability is listed when an update fixes it or when it is known exploited.
  Every other finding stays counted on the app's Security tab and on Operator › Security, and no longer opens a notification or
  marks the app.
- **The advice for a domain behind Cloudflare's proxy that "already is set" now says press Try again**, where it said to
  remove the domain and add it back (docs and the row's detail).
- **A domain behind Cloudflare's proxy with no certificate yet says how to get one.** It used to read "DNS points
  elsewhere … change the record", which would have meant turning the proxy off. Its row now says **proxied, no
  certificate**, a warning (visitors reach the app through Cloudflare in its Full mode), and gives two ways
  through: let Let's Encrypt reach the server (SSL/TLS mode Full, no HTTPS redirect for
  `/.well-known/acme-challenge/`), or upload a Cloudflare origin certificate with Full (strict). The needs-you item
  and the notification say the same, and the API's `domain_dns_elsewhere` item has `level` (`warning` behind
  Cloudflare's proxy, else `failed`). API 0.79.0.
- **Tab indents the Compose file.** In the Compose file editor (New app › Compose file, Deploy from Compose, and Source of an app
  edited through its file) Tab inserts two spaces, or indents each selected line, Shift+Tab takes them back and Enter keeps the line's
  indentation. Press Esc, then Tab, to move on to the next field. Ctrl/Cmd+Z undoes an indent.
- **Links that leave the console open in a new tab and say so.** An app's address (in its header
  and on the Apps home), a CI run, an advisory, the release notes, the guide and a
  template's upstream all open in a new tab, with the external-link icon after the text and
  "opens in a new tab" for screen readers. Links inside the console still open in place.
- **A kept Compose file's app says where secrets live.** Its Variables & secrets page names the form **Add or change a secret**,
  each plain variable links to the file on Source ("change in the file"), and the lede counts one row per service and name. Source
  lists the secrets kept outside the file, and a file that puts a secret's name in its `environment:` is refused at the file, in
  words that name the variable and its service.
- **A page whose sign-in ended no longer stays with its data on it.** When you sign out in another
  tab, are removed, or your session runs out, an open console page goes to the sign-in page, which
  brings you back to it. A page with something typed in a form stays instead, with the rest of the
  page hidden and a way to sign in again in a new tab, so what you typed can still be sent.

### Fixed
- **Every select's arrow has room.** The console draws its own down chevron, 12px in from the right
  edge like the field's text on the left, the same in Firefox, Chrome and Safari and in both themes;
  before, Chrome and Safari drew the arrow against the border. The automatic update hour on Operator ›
  Updates is now a field like every other select.

### Security
- **A newer builder for builds from Git.** Builds run BuildKit 0.35.1 (it was 0.26.2), the rootless image, on amd64 and
  arm64. Of the 203 fixable high or critical vulnerabilities the earlier image had (among them the Go standard
  library it was built with, OpenSSL, PCRE2 and zlib), 3 remain, which BuildKit has no fixed release for yet. This matters because a build clones with the app's
  deploy key or token and pushes with the registry's credentials.
- **A newer rclone helper image.** The rclone image that backs up databases and volumes, copies backups and downloads
  static sites is now rclone 1.76.0 on Alpine 3.24.4 (it was rclone 1.71.2 on Alpine 3.22.2). Its fixable high or
  critical vulnerabilities go from 139 to 9: all of its Go code's and musl's are gone, and most of zlib's and OpenSSL's.
  The 9 left are zlib's and OpenSSL's newest advisories: Alpine has fixed packages, but no rclone image has them yet.
- **The SQLite helper image moves to the newest `alpine/sqlite`** (Alpine 3.24.4), which fixes none of its 9 fixable
  vulnerabilities: it has the same zlib and OpenSSL as before, and no `alpine/sqlite` image has the fixed packages yet.
  Both images run on amd64 and arm64.
- **A newer image scanner.** The image scanner add-on now runs Grype 0.122.1 (it was 0.117.0). Its own fixable high or
  critical vulnerabilities go from 30 to none: the Go standard library, `golang.org/x/net`, `golang.org/x/crypto`, gRPC,
  containerd, go-jose, `klauspost/compress` and `andybalholm/brotli` it was built with all have fixes in it. This matters
  because the scanner pulls private images with your registry credentials. It runs on amd64 and arm64.
- **Sites are served by Caravana's own image.** A static site now runs on `ghcr.io/cosmic-chimps/caravana-static`, Caddy
  built by Caravana's repository with only the Caddy program and a MIME types file in it, published with an SBOM and a
  build attestation. Caddy's official image it replaces had 11 fixable high or critical vulnerabilities and no fixed
  release yet; the new one has none.

### Upgrade
- Nothing to do: the next build pulls and uses the new builder, and it reuses the app's existing build cache. A
  builder you set yourself with `CARAVANA_BUILDER_IMAGE` stays as it is.
- A build log may now show the warning "failed check for fsverity support" when it reads the cache. It is harmless:
  the new BuildKit checks whether the host's file system supports fsverity, and carries on without it.
- An app takes the new helper images at its next deploy: the services that run one (a volume, a SQLite or OpenSearch
  backup, a static site) get new copies once then, and the others keep running. The timed PostgreSQL, MySQL and MongoDB
  backups also move at the app's next deploy; restores, backup copies and destination checks use the new rclone at once.
- Nothing to do: the next scan uses the new scanner, and it keeps the vulnerability database already downloaded (the
  database format is the same). The Security page names the scanner 0.122.1 once a scan has run with it.
- The first scans with the new scanner may add or drop a few findings, since Grype matches packages a little
  differently between versions: a few "needs you" items, and their notifications, may open or resolve once without any
  image changing.
- Nothing to do: a minute after the updated Caravana starts, it redeploys each running site that is on Caravana's earlier
  image (the history says "by Caravana"), and every later deploy of a site takes the new image too. A site made with your
  own `CARAVANA_STATIC_IMAGE` keeps it.
- Sites now pull their image from `ghcr.io`, not Docker Hub. A host whose firewall or proxy lets only Docker Hub through
  needs `ghcr.io` allowed too, or `CARAVANA_STATIC_IMAGE` set to an image it can reach.
- A site's copy has no shell any more (the image holds only Caddy): Terminal says "no shell found in this image" and
  Run a command fails to start.
- If Settings › Registries has an entry for the whole of `ghcr.io` with credentials, sites pull with them. The image is
  public, so any valid token works, but an expired or revoked one makes the pull fail. The entry's **Test** shows that;
  renew the token, or limit the entry to your own path (`ghcr.io/<your org>`) so the site image pulls without credentials.

## 0.24.0 - 2026-11-30

### Added
- **Static sites without an image.** Upload one HTML file, a `.zip` or a `.tar.gz` of a folder (a landing page, a mockup,
  an exported docs folder, a front end's `dist/`) and Caravana serves it with Caddy: New app › **Static site** in the
  console, `PUT /v1/apps/{id}/site` in the API (API 0.75.0), `caravana deploy <app> --site <file|folder>` from the CLI,
  and the input `site:` of caravana-action. A site app's Deployments tab has **Upload a new version**. The upload is
  checked first, and each refusal names the file at fault: a path that climbs out, a link, more than 50 MB uploaded or
  200 MB unpacked, more than 10 000 entries, a zip bomb.
- **Each upload is a deploy like an image's.** The same files always give the same archive, named by its SHA-256, so
  sending the same files again changes nothing, and a version can be rolled back to and promoted to another environment.
  Domains, Team only, previews, Requests, Logs and Monitoring work as for any app. A **single-page app** setting serves
  `/index.html` for every path the site has no file for.
- **The site is kept in one of your backup destinations**, under `_sites/<app>/`, not on the server: a copy that moves to
  another server, or starts while Caravana is down, fetches it from there with the destination's key, which only the
  site's download task can read. Give that destination a key limited to its bucket. The archives of the newest versions
  are kept (as many versions as the clean-up keeps images for), and deleting the app deletes them. A static site needs a
  backup destination. The setting `CARAVANA_STATIC_IMAGE` pins another Caddy image by digest; the default is Caddy 2.11.9.

### Changed
- **A deploy replaces only the copies of the services it changes.** Before, every deploy restarted every service of the
  app, so saving one service of a three-service app stopped and started a database that had nothing to do with it. Now a
  service is replaced when its definition (image, settings, health check, domains, files…) or the values of its secrets
  change, and the others keep running untouched. Adding a service starts that service alone and removing one stops it
  alone, except when an app goes between one service with a port and two (the service that had the port is replaced too,
  since it stops or starts answering to the app's name across its environment). A deploy while no good version runs (the last one failed)
  replaces every service. Changing
  a number of copies adds or stops copies without replacing the others, except going between one copy and two, which
  replaces that service once.
- **A deploy that changes nothing restarts nothing** and makes no new Nomad job version: its entry in the history carries
  the live version's number and says no copy was replaced. That includes **Redeploy this version** of the live version and
  **Deploy** or an API or CI deploy with the same images: if you relied on one of those to restart an app's copies, use
  **Restart** (or the API's `restartApp`). The history says which services each deploy replaced, and the API's
  deployments have a new `replacedServices` list (API 0.74.0).

### Fixed
- **A browser tab names the app, not its ID.** Every page of an app titles its tab with the app's name and the page:
  "web · Deployments", or "web (Shop › staging) · Deployments" for an app outside Default › production, where the
  tab used to read "shop--staging--web deployments". Configure's sections, the build log, Stop ("Stop the app"),
  Promote ("Promote to production"), Files and Terminal read the same way.
- **A connection's Edit form fits its box.** Editing a backup destination, a secret provider or a DNS zone opened a
  narrow box whose inputs were squeezed to a sliver beside their labels. The labels now sit above full-width inputs.
- **Backup jobs take a destination's new settings without a save.** At each start Caravana points every service's
  backup job at its destination again, writing only what changed. A release that changes how a destination is reached
  (such as the Google Cloud Storage fix) now reaches the scheduled backups already deployed, with no need to open
  Settings › Backup storage and save.

### Upgrade
- The first deploy of each app after the upgrade still replaces every service's copies once, since the jobs from before
  don't say what each service ran.

## 0.23.5 - 2026-11-29

### Changed
- **An app's image findings have their own Security tab.** The panel that was on the Deployments tab is now the
  last tab of the app, shown only while the image scanner is installed, with the same mark and count as the tag on
  the Apps list. Each history entry's vulnerability count and the needs-you links lead to it.

### Fixed
- **Backups to Google Cloud Storage work.** A backup destination at `storage.googleapis.com` failed every Test and
  every backup with "SignatureDoesNotMatch" or "Forbidden", whatever the key's rights: Google rewrites a header after
  rclone signs the request. Caravana now gives rclone its Google Cloud Storage settings for that endpoint. Other
  S3-compatible destinations are unchanged.

### Upgrade
- After updating, open Settings › Backup storage and save each Google Cloud Storage destination once (the secret
  key can stay empty), so the scheduled backup jobs already deployed get the new settings. Test works at once.

## 0.23.4 - 2026-11-29

### Added
- **Browse and download the files inside a running copy.** Each copy on the Running tab has a **Files** link next
  to Terminal. It lists the folders Nomad keeps for the copy (`alloc` with `data`, `logs` and `tmp`, and one
  folder per task with `local` and `tmp`, where a service's own files are), shows a text file up to 512 KB on the
  page and downloads any file. The container's own files and its volumes are not in that directory: the page says
  so and points to the Terminal. A task's `secrets` and `private` folders are never listed or read, and links are
  never followed (Nomad itself follows a relative link into `secrets`). Viewing or
  downloading a file is recorded in the audit log (`read a file`, with the copy, the path and whether it was a view or a download, never the content; a listing isn't, nor the page of a file too large to show). It
  needs the maintain role, like Run a command. The API has `listCopyFiles` and `downloadCopyFile` (0.69.0). It
  needs no policy change: the policy has had `read-fs` since volume backups.
- **Four more kinds of notification channel**: Microsoft Teams (a Workflows webhook), Mattermost (an
  incoming webhook), Gotify and Pushover, beside ntfy, Slack, Discord, webhook, email and Telegram. They
  use the same queue, retries, delivery history, Send a test, Pause, Edit and Remove. Gotify and Pushover
  have a priority for what needs you (the calm messages are sent quieter); tokens and keys are kept in
  Nomad's secret store and never shown again.
- **Server load alerts**: a server whose CPU or memory stays at or above 90 % for 10 minutes is now an
  item on the needs-you list (`server_cpu_high`, `server_memory_high`, a warning, one per server), told to
  your channels as "opened" and "resolved" like the disk. The limits (50 to 99 %) are set in Settings ›
  Notifications › Server load, or with `PUT /v1/alerts/settings`.
- **Apps of one project and environment reach each other by name.** Every service with ports answers
  to `<app>-<service>` for the other apps of its environment, and to `<app>` when it is the app's only
  service with ports: the PostgreSQL template installed as `postgres` is reached at
  `postgres-postgres:5432`, and a lone Postgres service in an app named `postgres` at `postgres:5432`. A name two
  services claim answers to neither, and says so. Configure's Overview, the Running tab, the template's
  installed notice and `getApp`'s `addresses` say where each service answers.
- **A remote command line for CI and scripts.** `caravana apps`, `app`, `deploy`, `redeploy`, `wait`, `logs`,
  `promote` and `status` call the API with a token (`CARAVANA_URL` and `CARAVANA_TOKEN`), so a Bitbucket
  Pipelines or GitLab CI job can run `caravana deploy web --image web=ghcr.io/acme/web:$COMMIT --wait` and fail
  when the deployment does not become healthy. A deploy sends the CI run's commit, branch and link, from the
  variables of GitHub Actions, GitLab CI or Bitbucket Pipelines. See [The remote CLI](docs/cli.md).

### Changed
- **A health check refused because the app listens only on localhost now says so.** Dev servers (Vite, Astro,
  Next dev, Flask's default) listen on 127.0.0.1, which a copy's health check can't reach, so the deploy failed
  with only Nomad's "unhealthy allocations". When a rollout fails and the service's check last got a refused
  connection, the deployment's error adds: "The app refused connections on port 8080: it may be listening only on
  localhost, or not listening yet. Make it listen on 0.0.0.0", naming a start flag for the common dev servers
  (`vite --host`, `next dev -H 0.0.0.0`, `flask run --host=0.0.0.0`) and `HOST=0.0.0.0` for servers that read
  it. The console draws that advice on its own line after Nomad's words. The Running tab marks such an unhealthy
  copy "refused connections" and says the same under the table, and the API's copies have `refusedConnections`
  (0.73.0).
- **The template catalog built into Caravana is now catalog 2026.11.28.** A new install lists Continuwuity,
  Frunchy, PeerTube and Wazuh before its first catalog check, and the PostgreSQL and Adminer notes give the
  address other apps of the same environment reach the database at (`postgres-postgres:5432`), instead of
  saying they can't reach it by name.

### Fixed
- **Following an app's logs no longer shows its output again when the follow starts.**
  `GET /v1/apps/{id}/logs?follow=true` sent the copy's whole newest log file a second time, as new lines,
  right after the tail; now only what the copy writes after that arrives. For the same reason, turning
  Live on in Logs and Requests no longer reads each copy's (and Traefik's) newest log file through first.
- **An app checked over TCP can be deployed back as it reads.** `getApp` left out a service's empty health
  check (`"health": {}`, which Compose gives a service with ports and no health check in the overlay), so sending the app back
  with a new image, as `caravana mcp`'s `deploy_image` and CI scripts do, was refused for want of a health check.
- A service named `alloc` is refused when the app is saved, naming `services[i].name` (`services.alloc.name` in a
  Compose file). Nomad keeps the folder a copy's tasks share under that name and refused the job only at the deploy. API 0.69.1 (text only).

### Upgrade
- Every app gets the names sidecar and its internal registration at its next deploy: redeploy both apps
  of a pair before they reach each other by name. The sidecar reserves 16 MB and 20 MHz per group, now in
  one-service apps too.

## 0.23.3 - 2026-11-27

### Added
- **A documentation site.** The user guide is at <https://cosmic-chimps.github.io/caravana/>: install,
  a first app, every way to deploy, configuring an app, day-to-day work, running the host and a
  reference for the settings, the command line and the API, with screenshots of the console. The pages
  are the Markdown in `docs/`, so they read the same on GitHub.
- **Copies and memory of an app edited through a Compose file are editable on Configure › Services.** Copies,
  Memory and Ceiling are inputs again, and saving writes them into the file you typed: a value already there is
  changed in place, a missing one is added under the service, and your comments and formatting stay. A file that
  says them in a way that can't be rewritten safely (an alias or an anchor) keeps them read-only and says why.
- **Apps that need limits, kernel settings and files, such as OpenSearch and Wazuh.** A service may set `ulimits`
  (`memlock` and `nofile`), network `sysctls` (`net.…` only) and read-only `files`: a config file whose content is in
  the app, or a file that holds one of the service's secrets (a key). A secret a file holds is written to the file and
  never to the environment. Compose's `ulimits`, `sysctls` and inline `configs` map to them, and the overlay takes
  `files`. Anything else is refused naming the field. Configure shows them read-only, a promotion takes them, and the
  export writes them. See "Limits, sysctls and files" in the guide.
- **Every server has `vm.max_map_count` of at least 262144**, which OpenSearch and Elasticsearch need. The installer sets
  it (a larger value already there is kept), and the server's page shows the value once its agent reports it, in the
  warning colour when it is lower. A Compose file's own `vm.max_map_count` is answered by the server: 262144 or less is dropped with a warning,
  more is refused.
- **Templates can make certificates and password hashes at install** (catalog format 2): `certificates` asks for a
  certificate authority and the certificates it signs, and `{{password|bcrypt}}` writes the bcrypt hash of a secret.
  The Wazuh template, which will be in the catalog with this release (it needs 0.24.0), uses both.
- **Back up an OpenSearch or Elasticsearch cluster without stopping it.** The new backup engine `opensearch`
  (`backup: {engine: opensearch, repository: /usr/share/opensearch/snapshots}`) has the cluster take a snapshot of itself
  through its own API while it runs, then archives it to the backup destination. It keeps the newest `keep`, pins,
  copies to a second destination, restore schedules and records like every other engine. A restore closes and replaces
  the snapshot's indices while the cluster runs (queries on them fail meanwhile, though the service never stops), makes
  again an index deleted since, and leaves indices made since. A backup holds the indices whose name doesn't
  start with a dot (not the cluster's settings, templates, security configuration or Dashboards' objects). The cluster
  needs the folder in its `path.repo` setting, which a deploy warns about when it is missing, and the login is found
  in `OPENSEARCH_INITIAL_ADMIN_PASSWORD`, `INDEXER_PASSWORD` or `ELASTIC_PASSWORD`. The service needs a port (the first one is the
  cluster's HTTP API) and `sh`, `curl`, `grep`, `sed` and `mktemp` in its image. The Compose form of New app offers
  the engine, and so does **Change the policy…** on the Backups tab for a service that already has a backup policy; a
  service with none is offered only **Back up daily** with the volume engine, so set the `opensearch` policy through
  the API or a Compose request. See "OpenSearch and Elasticsearch snapshots" in Database backups.

### Changed
- **Image findings are quiet, so apps and outages stay in view.** The needs-you list no longer draws a row for
  every vulnerable package. One **Security** group closes the list, after every other item: "3 apps have fixable
  vulnerabilities: 14 critical packages, 2 known exploited." Open it for one line per app with **Open findings**.
  An app with findings shows a small "■ 9 critical" or "◆ 4 high" under its status in the Apps home, the project
  page and the Operator Overview, and nothing when it has none. Notifications and the API are unchanged.
- **The Apps headline counts outages, not findings, and names apps by name.** An app whose only items are findings
  counts as healthy, and a last sentence says "Fixable critical vulnerabilities in 3 apps." (or, when levels
  differ, "Fixable vulnerabilities in 6 apps: critical in 5, high in 1."). An app outside Default › production
  is named by its name, not by its ID (`banana`, not `banana--production--banana`); two apps with one name say
  their environment.
- **Live activity has one line per app for image findings, never one per package.** The Operator Overview's feed
  says "`uptime-kuma`: 9 fixable critical vulnerabilities found." when an app's first fixable findings appear and
  "Resolved: `uptime-kuma` has no fixable vulnerabilities left." when the last one goes, so a scan with dozens of findings no
  longer pushes everything else down. Lines a scan wrote per package before this release are no longer listed.
  Notifications and the needs-you items stay one per package.
- **Operator › Security names apps by where they are.** The Images table's "Used by" says "Shop › production ›
  web" for an app outside Default › production, as the needs-you list does, instead of its ID
  (`shop--production--web/web`), and adds "/service" only for an app with more than one service.

### Fixed
- **Backups tab: a backup's date no longer runs into its size.** A restore point from two to six days ago
  ("2 d ago · Tue 17:22 UTC") was wider than its column and touched the size beside it.
- On an app's Backups tab, an open "Change the policy…", "Where backups go…" or "Restore on a schedule…" now opens on
  its own line under the buttons, and no button moves. On Configure's Overview, a service at medium widths keeps its
  name in a column beside the image, copies and check instead of stacking all four.
- **A template with a Team only domain shows its password after Create.** Installing Adminer or PostgreSQL from the
  console now shows the domain's password once on the page that follows, as the templates' notes say; before, it
  was never shown and had to be made again with New password on the Domains page.

### Upgrade
- **Run the installer again on each server** to set `vm.max_map_count`: on the first server, **Update to X…** on
  Operator › Updates (it runs the installer) or the installer command; on a joined server, its join command again.
  Setting it needs no reboot and restarts no app.
- An app that already runs gets what the engine needs (a sidecar that mounts the snapshot folder) at its next deploy,
  not before; a new policy is a deploy anyway.

## 0.23.2 - 2026-11-26

### Added
- **A health check form for apps edited through a Compose file.** Configure › Services now shows the health
  check of each service as a form, "Save and deploy <service>", even when the app keeps its Compose file. The
  check is written into the file's settings, so the file you typed stays as it is.
- **Change the policy… on the Backups tab.** A backed-up service can change its engine, its schedule (daily,
  or no automatic backups) and how many backups it keeps without going through the Compose form. Where backups
  go, copies and the restore schedule keep their own forms.

### Changed
- **Configure is now six sections, each with its own page.** Overview (a read-only summary, with Delete app
  last), Source (the images, the Compose file or the build), Services (copies, size, health check, placement and
  scaling), Variables & secrets, Domains and Integrations (webhook, deploy token, export), with a menu beside
  them. Each section has its own form and its own "Save and deploy", so one change is one deploy. Nothing was
  removed: every form is on the page that holds what it changes.
- **The Compose form of an app that already exists holds only the file.** Deploy from Compose and Configure ›
  Source of an app that keeps its file show the file, Preview and Deploy, and say that secrets, domains, health
  checks and backups stay as they are. Set secrets on Variables & secrets, health checks on Services and backups
  on the Backups tab. New app › Compose keeps its form.

### Fixed
- **A first deploy that failed lost its secret values.** When a new app (or a template) deployed for the first time and
  failed, for example because its image is private and Caravana has no registry credentials for it yet, the values of its
  secrets were thrown away, and "deploy again" was refused because the app only keeps the names. Now a service that had no
  secret values before keeps the values of the failed deploy, so after fixing the cause you can deploy again. A template's
  generated passwords survive the same way. A service that already had values still gets them back when a deploy fails.
- **Changing only an image no longer drops an app's Compose file.** On an app made from a Compose
  file, deploying with only a new image (the Deployments tab's Deploy form, CI, or the MCP tool) used to
  throw the kept file away, and Configure then asked you to paste it again. The new image is now
  written into the kept file, with its comments and layout untouched. If the image can't be
  rewritten (it comes from a `${VARIABLE}`, say) or anything else changes, the file is still dropped,
  with the same warning as before.

## 0.23.1 - 2026-11-26

### Fixed
- **Settings › People listed everyone twice.** Each person now has one row.

## 0.23.0 - 2026-11-25

### Added
- **Another ACME issuer.** Settings › Certificates can now get every domain's certificate from an ACME issuer other
  than Let's Encrypt: Google Trust Services, ZeroSSL, DigiCert (presets fill their address) or any ACME server, with
  the External Account Binding key ID and HMAC key those issuers give you. Saving restarts Traefik once; renewal stays
  automatic. The HMAC key is kept in Nomad's variables and never shown again. Going back to Let's Encrypt finds its
  certificates where they were.
- **Upload a certificate.** A certificate you bought, or your company's, with its intermediates and its private key: a
  single name, several, or a wildcard. Caravana checks that the key matches, the chain is complete, the certificate
  isn't expired and which names it covers, then Traefik serves it for those names at once, with no restart, and asks the
  ACME issuer for none of them. Nothing renews an uploaded certificate: its expiry shows on Domains and in Settings, and
  a needs-you item and a notification come before it ends. Uploading one with the same names replaces it; removing it
  hands its names back to the ACME issuer. The console's own domain can use one too. See `docs/certificates.md`.
- **Domains say who issued each certificate**: Let's Encrypt, the other issuer, or "uploaded: <subject>".
- API 0.63.0: `putCertificateIssuer`, `deleteCertificateIssuer`, `listUploadedCertificates`, `uploadCertificate`,
  `getUploadedCertificate`, `deleteUploadedCertificate`, the issuer on `getCertificateSettings`, the uploaded certificate
  on a domain's certificate, the needs-you kind `certificate_expiring`, and the codes `issuer_unavailable`,
  `certificates_unavailable`, `too_many_certificates` and `certificate_not_found`. Admins only; deploy tokens are refused.
- **A Space section on each server's page.** Operator › Servers › (server) shows what could go: images no container
  uses (count and size), Docker's own leftover volumes, the build cache and the volumes no app declares any more.
  Each server's agent now reports its images and the size of its Nomad volume directories with every sync; a
  server without an agent says so and lists only the volumes Nomad can read. The disk-nearly-full item on the
  needs-you list links to it. API 0.50.0 (`getServerSpace`, `cleanServer` and six more operations), and one MCP
  read tool, `get_server_space`. See `docs/reclaim-space.md`.
- **Unused images are removed every day, and on Clean up now.** At 04:00 UTC each managed server removes the images
  no container uses, keeping the digests of each app's last 3 healthy deployments (a setting, 1 to 10) so Redeploy
  this version and a rollback start without a pull, every deployment under way, every stored app's definition (a
  stopped app starts without a pull) and Caravana's helper images. The daily run can be switched off in the same
  place; Clean up now can also remove Docker's leftover volumes, which the daily run never does. Each clean-up is
  recorded with what it removed and freed, and listed in the activity feed. Nomad forgets the images it pulled when
  it restarts, so without this old app images stayed for good.
- **Delete a volume nobody declares any more.** A volume dropped from a definition or renamed in a Compose file keeps
  its data on the server; the Space section lists it with its app, size and when it was last deployed with, and
  Delete… asks for its name typed exactly. When the backup destination is set, Back up first archives it there
  (`<app>/volumes/<time>/<volume>.tar.gz`) and deletes it only after the archive is made. A volume a stored app
  declares or a copy still mounts is refused, and every deletion is in the activity feed. The deploy warning for a
  dropped volume now names the server that holds its data.
- **MySQL, MariaDB and MongoDB are backed up without stopping them.** `backup: {engine: mysql}` (for the official
  `mysql` and `mariadb` images, or one built on them) and `backup: {engine: mongodb}` (the official `mongo` image)
  work like PostgreSQL's: each scheduled run and each Back up now dumps the live database and uploads it to the
  backup destination (`<time>.sql.gz`, `<time>.archive.gz`), and a restore loads a dump back into the running
  service. Records, pins, retention, restore schedules, `schedule: never`, the needs-you items, notifications and
  the built-in schedules list work as for PostgreSQL. The login is the one the image reads to start
  (`MARIADB_ROOT_PASSWORD` and friends, `MONGO_INITDB_ROOT_USERNAME` and `MONGO_INITDB_ROOT_PASSWORD`) and reaches the
  backup job only through its own Nomad Variable, never in its arguments; a password given as plain environment is a
  deploy warning, as for PostgreSQL. In the console the Backups tab offers "Back up daily" on these images and the
  Compose form has the two engines. API 0.51.0 (`mysql` and `mongodb` engines). See `docs/database-backups.md`.
- **Requests: see each HTTP request Traefik served, per app.** The new Requests page (sidebar, and a tab on every
  app after Logs) lists the requests of one project › environment newest first: when, the service, the method,
  the host and path, the status, how long it took, the bytes and the client's address. Filter by status class
  (2xx to 5xx), method, path prefix, minimum duration and client; a histogram of the range is stacked by status;
  a row opens the Logs around its time. Monitoring's Errors chart links to the 5xx of its range (a click on the
  plot opens the minute you point at) and its apps table has a Requests link per service. Only the path is
  recorded: Traefik drops the query string and every header before the line exists, and Caravana stores
  nothing. The page says how far back it read; after a Traefik restart the earlier allocations are read too while Nomad keeps them. `GET /v1/requests` (API 0.53.0). See `docs/requests.md`.
- **Caravana makes the DNS record for a domain you add, at Cloudflare.** Connect a zone in Settings › DNS providers
  with a Cloudflare API token (Zone › DNS › Edit for that zone) and, at the deploy that adds a domain under it,
  Caravana creates an A record (and an AAAA record when the installation has an IPv6 address) pointing at this
  installation, with the comment `caravana:<app>`; it removes the records when the domain goes or the app is deleted.
  It never changes a record you made: a host that already has a record pointing elsewhere refuses the deploy, naming
  the domain. A zone can proxy its records through Cloudflare (the orange cloud), and changing that brings the records
  Caravana made to the new setting. Test lists the zone's records, Remove forgets the zone and leaves the records at
  Cloudflare. The Domains page says which domains' records Caravana made, and its Add panel names the zones Caravana
  handles itself. The installation's public address comes from `CARAVANA_PUBLIC_URL`. API 0.54.0 (`listDNSZones`,
  `putDNSZone`, `deleteDNSZone`, `testDNSZone`, `listDNSRecords`; codes `dns_record_exists`, `dns_address_unknown`,
  `dns_provider_refused`, `dns_provider_unavailable`, `dns_zone_not_found`). See `docs/dns-providers.md`.
- **A preview for every pull request.** An environment named `pr-<number>` is a preview: caravana-action's new
  `preview: true` opens it with a deploy token, copies the app of `staging` into it with the pull request's image and
  its own address, and removes it when the pull request closes. A deploy token may now create preview environments
  of its own project and delete its own app and the empty environment there, and nothing else.
- **Limit, expiry and a password for previews.** Each project keeps at most 5 open previews by default (0 to 20) and
  closes one 7 days after its newest deploy (1 to 30), so a missed close still cleans up. An optional project
  password makes every preview address Team only. All three are on the new Previews page (sidebar, "setup per
  project"), whose first tab lists every open preview with its address, memory, state and a Close… button; the
  project's settings page shows each preview's expiry too. The API has `getPreviews`, `putPreviewSettings` and
  `closePreview` (0.55.0). See `docs/previews.md`, including the one wildcard DNS record to set by hand.
- **Deploy a repository that has a Dockerfile, with no CI.** New app has a **Build from Git** tab: give a repository, a
  branch, an optional folder and Dockerfile, and the image to push to. A deploy clones the branch, builds the Dockerfile
  with rootless BuildKit as a Nomad batch job, pushes the image with the credentials of the registry entry that covers
  it (Settings › Registries) and deploys the pushed digest like any image: health checked, reverted on failure.
  Rollback and promotion deploy a past digest and never build. Through the API a service has `build` and its `image` is
  the repository builds push to. See `docs/building-from-git.md`.
- **Private repositories.** A deploy key that Caravana makes (its public half and fingerprint are shown, the private
  half stays in a Nomad Variable and in no page, answer or log) or a token you give. Configure has a Build panel for
  the source and the Git access, and Next steps on a new app's page walk through the key or token, the push webhook and
  the first build. The keys of github.com and gitlab.com are built in; any other SSH host gives its key.
- **A push builds and deploys.** The app's webhook is the repository's push webhook: GitHub, GitLab (also its
  `X-Gitlab-Token`), Gitea and Forgejo bodies are understood. A push to another branch, a branch deletion, a ping and a
  push of the commit already live build nothing.
- **Builds on the Deployments tab.** A deployment that built shows a Build stage (queued, building with the time it has
  taken, built in 41 s, failed), the commit, branch and subject, and a **Build log** page that follows a build that is
  going. A failed build fails its deployment with the last log lines, sends the usual `deploy.failed` notification and
  leaves the running version alone. A newer deploy cancels the build in progress.
- **Settings › Builds**: memory, CPU, timeout, builds at once and the size of each app's build cache. API 0.56.0:
  `getDeploymentBuild`, `getGitAccess`, `createDeployKey`, `putGitToken`, `deleteGitAccess`, `getBuildSettings`,
  `putBuildSettings`, `Service.build`, `Deployment.build`, `WebhookResult.skipped`.
- **A secret can be built from text and references.** Instead of one reference replacing a whole value, a secret may be
  a `template` with `refs`: `Host=postgres;Username=banana;Password=${pw}` with `pw` read from your secret provider
  (Bella Baxter). A deploy reads the references, puts each value where its `${name}` is (`$$` is a literal `$`) and
  keeps the result like any other secret, so a connection string can use a password that never leaves the provider.
  Refresh secrets builds the values again and rolls the app out when one changed. A template that doesn't parse, or a
  reference that is missing or unused, is refused naming `services[i].secrets[j].template` or `…refs.<name>`. The console
  lists a template read-only ("template with 2 references: …") and keeps it through a save; set one through the API or
  the Compose overlay (the Aspire publisher sends them). API 0.59.0. See `docs/secret-providers.md`.
- **People and roles.** An installation can have several people, each with their own sign-in and API tokens. An
  owner or an admin invites someone from **Settings › People** (an email, a role, an optional end date and, for a
  member, a role per project with an override per environment) and sends them the link Caravana shows once; they
  choose a password and are in. A member sees only the places where they have a role: a **viewer** reads, a **deployer**
  deploys new images, redeploys, restarts and backs up now, a **maintainer** changes how an app is set up. A guest has
  an end date, after which they can't sign in. The installation's pages (Operator view, servers, registries, backup
  storage, notifications, people and the rest) are for owners and admins. See `docs/people.md`.
- **API tokens act as their person.** `GET /v1/me` says who a credential is, the people have their own routes
  (`listPeople`, `invitePerson`, `getPerson`, `updatePerson`, `removePerson`, `reinvitePerson`, and the public
  `acceptInvite`), and a refusal is `403 not_allowed` with the field that needs more. A deploy-level person may
  deploy images only: any other change is refused, naming the field, which is what the CI action and MCP's
  `deploy_image` send. MCP has a read tool, `get_me`.
- **Who did it.** Deployments, actions, backups started by hand and restores say who made them: "by you",
  "by ana@example.com", or "through the API by ci (ana@example.com)". The API records carry `actor`.
- **Network and disk throughput per server.** Each server's page (Operator › Servers) has a **Network and disk**
  section: bytes per second in and out of its public network interface, bytes read and written on the disk that
  holds Nomad's data and Docker, and how busy that disk is. **Monitoring › This host** draws two small charts of
  the same over the page's range. The server's agent reads the kernel's counters and Caravana works out the rates,
  so nothing new is installed or logged in to. A server without an agent, or with an older one, shows a dash and
  says why. `GET /v1/host` has the same numbers under `io`. See `docs/host-io.md`.
- **Drop the earlier certificates, from the console.** After you upload a certificate, a domain that already had a
  Let's Encrypt certificate keeps presenting it, and the uploaded certificate's row says "Still on their earlier
  certificate". Settings › Certificates now has a **Drop the earlier certificates** button for it: the agent on the
  first server removes from Traefik's store the ACME certificates whose every name an upload covers, Traefik restarts
  once (a few seconds without HTTPS), and the page says what was dropped. Only names are exchanged, never a
  certificate or a key. The API is `dropEarlierCertificates` (`POST /v1/certificates/drops`), with
  `listCertificateDrops` and `getCertificateDrop`.
- **An audit log: who changed what.** Every change leaves one entry with when, who (a person, a token, a webhook, Caravana
  itself, or the host's command line), the door it came through (console, API, MCP, webhook), what was done, to what, and
  the fields that changed, such as a domain removed and another added. A secret, a token or a password is never in an
  entry: it shows as `set`, `changed` or `removed`. Failed sign-ins, deploys, rollbacks, promotions, deletions, settings,
  tokens, people, servers and more are all there. Owners and admins read it in **Settings › Audit log** (filters, 100 a
  page, **Older**, changes under each entry) and over the API (`listAuditEvents`), and export a range as CSV. Entries are
  kept 90 days by default; an owner sets 30 to 3650 days. No route edits or deletes an entry. API 0.62.0 (`listAuditEvents`,
  `exportAuditEvents`, `getAuditSettings`, `putAuditSettings`). See `docs/audit-log.md`.
- **Templates can ask a choice.** An app template may now have a *choice* between a few answers (shown as radios, or a
  select for more than four), inputs that are optional, up to 20 inputs (it was 12), and inputs, Compose lines and
  deploy settings that only one answer needs. The page of a template groups those under "Only for GitHub" and the like,
  hides the groups another choice doesn't ask for (with script; without it every input is shown and only the asked ones
  are read), and its Preview lists the secrets and the Compose file the answers make. What is typed for an input a choice
  doesn't ask for, a password included, is ignored and kept nowhere.
- **Codemagic Patch is one template again:** pick GitHub, Bitbucket Cloud or GitLab at install (in the template catalog).
- `caravana template check` renders every combination of a template's choices, with its optional inputs empty and filled.
- API 0.65.0: the template's inputs have `required`, `choices` and `when`, the type `choice`; its services' list items may
  have `when`.
- **Autoscaling.** A service may carry `scale: {min, max, target, cooldownSeconds}` (API, Compose overlay or
  Configure's Scaling panel), with one target: `cpu` (percent of its reservation), `requestsPerCopy` or `p95`
  (milliseconds; both need a domain). After each minute's sample Caravana adds one copy when the value stayed over
  the target, removes one when the load would stay well under it on one copy fewer, and waits the cooldown between
  steps, never past `min` or `max`. Each step is an app action `scale` with its counts and reason, shown in Recent
  actions, the Activity feed and Monitoring. A deploy keeps the count the service has now; `replicas` becomes the
  starting count. A service at its maximum and still over its target is on the needs-you list (`scale_at_max`).
  A service with a volume or a published port can't scale. See `docs/autoscaling.md`. API 0.47.0.
- **Several backup destinations, and a second copy of every backup.** Settings › Backup storage keeps any number of
  named S3-compatible destinations: add, edit (leave the key empty to keep it), **Test** (lists, writes and removes a
  small object from the servers), **Make default** and Remove (refused for the default and for one a service or
  project uses, naming who). A service's backups go to its policy's `destination`, else its project's default
  (project settings › Backups go to), else the installation's default, and may be copied to up to two others with
  `copyTo` and `copyKeep`, for every engine. The Backups tab has a **Where backups go…** form and says on each backup
  where it is ("in main · copied to offsite", "copying to offsite…", "deleted from main, kept in offsite"). A failed
  copy is its own needs-you item and notification. See `docs/backup-destinations.md`.
- **Restore from a place.** A restore reads the backup from its own destination or from any copy that still has it;
  **Restore from** chooses (Automatic tries them in order), so a bucket you lost doesn't lose the backup. API 0.58.0:
  `listBackupDestinations`, `putBackupDestination`, `deleteBackupDestination`, `testBackupDestination`, the policy's
  `destination`, `copyTo` and `copyKeep`, `Backup.destination` and `copies`, `Restore.destination`, the restore's
  `{from}` body and `Project.backupDestination`.
- **Change the console's address from the console.** Operator › Console address checks a new domain (its name, its DNS
  and, once Traefik has the route, a certificate for it) before anything moves, and a Switch then moves Caravana to it
  within about a minute: no SSH session, no rerun of the installer. The console never gets root: the server agent that
  runs beside Caravana rewrites the public URL and the installer's record of the domain after checking both as text,
  restarts Caravana and puts the old files back if it doesn't answer. If a Cloudflare zone is connected and has no
  record for the domain, **Create the record in the zone and check** makes it.
- **The old address keeps working for a while.** For 0, 7, 30 or 90 days (30 by default) the old domain stays routed and
  keeps its certificate: its pages redirect to the same path on the new address, and its `/v1/…` API and
  `/.well-known/…` discovery documents are still served, so CI tokens, Git webhooks and joined servers keep working
  until you update them. The page lists what holds the old address: passkeys (they belong to a domain; password
  sign-in stays on at the new one), webhook, deploy and API tokens, the workload identity issuer, and joined servers,
  which follow by themselves. See `docs/console-address.md`.
- API 0.57.0: `getConsoleAddress`, `startConsoleAddressChange`, `getConsoleAddressChange`, `cancelConsoleAddressChange`
  and `switchConsoleAddress`, with the codes `domain_not_here`, `console_address_change_open`,
  `console_address_unsupported`, `console_address_change_not_found`, `console_address_not_cancellable`,
  `console_address_not_ready` and `console_address_check_failed`. Deploy tokens are refused.
- **Email and Telegram notification channels.** Settings › Notifications can now send what needs you, and how deploys
  end, by email (through any SMTP server, with STARTTLS, TLS or, for a mail server on the same host, no encryption) and to
  a Telegram chat (through a bot you make with BotFather). They have the same events, Send a test, Pause, Edit and
  Remove as the other channels, and the same retries (after 30 seconds, then 2 minutes). The SMTP password and the bot
  token are write-only: they live only in the cluster's secret store and are never shown or logged. The API takes
  them as `email` and `password`, and `telegram` and `token`, on the notification channel calls (API 0.52.0).
- **Image scanning, an add-on.** Operator › Security installs the image scanner (Grype, pinned by digest; about
  3.5 GB of disk on one server and about 204 MB downloaded a day, nothing until you install it). Installed, it
  scans each image a healthy deploy brings and, every day, every image a running app uses, from a kept SBOM so the
  rescan pulls nothing. Findings show on the app's Deployments tab (Security panel, counts on each history entry)
  and on Operator › Security, with advisory links, fixed versions, EPSS and "known exploited". A package with a
  fixable critical (or high, a setting) is a needs-you item `image_vulnerable` and a notification. An optional gate
  refuses to deploy an image with a fixable critical (422 `image_vulnerable`). Nothing about your servers or apps
  is sent anywhere; a mirror of the database can be set. API 0.49.0 (`/v1/addons`, `/v1/scans`,
  `/v1/apps/{id}/scan`), MCP tool `get_app_scan`. See `docs/image-scanning.md`.
- **Copies survive a short network cut.** When a server stops answering, Nomad now keeps its copies running for
  five minutes (`disconnect.lostAfterSeconds`, 60 to 86400, settable per service through the API and the Compose
  overlay) instead of replacing them after about 45 seconds. A service without a volume or a published port gets
  replacements meanwhile and keeps its original copies when the server returns; a service with a volume or a
  published port waits for its server. A cut longer than the limit behaves as before. A service with a domain
  also gets a Traefik health check on its `health.path`, so the proxy stops sending to the unreachable copy
  within one interval. A service with a domain and only a TCP health check, or an HTTP check on another port,
  keeps today's behaviour, and setting `disconnect` on it is refused. See `docs/network-blips.md`. API 0.48.0.
- **A cut-off server reads "disconnected", not "down".** While Nomad keeps the copies of a server it stopped hearing,
  the console and the API (`state: "disconnected"`, `disconnectedSince`, `keptCopies`; a copy's `status:
  "disconnected"`) say so, the server takes no new work, and the needs-you list stays quiet. If the copies are lost
  after `lostAfterSeconds`, the server is down and the `server_down` item opens as before.
- **Server labels and placement rules.** Give a server labels on its page or through the API (`ssd=true`, `region=eu`),
  and say on which servers a service runs: `placement.require` (labels a server must have), `placement.prefer`
  (labels the scheduler favours, with a weight) and `placement.avoid` (server names it never runs on), through the API,
  the Compose overlay or Configure. The rules become the job's constraints and affinities (the export writes them),
  and a rule no server satisfies is refused before anything is registered, naming the field (`409 placement_impossible`).
  A service with rules whose copies can't be placed is on the needs-you list. See `docs/placement-and-drain.md`.
- **Move work off a server.** On a server's page (or `POST /v1/servers/{name}/drain`), the server stops taking new
  work and its copies move to other servers one at a time, each waiting for its replacement to pass its health checks.
  Services with a volume or a published port, Traefik and batch runs stay and are listed with their reason. The page
  follows the move; **Accept work again** (`DELETE …/drain`) lets the server take work, and cancels a move in progress.
  A move that passes its deadline with copies left is on the needs-you list. API 0.46.0.

### Changed
- **A PostgreSQL backup lists only its own objects when it keeps the newest ones.** The upload step now looks at
  files ending in the engine's extension (`.dump`) and is told it, which is what lets the three engines share one
  script. An app gets it at its next deploy.
- **The Logs page accepts a window.** `/logs?from=…&to=…` (RFC 3339) reads exactly that window, paused, which
  is where a request's row leads. The range bar returns to the live ranges.
- **The prefix `pr-` is kept for previews.** An environment name that starts with `pr-` must be `pr-<number>`.
- The console's live updates, lists and pages follow the person's role: a member's Apps, Projects, Logs, Requests,
  Monitoring and Schedules show their places only, and the buttons they can't use aren't drawn.
- **The installer drops covered certificates with Caravana's own agent.** Rerunning the installer still removes the
  ACME certificates an upload covers and says which, with the same rule as the button, and no longer needs
  `python3` for it.
- **One way to write a date in the console.** A time more than a week away (a schedule's next run, a
  certificate's expiry, when a preview closes, when a server started) now reads "Nov 29 18:11 UTC", with
  the year only when it isn't this year, like every other date on the console; it was "2026-11-29".
  The local time added beside it uses the same form.
- **The installer refuses a container.** Run inside a Docker or LXC container, or on a node of a
  container platform (Virtuozzo, Jelastic), the installer now stops before changing anything and says
  so: Caravana runs Docker and Nomad and makes network interfaces, a firewall and a private network,
  which a container doesn't allow. Install it on a VM or a physical server.
- **The console and Caravana's watchers follow Nomad's event stream.** One subscription tells Caravana
  when a copy, a rollout, a job or a server changes, so pages refresh, rollouts end and schedule runs and
  backups are recorded within moments instead of on the next poll. Every watcher still reads Nomad on a
  slow timer as a safety net, so nothing stops working if the stream is down: Caravana logs that it lost
  the stream once, reconnects by itself and looks at everything again when it is back. The
  all-allocations query that ran while a page was open is gone.

### Fixed
- **A server with cloud-init boots cleanly again.** Caravana's private network unit no longer forms an
  ordering loop with cloud-init at boot, which made systemd drop a job to break it (on some boots ssh,
  leaving the server unreachable) and left the system degraded. Rerun the installer to get the new unit;
  it takes effect at the next boot.
- **No more 502s while a new copy starts outside a deploy.** Nomad registers a copy before it listens, and a copy
  placed by an autoscale step, Move work off or a reschedule isn't hidden the way a deploy hides its new copies,
  so the proxy sent it a few requests too early. Every router now retries a connection that failed on the next
  copy. Only a request that never reached the copy is retried, so a POST is never sent twice.
- A data directory whose path holds `#`, `?`, `%` or a space no longer makes the database open at a shorter path
  (SQLite read the rest as a fragment or a query). The path is escaped when the store opens.
- A terminal opened through the API whose first line is typed at once (a script) now runs it at the
  size asked for with `cols` and `rows`, not at 80x24: Caravana passes nothing typed on to Nomad
  before the starting size.

### Security
- In a preview (`pr-<n>`), a person with only the deploy role, or a deploy token, may use only the secret references
  (a `from` or a template's refs: provider and path) that the app of the same name already has in the project's other
  environments. Any other reference is `403 not_allowed`, naming it; maintain may add one. `docs/people.md` now also
  says plainly what roles don't protect: deploy rights on an app are in effect access to its secrets, view includes
  logs, and a secret provider's allowed places are a security boundary.

### Upgrade
- Rerun the installer once on an existing host: Traefik's static configuration is now a file its job renders, so
  Traefik restarts once (a few seconds without HTTP). Until then Settings › Certificates asks for the rerun. A later run
  also drops the certificates Let's Encrypt issued for names an uploaded certificate covers, since Traefik would keep
  serving those.
- Rerun the installer on every server so its agent reports its images (it does so from its next sync). Until then
  the server's Space section says it has no agent reporting its images.
- Rerun the installer on the first server: Traefik's job now writes its access log, so Traefik restarts once
  (a short gap on ports 80 and 443). Until then the Requests page says "Traefik isn't writing its access log
  yet" and the API answers `accessLog: false`.
- Nothing to rerun: the new columns are added when Caravana starts, and the Nomad policy is unchanged. Previews need caravana-action with preview mode, and one wildcard DNS
  record for the preview addresses.
- Nothing to do on a host beyond rerunning the installer as usual: builds use the jobs, variables (`nomad/jobs/*`,
  `caravana/*`), host volumes and file reads Caravana's Nomad policy already allows. The first build pulls the Git and
  BuildKit images (about 100 MB), and an image to push to needs a registry entry whose credentials may push.
- The one admin becomes the **owner** (same email, password, passkeys, sessions and tokens). Rerunning the
  installer is all: nothing else to rerun on the host. Records made before have no `actor`.
- Rerun the installer on a server to get the numbers for it: an older agent reports no I/O, and the page says so.
- The button needs the first server's agent to be up to date: rerun the installer on that server once. Until its
  agent reports that it holds Traefik's certificate store, the button answers that the installer must be run.
- Migration 0045 adds the log's two tables when Caravana starts. There is nothing to rerun and nothing to configure.
  Changes made before the upgrade aren't in the log.
- Older Caravana versions keep reading the catalog's `catalog.json`, which stays in the format they know, so their
  template list keeps updating; templates that need the new format are offered to this version and newer ones, and a
  template made for a newer version than yours is listed as unavailable instead of stopping the catalog.
- The destination you have becomes `main`, the default, with its key where it was: nothing to do, and every backup
  and restore recorded so far says `main`.
- Rerun the installer once on an existing host before the first change: Traefik's console route now reads its hosts
  from a Nomad Variable, so Traefik restarts once (a few seconds without HTTP). Until then the page asks for the rerun.
  The agent that applies the switch is the one servers already use, so nothing else is installed.
- Apps get the disconnect policy and the Traefik health check at their next deploy; running apps don't change
  until then.
- Nothing to do: the token's existing `read-job` and `node` rules cover the stream's topics.
- Rerun the installer on the first server: Caravana's Nomad policy gains `node:write` (node labels, eligibility).
  Until you do, saving a label or moving work off says Nomad refused it.
- Each app picks the retry up at its next deploy; no installer rerun is needed.

## 0.22.0 - 2026-11-17

### Added
- **Published ports.** A service can publish a port: a fixed TCP or UDP port on your server's public address, for apps
  that aren't HTTP (a TURN server, LiveKit, a game server, MQTT). Set `published` and `protocol` (`tcp`, `udp` or
  `tcp+udp`) on a port through the API, or publish a port of a Compose file with the overlay's `publish` list (the
  file's own `published` numbers still only warn). The port is open while the copy runs and closed when it stops or the
  app is deleted; no firewall rule is written. Such a service runs one copy, and its deploys stop the old copy before
  starting the new one. Reserved ports (22, 80, 443, Nomad's, Caravana's and the mesh's), a port another app publishes
  (`409 port_taken`) and a health check or domain on a UDP-only port are refused naming the field. A promotion keeps
  the target's numbers and Copy to leaves them out. Configure shows them read-only. API 0.45.0. See
  `docs/published-ports.md`.
- **A schedule that runs in the running copy.** A schedule can now say where its command runs:
  `target: copy` runs it with Nomad's exec in the service's oldest healthy copy (or in every healthy
  copy, one after the other, with `allCopies: true`) instead of in a fresh one. It works on a service
  with volumes too, which a fresh copy still can't (two writers on one volume would be unsafe): a
  cleanup command, a cache purge, a nightly reset of a demo. The limit is 1, 2 or 5 minutes (1 by
  default), it has the copy's own memory and always skips a slot while its last run goes. Like Run a
  command, it keeps **no output**: a run records its status, exit code, why it failed and the copies
  it ran in, and each copy gets a `run` entry in the app's Recent actions "on a schedule". A failed
  run is a needs-you item and a notification, as before. While the app is stopped a slot is recorded
  as skipped ("the app is stopped"), and a slot with no healthy copy waits for one. In the console,
  New schedule has "Run in: A new copy / The running copy" and "In every copy", and a run's page says
  where it ran and that its output isn't kept.
- API 0.43.0: `target` and `allCopies` on `NewSchedule` and `Schedule`, `target` and `copies` on
  `ScheduleRun`, `schedule` as an app action's trigger, 404 `output_not_kept` for a run in the running
  copy, and 409 `no_running_copy` from `runSchedule`.
- **DNS servers, search domains and options per service.** A service can now set the resolvers its
  copies use: up to 3 nameserver IP addresses, up to 6 search domains and up to 8 resolver options
  such as `ndots:2`. Nomad writes them to the container's `resolv.conf`, and a schedule's fresh
  copies get the same ones. Set them in the API (`dns` on a service) or in a Compose file with `dns`,
  `dns_search` and `dns_opt`. Configure shows them read-only, and a promotion takes the source's. API 0.44.0.

### Changed
- A Compose file's `ports` and `expose` now accept UDP (`"3478:3478/udp"`, `3478/udp`); a UDP port was refused before.
  The warning for a file's `published` port now says how to publish it.
- **The sidebar shows Caravana's logo** where the server's initial was, beside the server's name and
  Caravana's version. It follows the light and dark themes like the rest of the console.

### Upgrade
- Rerun the installer on the first server so its Nomad declares the host network that carries published ports (Nomad
  restarts once). Until you do, a deploy that publishes a port is refused with `409 no_public_network`.

## 0.21.0 - 2026-11-15

### Added
- **App templates.** New app has a fourth tab, **From a template**: a grid of known apps you can search
  and filter by tag. Pick one, type its domain (and whatever else it asks for), and Caravana renders its
  Compose file, makes the passwords it needs, and deploys it like any other app. The first six are Uptime
  Kuma, Hollo (with its Postgres), PostgreSQL with Adminer, Adminer, Umbral and Codemagic Patch. The
  passwords Caravana makes go to the app's secret store and are never shown, stored or logged. A
  **Preview** button shows the app the answers would make, and nothing is created.
- **Install without backups, when you choose it.** A template with a backup is refused until a backup
  destination is set, as any deploy is. On a new installation the page says so, links to Settings ›
  Backup storage and offers "Install without backups for now"; the deployment then warns once per service
  that its backup is off and how to turn it on.
- **The catalog lives in its own repository** (`Cosmic-Chimps/caravana-templates`) and each Caravana
  release embeds a copy. Once a day Caravana asks the repository's latest release for a newer catalog
  (`SHA256SUMS` first, `catalog.json` only if its sum changed, both checked, every template run through
  Caravana's own checks). The request carries Caravana's User-Agent and nothing about your server. Turn it
  off under the grid ("Stop checking for new templates") and Caravana makes no request about templates at
  all.
- **Apps remember their template.** An app installed from one names it (Configure shows "Template ·
  Hollo 0.9.25-1") and its Deployments tab shows the template's notes after the install. It is a normal app
  afterwards: edit its Compose file, promote it, export it, delete it.
- `caravana template check <dir>` and `caravana template bundle [--version <v>] <dir> <outdir>` are the
  catalog repository's gate and release step.
- API 0.37.0: `listTemplates`, `getTemplate`, `getTemplateLogo`, `previewTemplate`, `installTemplate`
  (`withoutBackups` in the body), `checkTemplates` and `putTemplateSettings`; `AppRecord.template` and
  `AppSummary.template`; codes `template_not_found` and `template_unavailable`. Deploy tokens can't use
  any of them. `caravana mcp` gains the read tools `list_templates` and `get_template` (there is no
  install tool: it would carry secret answers through an agent).
- `CARAVANA_TEMPLATES_URL` (`-templates-url`) points the catalog check somewhere else; it is for tests and
  the lab.
- **A backup that only runs when you ask.** A service's backup policy can now say `schedule: never`
  (in the API, the Compose overlay and the Compose form), for every engine: Caravana takes no backup by
  itself, and Back up now, pinning a backup, the backups you take by hand (kept as many as `keep`) and a
  scheduled restore of a pinned backup all work as before. Nothing on the needs-you list or in the
  notifications complains that no scheduled backup ran. The console says "No automatic backups (Back up
  now only)" on the Backups tab, Configure and Schedules, and the Backups tab's "Back up" forms have a
  Schedule choice. An empty schedule still means every day at 03:00 UTC, and `never` is refused as a
  restore schedule.
- API 0.42.0: `BackupPolicy.schedule` accepts `never`.
- **Caravana installs on Ubuntu 26.04 LTS, Debian 12 and Debian 13**, besides Ubuntu 24.04 LTS, on amd64 and
  arm64: the same installer and the same packages, for the first server and for one that joins. Any other
  system is refused before anything changes, naming the four supported ones. Each of them is tested by
  `deploy/dev/install-test.sh` (`IMAGE=debian-12`); `deploy/dev/install-test-all.sh` runs all four.
- **Caravana has a logo.** The console now has a tab icon, so caravana's tabs are easy to find among
  many, and the mark (four shapes on one path) shows above the wordmark on the sign-in page and message
  pages and in the narrow top bar. It also takes the colors of the light or dark theme.
- **Sign in with a passkey.** Settings › Sign-in lists the passkeys you have, adds one (after you
  confirm it's you with your password or a passkey you already have, or by having just signed in),
  renames and removes them. On the sign-in page, "Sign in with a passkey" asks for your fingerprint,
  face or device PIN and signs you in without typing an email. A passkey belongs to the domain it was
  made at, so it works only there: it is offered at the console's https domain and at `localhost`,
  never at an IP address. Caravana keeps only the passkey's public key and a counter.
- **Passkeys only.** Once a passkey exists for the console's domain, you can turn password sign-in
  off. The password form then refuses without checking the password, and the last passkey of a domain
  can't be removed while it is off. If the console's domain changes, the password works again at the
  new domain until you add a passkey there, so a move never locks you out.
- **On the host.** `caravana admin passkeys list` and `caravana admin passkeys remove --id <id>`.
  `caravana admin reset-password` now also turns password sign-in back on (passkeys are kept), and
  `caravana admin status` says how you sign in.
- Failed passkey sign-ins count against the same per-address limit as wrong passwords (5 in 15
  minutes).
- API 0.36.0: `listPasskeys`, `updatePasskey`, `deletePasskey`, `getSignIn` and `putSignIn` under
  `/v1/account/`. Adding a passkey and signing in with one are console routes only: a passkey is
  bound to the console's own origin and to a person's device unlock, which an API client has neither.
- **Registry credentials per path.** An entry in Settings › Registries may now name a host and a path,
  like `ghcr.io/cosmic-chimps` and `ghcr.io/aerosens`, so two accounts that no single login can read
  both work on one registry. An image uses the most specific entry whose path covers it by whole
  segments (`ghcr.io/acme` covers `acme/shop`, never `acme-old/shop`). An entry with no path stays the
  fallback for every other image on that host, and an image no entry covers is pulled without
  credentials. Nothing is chosen per app: the image's own name says which entry applies, so Compose,
  CI, MCP and the Aspire publisher need no change.
- **Saving or removing an entry rewrites only the copies that use it.** Adding a prefix moves the
  apps under it off the host's entry, and removing one moves them back (or, with no host entry, leaves
  empty credentials, as before).
- **Test checks the login only.** A registry doesn't say which images a login can read, so for an
  entry with a path an accepted test says that the first deploy of an image under it shows that.
- API 0.35.0: `putRegistry`, `deleteRegistry` and `testRegistry` take an optional `path` query next to
  the host in the URL, and `Registry` has `path`.
- **Pin a backup.** A backup can be pinned under a label such as `golden`, from "Pin…" on its row in
  the Backups tab or with `PUT /v1/apps/{id}/backups/{backupId}/pin`. Retention never deletes a
  pinned backup, neither its record nor its file in the destination, and only the unpinned ones count
  against how many to keep ("7 backups, plus 1 pinned"). A label is on one backup of a service at a
  time: pinning it again moves it. This holds for PostgreSQL, volume and SQLite backups.
- **Restore a pinned backup on a schedule.** A service's backup policy may have
  `restore: {schedule: "0 4 * * *", from: golden}`, or "Restore on a schedule…" on the Backups tab, or
  the two fields of the Compose form. At each time (cron, UTC) Caravana restores the backup pinned
  under that label, as the Restore button does, with no token: the clock is inside Caravana. It is
  meant for a demo that starts the day from the same state. A time that comes while a backup or
  restore is running is skipped, and one missed while Caravana was down runs once if it is less than
  an hour late. A label with no backup pinned, or a restore that fails, is a failed restore on the
  needs-you list and in the notifications. Restores now say who started them: you, or the schedule.
- **A PostgreSQL restore is one transaction**, so a restore that fails partway leaves the database as
  it was.
- API 0.39.0: `pinBackup` and `unpinBackup`, `pin` and `pinnedAt` on a backup, `trigger`, `pin` and the
  status `skipped` on a restore, and `restore` in a backup policy.
- **Secrets from Bella Baxter.** A secret can name where its value lives instead of holding it:
  `{"name": "DATABASE_URL", "from": {"provider": "bella-prod", "path": "DATABASE_URL"}}`, or "From a
  provider" on the Variables page. At each deploy Caravana reads the value from Bella and puts it in the
  service's Nomad Variable, as it does with a typed value, so the app never talks to Bella and a restart
  never waits on it. The console shows where a value comes from, never the value.
- **Settings › Secret providers.** Connect a Bella Baxter environment with its URL, project, environment,
  an API key made for Caravana and the private key Bella showed with it, limit it to some projects or
  environments, and Test it ("12 secrets readable"). The keys stay in Nomad Variables.
- **Refresh secrets.** After a value changes in Bella, "Refresh secrets" on the Variables page (or
  `POST /v1/apps/{id}/secrets/refresh`) reads every reference again and rolls the running version out
  with the new values, same images; when nothing changed it says so and deploys nothing. An app's deploy
  token may call it.
- A deploy whose reference can't be read fails and names the secret and the provider: not in Bella (422
  `secret_not_found`), Bella refusing the keys (422 `secret_provider_refused`) or Bella down (502
  `secret_provider_unavailable`). Running copies keep the values they have.
- API 0.40.0: `from` on a secret, the provider operations (`listSecretProviders`, `putSecretProvider`,
  `deleteSecretProvider`, `testSecretProvider`), `refreshSecrets` and `secretsRefreshed` on a deployment.
- **Workload identities.** A service may ask for up to 4 Nomad workload identities,
  `identities: [{name: bella, audience: ["bella-spiffe/<environment-id>"], ttlSeconds: 3600}]`, through the
  API, the Compose overlay or Aspire's publisher. Each copy finds a token the cluster signed in
  `/secrets/nomad_<name>.jwt`, which Nomad renews at about half its lifetime; the app shows it to another
  system (Bella Baxter's Nomad attestor, for one) instead of a stored password. Caravana never reads the
  token. Configure shows a service's identities, read-only. A promotion keeps the identities of the
  environment it promotes into. See `docs/workload-identity.md`.
- **The cluster's issuer.** On a host with an `https` console address, every Nomad server signs identities
  with that address as their issuer, and Caravana answers `/.well-known/openid-configuration` and
  `/.well-known/jwks.json` there with Nomad's own documents, so a receiver can check a token. One issuer
  covers every server of the cluster.
- API 0.41.0: `identities` on a service and in the Compose overlay (schema `Identity`), and the two
  discovery documents.

### Changed
- **Updates on a Debian server**: the Operator › Updates page counts the waiting updates with
  `apt list --upgradable` (read inside Caravana's sandbox, never applied) on a host that has no
  `updates-available` file, and names the server's system in its words ("Debian updates"). Package names on
  demand still come from Ubuntu's `pro`, so a Debian server says it can't list them.
- In the console, a registry row's Test and Remove post the entry in a form field
  (`/settings/registries/test` and `/settings/registries/remove`) instead of putting the host in the
  address; "used by" counts the apps each entry covers.
- Redeploying an old version reads its provider references again now: it gets today's values from
  Bella, not the ones it had.
- **A backed-up Postgres service warns about a plain password.** When a service with a `postgres`
  backup gets `POSTGRES_PASSWORD` from its environment instead of a secret, the deploy still works
  and now warns on that field: a plain value shows in the app's definition, its Nomad job and
  exports. Make it a secret to keep it out of all three.

### Fixed
- The API answered `"keep": 0` for a backup that left `keep` out, and `"port": 0` for a Compose overlay that
  left its health port out, which broke the contract's minimums for clients that validate answers. A zero
  is left out now.
- **A down server's times on Operator › Overview** no longer add a date to a time from today. The
  page compared the UTC time with the date in the server's local time zone, so in the hour after
  local midnight east of UTC it said "Nov 12, 23:16 UTC" for a time from the same UTC day.
- A SQLite backup or restore is no longer recorded as failed ("the size of the copy is unreadable") when
  Nomad reports a step's end before its output arrives. Each step also writes its result to a file in the
  copy, and Caravana reads that file when the output is missing.

### Upgrade
- Nothing to do. Migration 0028 adds the template columns and the catalog's one row; apps made before it
  have no template.
- Nothing to do: a new migration (0026) adds the passkeys table and two columns. Sessions that were
  open before the upgrade have not confirmed anything yet, so adding a passkey from one asks you to
  confirm it's you first.
- Nothing to do: every existing entry is a host-only entry, with the same stored credentials and the
  same Nomad Variable. A new migration (0025) adds the path column.
- Apps with a PostgreSQL, volume or SQLite backup get the retention that spares pinned backups at
  their next deploy. Redeploy them before pinning anything, or an old backup may still be deleted by
  the previous retention. Nothing to rerun on the host.
- After the update, each Nomad server restarts once, one at a time, to take the issuer; running apps keep
  running. Nothing to rerun on the host.
- Changing the console's domain later changes the issuer: tell every system that trusts your cluster.

## 0.20.0 - 2026-11-11

### Added
- **Add a server.** Operator › Servers lists every server with its CPU, memory and disk, and **Add
  server** makes a command to run on a new Ubuntu 24.04 machine. Its token works once and for one hour.
  The page shows the checks as they pass: connected, Docker running with its free disk, reaches the other
  servers on the private network, ready to take work. The new server installs Docker, Nomad and WireGuard
  and runs no Caravana service and no Traefik: it takes copies, and public traffic still enters through
  the first server.
- **A private network between servers.** Servers form a WireGuard mesh (`caravana-mesh`, UDP 51820).
  Nomad's own traffic, the apps' ports and the containers' addresses travel on it, so Traefik reaches a
  copy on any server and the services of an app reach each other by name across servers.
- **Nomad's traffic between servers is authenticated and encrypted**, from the first install: TLS on its
  RPC with certificates Caravana issues for each server's own key, and an encrypted gossip. A small root
  agent on every server (`caravana-node`, on a 30-second timer) keeps the server's peers, role and
  certificate in line with the console, and renews the certificate 30 days before it ends without
  restarting Nomad. The console still can't run anything as root: the agent applies values it checks and
  takes no command or path from the console.
- **Three servers survive the loss of one.** With three servers ready, the two oldest joined ones run
  Nomad's scheduler too, so it has three voters. A service with more than one copy has its copies on
  different servers. When a server is lost its copies are replaced on the others, the Servers page shows
  it as down, and it is on the needs-you list and sent to every notification channel. Losing the first
  server keeps the scheduler and the other servers' copies running, but the console and public traffic are
  down until it is back: both live there.
- **Remove a server** that is down, or cancel a join nobody ran, from its page. A server that is running
  is taken out with `install.sh --leave` on it first.
- Each server has its own page, numbers and disk warning; the Running tab names the server of each copy,
  Volumes say which server they are on, and Monitoring's host section has a server select.
- API 0.34.0: `listServers`, `getServer`, `addServer`, `getServerJoin`, `removeServer`, the agent's calls
  (`joinServer`, `syncNode`, `renewNodeCertificate`, with credentials of their own), `getHost?server=`,
  `server` on volumes and on the disk item, and the needs-you kinds `server_down` and
  `server_certificate_expiring`.

### Changed
- All volumes of one service are created on the same server. Before, with more than one server, Nomad
  could have placed them on different ones and the service could never start.
- `caravana <a word it doesn't know>` prints the usage and exits 2. It used to start the server.

### Fixed
- A restart of Nomad (an installer run that changes Nomad) could replace running copies: systemd gave a
  container's network interface a new address just after it was made, and Nomad, checking each copy
  after its restart, no longer knew it. The installer now tells systemd to leave those addresses alone.
  Copies started before that can still be replaced once, by the next Nomad restart.

### Upgrade
- Rerun the installer on your server. It sets up the private network's interface and Nomad's
  certificates, and Nomad restarts twice, once only (the second restart moves its raft address to the
  private network). Apps keep running, but Nomad may replace a copy whose network it can't verify after
  the restart: an app with one copy may not answer for a few seconds. Until then, Add server says to run
  the installer first.
- To add servers, open UDP 51820 between them at your provider's firewall. The ranges `10.97.0.0/16`,
  `10.98.0.0/24` and `10.99.0.0/24` must be free on every server.

## 0.19.0 - 2026-11-07

### Added
- **SQLite backups that don't stop the app.** A service that keeps its data in one SQLite file on a
  volume can be backed up with the `sqlite` engine: `backup: {engine: sqlite, file: /data/app.db}` in
  its definition or Compose overlay, **SQLite file** in the Compose form, or **A SQLite file instead** on
  the Backups tab. Each backup is a consistent copy made with `VACUUM INTO` while the service keeps
  running, checked with `PRAGMA quick_check`, gzipped and uploaded as `<time>.sqlite.gz` to the backup
  destination, with the same schedule, retention, Back up now, needs-you items and notifications as the
  other engines. A restore downloads and checks the backup while the service runs, then stops it only for
  the few seconds it takes to put the file in place, keeping the file's owner and mode. In WAL mode the
  copy never blocks the app's writes; with a rollback journal they wait while it reads. A service with a
  sqlite backup runs two small idle helper tasks beside it (`caravana-sqlite` and `caravana-upload`,
  48 MB reserved together). API 0.32.0 (`BackupPolicy.file`, the `sqlite` engine).
- **Update Caravana from the console.** When a newer release is out, Operator › Updates has **Update to
  X…**: a confirmation page says what restarts (the console for about a minute, and Nomad or Traefik when
  the release changes their versions; apps keep running), and the update starts within a minute. The page
  follows it while the console restarts and says how it went: updated, rolled back with the reason, or
  failed. A rolled-back or failed update is on the needs-you list and sent to every notification channel.
  The console still can't run anything as root: it only writes a request holding a version, and a root
  timer from the installer (`caravana-update.timer`) checks the version, downloads that release's
  installer and binary, verifies them against the release's checksums and runs the installer, which puts
  the old version and its data back if the new one fails its health check. **Automatic caravana updates**
  (on Updates, off by default) install patch releases (0.18.x) at a set UTC hour, and never retry a version
  that failed. API 0.33.0 (`requestUpdate`, `listUpdateRuns`, the updater's state and the automatic
  setting on `getUpdates` and `putUpdateSettings`, the needs-you kind `caravana_update_failed`).

### Upgrade
- Every app with a volume gets an updated `caravana-volumes` task on its next deploy;
  an app needs one deploy with this version before its first sqlite restore (setting the policy is one).
  `CARAVANA_SQLITE_IMAGE` (`-sqlite-image`) replaces the pinned `alpine/sqlite` image if you mirror
  images.
- To update from the console, rerun the installer of this release once on the server: it adds the updater
  (`/usr/local/libexec/caravana-update`, `caravana-update.service` and `.timer`, and
  `/var/lib/caravana-update`). Until then the Updates page says to.

## 0.18.0 - 2026-11-05

### Fixed
- **Deploying an app's Compose file from the console keeps its domains' options.** Saving the file on
  Configure (or Deploy from Compose of an app that exists) dropped each domain's path, www redirect and
  Team only, since the form's Domains box held host names only. The form of an existing app has no
  Domains box now: a deploy from it keeps every domain as it is, and domains are added and changed on the
  app's Domains page, which also works for an app that keeps its Compose file. Configure lists each
  domain once, in its Domains panel, with Add domain. A file that removes a service names the domains
  that stop answering. New app › Compose file still takes its domains in the form.

## 0.17.0 - 2026-11-04

### Added
- **A light theme.** The console follows the browser's choice: dark, as before, unless the browser
  prefers light. **Settings › This browser › Appearance** forces one (Match the system, Light, Dark),
  kept in a cookie of that browser only, so it holds on the sign-in page and after sign-out. It is the
  same look with the same rules: status is the only colour, every status keeps its shape, depth is
  distance from the panel face. The terminal page's terminal stays dark in both. Two things read a shade
  darker in both themes on the way: a field's placeholder and the Logs level chip that is off are Label Text
  now, and the terminal's box has no black band at its edges.
- **A backup run says who started it.** A run started with Back up now reads "by you" on the Backups tab,
  and `owner` as its `trigger` in the API (`Backup.trigger`, and the runs of a built-in schedule); a run its
  schedule started reads `timer`. Runs from before this release read `timer`. API 0.31.0.

### Security
- **An ntfy topic URL is a secret now**: it lives in the channel's Nomad Variable like a Slack or Discord URL,
  SQLite and the API keep only its host (`ntfy.sh/••••`), and a channel from before moves there on its first
  listing or send. API 0.30.0.

### Changed
- **The project page leads with the apps**: one tab per environment, the environment's apps as a table
  (status, copies, address, version and when; problems first), and a rail with how the environment was last
  deployed, what needs you there, the apps that can be promoted and its newest deploys. The display name,
  environments and Delete project moved to **Project settings** (`/projects/<project>/settings`).
- **The sidebar's order**: Home, Projects, Logs, Monitoring and Schedules under Workspace, Domains under a new
  Configure group.

### Fixed
- **A domain that points here and at another address is "DNS points elsewhere" again, even with a valid
  certificate.** An old A record left beside the new one, or an AAAA record to another server, sends some
  visitors to that host, and a proxy never answers with the origin's own address. The row, its banner and
  the needs-you item name the record to remove. A domain whose addresses are all a proxy's (or none this
  host's) stays live by its certificate.

## 0.16.0 - 2026-11-01

### Added
- **The Operator view**: a Developer/Operator toggle under the brand in the sidebar, and three
  pages about the host Caravana runs on. **Overview** (`/ops`) has the server panel (size, OS,
  kernel, CPU, memory and disk meters, every running copy), every app across projects and
  environments, the needs-you list and a feed of what happened lately in Caravana's own words.
  The **server page** (`/ops/servers/<name>`) has its state, numbers, the copies running on it,
  its facts and recent events, including boots and Caravana upgrades. **Updates** (`/ops/updates`)
  shows a newer Caravana (with its release notes and the command to run), the OS updates and the
  pending reboot read from files on the host, how to apply each by hand, and past updates. It
  reads and never applies: nothing here installs, restarts or reboots.
- **API 0.29.0**: `getHost` gains a `node` block, `listActivity`, `getUpdates`,
  `putUpdateSettings` and `checkUpdates`, the needs-you kinds `os_reboot_required` and
  `os_security_updates`, and the `caravana.release` notification (one message per new release,
  to every channel that isn't paused).
- **A stop timeout per service** (API 0.29.0): `stopTimeout` (1 to 30 seconds), how long Nomad
  waits after the stop signal before it kills the container, on a deploy, a restart, a stop and a
  volume backup.
  Unset is 30 for a service with a volume and Nomad's 5 otherwise. Compose's `stop_grace_period`
  sets it, a promotion takes the source's, and Configure shows it as "Stop timeout".

### Changed
- **A service with a volume now gets 30 seconds to stop** (before: Nomad's 5). A volume backup
  stops the service, and an in-process database such as Uptime Kuma 2's embedded MariaDB that is
  killed mid-shutdown leaves a crash-consistent archive and runs crash recovery at every start.
  The cost: a service that ignores the stop signal (a `sh -c` wrapper that doesn't pass it on)
  now takes up to 30 s to stop on each deploy and backup. Set `stopTimeout` lower for such a
  service.
- **Compose's `stop_grace_period` is honoured**, rounded up to whole seconds, instead of ignored
  with a warning. More than 30 s is refused, naming the field: Nomad clients cap a task's kill
  timeout at 30 s (`max_kill_timeout`).
- A copy is "starting" until Nomad decides its health, in a rollout and outside one, instead of
  showing as healthy for a moment.
- The needs-you wording has one source, so the home, the Operator pages, the feed and the
  notifications say the same words, with names, versions and kernels in mono.
- vCPU values have two decimals, and whole totals are whole.
- Dates read "Oct 22". The local time leaves out its date when it is the UTC date.
- The sidebar's nav marks wear their hue.

### Upgrade
- Redeploy each app that has a volume once, so its job gets the stop timeout (the running job
  keeps Nomad's 5 s until then). For Uptime Kuma 2 (embedded MariaDB) that is enough; or set
  `stop_grace_period: 30s` in its Compose file. Then check that the next start's log has no
  "crash recovery".
- For the Operator view, nothing to rerun: no new Nomad capability and no installer change. The
  store gains four small tables when the new version starts.
- The release check is on by default and can be turned off on Updates. It fetches only GitHub's
  latest release and its files (at most once a day, plus Check now) and sends nothing about the
  server. Ubuntu's `pro` command runs only when you ask for package names.

## 0.15.0 - 2026-10-30

### Added
- **API 0.28.0**: `Deployment.registeredAt` (the time Nomad accepted the job, `null` until it did),
  the time the console splits a deploy's stages on. `AppStatus.state` now says what each of its
  six states means.

### Changed
- **Configure of an app deployed from a Compose file** says why it looks different: Caravana keeps
  the file, so the app is edited through it, while an app deployed from an image is edited field by
  field. When the last deploy came from CI, it adds that a deploy from CI can replace changes made
  here, so lasting changes belong in the source.
- **Secrets in the Compose form** (New app, Deploy from Compose, Configure) are one row each: the
  name at the left, its input at the right, so a long name such as
  `Frunchy__Auth__Providers__Umbral__ClientSecret` no longer runs into the next one. "Leave a value
  empty to keep it." is said once. A new secret's name and value sit side by side.
- **MCP**: `deploy_image`, `promote_app` and `redeploy_version` are marked destructive, so agent
  clients ask before running them. `docs/mcp.md` now says what bounds an agent: the server offers
  no action tools without `--allow-actions`, but the token is the real limit, since an agent with
  a shell can read the token file. Use a deploy token scoped to one app. It also warns that deploy
  names and messages and env values are text someone else may control.
- An upgrade that rolls back restores Caravana's binary and data only. Nomad's policies, Caravana's
  settings and its systemd unit stay at the new version, which the older version tolerates
  (policies only ever add capabilities).

### Fixed
- **Log lines written before a copy's last restart keep their own times.** The Logs page took a
  copy's latest start as the earliest a line of its first log file could have been written, but a
  restarted task keeps appending to the same file, so every line from before the restart was
  refused and given an estimated time near the restart: an app restarted nightly by its volume
  backup showed days-old failures as today's. The lower bound is now when Nomad made the copy,
  which a restart doesn't move. The API's `Copy.startedAt` is documented as it always was: the
  tasks' latest start.
- **The installer validates and quotes its options.** `--email` and `--acme-email` must be plain
  addresses and `--domain` a host name, or it refuses, naming the option, before changing anything.
  The values it writes into `install.env` and `caravana.env` are quoted, and the installer reads
  `install.env` as text instead of sourcing it.
- An exported jobspec says in its header that it is rendered with this Caravana's current settings
  (entrypoint, certificate resolver, default memory and CPU, helper images), so an old
  deployment's export can differ from the job that ran if those settings changed since.
- Two console reads that failed without a word (the Deploying now card's redeploy source, and the
  history behind "(v0 again)") now log a warning. The "form too large" hint says to shorten the
  longest field.

## 0.14.0 - 2026-10-27

### Fixed
- **Domains behind Cloudflare's proxy** (or another proxy or CDN) with a valid certificate are
  live, not "DNS points elsewhere". Their DNS answers the proxy's addresses, not the host's, but a
  trusted certificate from Traefik proves the issuer reached this host, so the certificate now
  decides: live, or "certificate expiring". The DNS line says "· Cloudflare's proxy" (or "· a proxy
  or CDN in front of this host") as information, and the Add panel shows a Cloudflare address as a
  warning that explains the origin, not as a failure. The needs-you items and notifications for
  such domains clear by themselves at the next check (every 15 minutes at most), with one
  "resolved" each. A domain with no valid certificate yet still reads "DNS points elsewhere".

## 0.13.0 - 2026-10-26

### Added
- **Schedules**: a command on a timer in a fresh copy of an app. A schedule names an app and one
  of its services, a command (no shell implied: use `sh -c '…'`), when it runs (words such as
  "every day at 03:00" or "weekdays at 09:00", or a cron line), a stop-after limit (5 min to
  2 h), the memory of the run, and whether a run is skipped while the last one is still going.
  Each run starts a copy from the service's newest healthy deployment (the same image, variables
  and secret values), receives no traffic, and ends with the command; it is recorded with its
  exit code and the last 64 KiB of each output stream, with the service's secret values masked.
  Run now, Stop this run, Pause and Resume, Edit and Delete. A failed run (an exit code, the
  limit, couldn't start) is on the needs-you list and goes to the notification channels as a
  problem; three skipped runs in a row are a warning. Each service's backup appears in the same
  list as a built-in schedule. A service that mounts a volume can't have a schedule (its volume
  allows one copy). The Schedules page is in the sidebar; an app's Configure page lists its
  schedules.
- API 0.24.0: `listSchedules`, `createSchedule`, `getSchedule`, `updateSchedule`,
  `deleteSchedule`, `runSchedule`, `pauseSchedule`, `resumeSchedule`, `listScheduleRuns`,
  `getScheduleRun`, `stopScheduleRun` and `getScheduleRunOutput` (`text/plain`, never cached);
  `AttentionItem.kind` gains `schedule_failed` and `schedule_skipping` with `schedule` and
  `scheduleId`; the notification event gains `schedule` and `exitCode`, and documents `origin`,
  which it has sent since 0.8.1. Deploy tokens can't use any of it.
- Every clock time the console shows (a schedule's next run, a run's start, a backup's time, a
  deployment's Live time) reads in UTC with the viewer's local time beside it ("14:15 UTC ·
  16:15 local"), added in the browser; without JavaScript the UTC time stands. Schedules and
  backups are written in UTC; there is no timezone setting.

- **Domains**: every address your apps answer to, with its state, on **Domains** in the sidebar
  and on each app's Domains page. A row says where the address goes (the app, its service and
  port, the environment) and one of: live, getting its certificate, DNS points elsewhere (with the
  address seen and the one expected), no DNS record yet, certificate expiring and not renewed,
  served with Traefik's own certificate, a redirect, not served (the app is stopped or has no
  healthy deployment) or couldn't check. The state comes from Caravana's own checks: the name
  asked of the system's resolver and of two public ones, and a TLS handshake with Traefik for that
  name, so it reads the certificate Traefik really serves. Caravana checks every address every 15
  minutes, and every minute while a Domains page is open; **Check now** asks again at once.
  Opening a row says what the state means and what to do.
- A domain's options are switches in its row: **Team only** (HTTP basic auth, user `team`; Caravana
  makes the password and shows it once, **New password** replaces it with no deploy), **Redirect
  www** (the other of `www.host` and `host` sends visitors to this one, keeping the path and
  query) and a **path** (`/api`: only that prefix goes to the app). **Force HTTPS** is on for every
  domain and says so. Each option you change is a deploy of the app, like any change to its
  definition; an app deployed from a Compose file keeps its file, and the page edits the overlay's
  domains. Team only's password hash is kept in SQLite and handed to Traefik through a Nomad
  Variable; no job, export, record or log holds the password or its hash.
- **Add a domain** shows the DNS record to create (an A record to this host) and
  **Check now** before you save: whether the name already points here, and what certificate it will
  get. An address another app already uses is refused (409 `domain_taken`). Configure's Deploy
  panel has **Domains go to** when a service has several ports.
- Two needs-you items and notifications: **DNS points elsewhere** (a domain whose address is now
  somewhere else, with the address seen) and **Certificate expiring** (not renewed inside the warn
  window), each opened and resolved like any problem and pushed to every notification channel.
- **Settings › Certificates**: every certificate Traefik holds for your addresses (issuer, when it
  renews, when it ends), who issues them (Let's Encrypt production or staging, or none) and the
  contact address, read-only: they are the installer's settings. **Warn when** (7, 14 or 30 days
  before the end, 14 by default) is the one setting you can change. The sidebar's Settings entry
  shows a mark when a certificate is expiring.
- API 0.25.0: `listDomains`, `getDomain`, `checkDomain`, `rotateTeamPassword`,
  `getCertificateSettings`, `putCertificateSettings` and `listCertificates`; `path`, `wwwRedirect`
  and `teamOnly` on `App.services[].domains[]`; `Deployment.teamPasswords` (the password, once,
  `no-store`); `AttentionItem.kind` gains `domain_dns_elsewhere` and `domain_cert_expiring`;
  the notification message gains `domain`, `addressSeen` and `expiresAt`. A deploy token is still
  refused on every domain route and may turn Team only on for its own app.

- **Logs**: the output of every copy of every service of one project › environment on one page,
  **Logs** in the sidebar, newest first. Caravana reads it live from Nomad on every view and
  stores no line (what an app prints may hold anything, so none of it is kept, logged or sent in
  a live notice). Each line's **time** and **level** are read from the line: a JSON line's fields,
  the usual leading timestamps, a time inside the Common Log Format bracket, and the first words
  for the level (`ERROR`, `[warn]`, `E1025` and the like); an indented continuation line (a stack
  trace) takes the level above it; a line that matches nothing is info, **on stderr too** (Go's
  `log` writes there with no level). A line with no time of its own shows `~` and the time of the
  line before it, and a file whose times disagree with its last write (a container in another
  time zone) is marked the same way, never placed hours off. Control sequences (colors, links,
  progress `\r`, NUL) are removed, not rendered, and repeats of the same line are folded into one
  row with a count (an nginx health check every 10 s is one row).
- On the page: a rail of services with the number of copies and a hue each (a copy that has
  stopped but whose output Nomad still holds reads "(gone)"); a **histogram** of what was read
  with the error share of each bar and a marker for each deploy, where the part before what was
  read is hatched and never drawn as zero; **deploys as rows** in the stream ("started rolling
  out", "is live", "failed its health checks · rolled back", with who did it); the search
  (a word or a status code, case-insensitive, over the text and the app and service names); the
  ranges (15 minutes, 1 hour, 24 hours, 7 days) and the level chips with counts; **Only this
  service**; **Lines around this** (the same copy, both streams, every level, the line
  highlighted; it follows the line itself, so two lines in the same millisecond never get mixed
  up, and it says so when Nomad has already rotated that file away); **Raw** for a JSON line;
  **Show older**; and "Older lines were dropped." when what was read begins at the oldest line
  Nomad keeps. **Live** follows new lines while the page is open and **Paused** counts them
  instead. **Download as a text file** writes the filter, oldest first, one line per row with the
  time in UTC, the service, the copy, the stream and the level.
- A page reads at most 1 MiB per stream (16 MiB for the page) and for at most 5 seconds, two
  pages at a time, so a busy app or a starved node answers with what was read and says so ("read
  from 14:02 UTC", "not all read in time") instead of hanging. Search and the histogram see what
  was read.
- API 0.26.0: `listLogs`, `getLogsAround` and `downloadLogs` (`text/plain`), all `no-store`, and
  all refused to a deploy token. `getLogs` (the per-app read) gains `id`, `level` and
  `timeSource` on each line; `listLogs`' description writes out the level and escape rules so a
  client can match the page.

- **Monitoring**: how your apps and the host are doing, on **Monitoring** in the sidebar. Four charts for a project › environment (6 hours by default; 1 hour, 24 hours
  and 7 days too): **requests**, **errors** (the share that were 5xx), the **slowest 5 %** of
  requests (the time that 19 in 20 beat) and **memory**, each drawn against the same 10 minutes of
  the last 7 days (a shaded band from the lowest to the highest, a line for the usual), with a
  marker for each deploy. Above them, the services that are **unusual** come first, each with what
  it did and since when (its value, "usually 210 ms"), the deploy
  nearby ("It started 2 minutes after web v24 rolled out") and, for memory and restarts, the last exit;
  below, a table of every service sorted unusual first (or by traffic, or by memory) with its
  requests, errors, slowest 5 %, memory against its ceiling, CPU sparkline and restarts. A service
  with no domain shows "—" for the request numbers, not zero. Caravana reads Traefik's numbers and
  Nomad's every minute and keeps minute rows for 48 hours and 10-minute rows for 8 days (a few MB
  in its SQLite file); nothing is kept per request, and websocket traffic isn't in the numbers.
- **The host's capacity**, at the foot of Monitoring: memory and CPU **used** and **reserved** (what
  Nomad has promised to the apps, counted by Nomad's own rule for startup tasks), the two disks
  worth watching (the one holding Nomad's data and the one holding Docker's images, one row when
  it is the same disk), a 7-day memory chart, and **"room for about 4 more apps like whoami"**
  (the app in the middle of your apps by memory, and whether memory or CPU runs out first). The
  Apps home has a **Platform** panel with the same numbers and a link.
- **Disk nearly full** on the needs-you list and in notifications: a watched disk at 85 % opens an
  item (a warning; failed from 95 %) that says it the same way everywhere, in the console, the API
  and every message: "The disk at / is 87% full: 1.1 GB left." It resolves once the disk is below
  83 %, so a disk at 84 % doesn't flap, and the disk's meter keeps showing the item's state until
  then. A disk that rises from warning to failed sends one more message (`problem.worsened`: "The
  disk at / is now 96% full: 410 MB left."); a fall sends nothing. Slack, Discord, ntfy and webhook
  channels get it like any problem.
- Monitoring reads as the rest of the console does. A row's mark is the app's own status first (■
  not running or deploy failed, ○ stopped, ◐ rolling out; ◆ only means "unusual against its week",
  and only for a service that serves), and a service that serves nothing gets no "less traffic than
  usual" issue (its cause is on the needs-you list). A chart's head is the last 10 minutes at every
  range, said so, and each chart has a scale on its top line (Errors never zooms in below 5 %) and
  its band's edges drawn. The host's meters read "1.7G used · 1.3G reserved of 1.9G" with the
  reserved hatching above the fill; CPU is in vCPU everywhere; the room sentence says when memory in
  use is already at 85 % or more. The minute's refresh swaps the issues, each chart and each row in
  place, so the sort bar, keyboard focus and a chart you are pointing at stay where they are.
- API 0.27.0: `getMetrics` (`GET /v1/metrics`), `getAppMetrics` (`GET /v1/apps/{id}/metrics`) and
  `getHost` (`GET /v1/host`), all read from the stored samples (a gap is `null`, and `sources` says
  what couldn't be read); `AttentionItem.kind` gains `disk_nearly_full` with `mount`, `holds`,
  `usedPercent`, `freeBytes` and `level`, and the notification message carries the same five
  properties. A chart's `now` is the last 10 minutes at every range (the window the unusual rules
  read), not the range's newest point. Deploy tokens can't use any of it.

### Changed
- Dim text raised to fg-3 for contrast across the console: counts, times, the copy id on Logs and other
  small labels that were drawn in the dimmest grey now read a shade brighter.
- The Backups tab's run and next-backup times are drawn as clock times (UTC, local beside them).
- An app's Domains page grew a status and a certificate column (the same rows as the Domains
  page, filtered to the app), and its domains are edited there with the options above.
- An app's **Logs** tab is now the same page filtered to the app, with "All logs" to go to the
  whole environment; its Copy and Stream selects are gone (the rail and the filters replace
  them).
- `getLogs`: `text` no longer carries escape sequences, and the tail lines now have a `time`
  (read from the line, or estimated) where they had none. A client that read the colors out of
  `text` loses them.
- The Running tab's **memory** (and `listCopies`' `usage`) leaves the page cache out: it is what the
  app holds (Nomad's `Usage` minus `Cache`), the number Monitoring uses, so it drops for apps that
  read files, such as a database or a static site. A copy whose usage Nomad didn't measure (not
  running, or collection off) shows "—" instead of 0 MB.

**Upgrade**: rerun the installer. Traefik is restarted once (a few seconds without HTTP on 80 and
443): it now reads its configuration from a directory so that Team only can hand it password
hashes, and the installer says so when it does it. The installer also writes three lines into
Caravana's settings: `CARAVANA_ACME` and `CARAVANA_ACME_EMAIL` (what Settings › Certificates
shows) and `CARAVANA_EDGE_ADDRESS=127.0.0.1:443` (where Caravana connects to read each domain's
certificate). The scoped Nomad policy needs no new capability (Traefik reads its own job's
variable, and Caravana already writes `nomad/jobs/*`); a schedule run's job is one more batch job
while it runs and is purged after. Until the installer is rerun, a domain with Team only is
refused by Traefik (its router is disabled and answers 404).

**Logs, upgrade**: nothing to rerun. The scoped Nomad policy needs no new capability (the page
uses `read-fs`, which it has had since 0.4.0's volume backups), and nothing is migrated or
stored. The page shows only what Nomad keeps: by default 10 files of 10 MiB per stream for each
copy, so how far back it reaches depends on how much the app prints, and a copy is readable
until Nomad collects it. A host whose Caravana token predates `read-fs` must rerun the
installer, or the app's Logs tab says Nomad refused the read.

**Monitoring, upgrade**: rerun the installer. Traefik is restarted once (a few seconds without HTTP
on 80 and 443) to turn on its request numbers, and the installer says so when it does it. Caravana's scoped Nomad policy gains `node { policy = "read" }`
(for the host's memory, CPU and disks; no drain, no write), and `caravana.env` gains
`CARAVANA_DOCKER_ROOT` (read from `docker info`). Until it is rerun, Monitoring says what is
missing and to run the installer again (Traefik isn't serving its request numbers, or the token
can't read the host). History builds from the upgrade: the first day has no
band and no "usually" (the page says it is still being learned), a band appears with the first
earlier day and is complete after 7.

## 0.12.0 - 2026-10-22

### Added
- API 0.23.0: `Deployment.tokenName` is the name of the API token that made a deploy (`deployApp`,
  `deployCompose`, `promoteApp`, `redeployDeployment`), as it was then. It is absent for a deploy from
  the console, by the webhook, and for deployments from before. Deployments also keep when Nomad
  accepted their job, which the console reads.
- The Apps home shows **Deploying now**: a card for each app with a rollout in progress, with what it
  carries (who pushed it, a promotion, a redeploy), its copies as chips (each with the version it runs,
  the new version's first; starting and stopping ones marked) and, under them, how many new copies are
  healthy. It updates live and is gone when the rollout ends. While an app rolls out its Version cell
  reads `v5 → v6`.
- A filter on the Apps home, once there are more than 5 apps: by name, project, environment, image or
  address, by state and by kind. "Needs you" is the apps with an item in the needs-you list. An app that
  isn't a plain image app has its kind (compose, database, volume) after its name.
- The Activity rail, a deployment's entry and the app's summary say who deployed in the same words:
  "pushed to main by ana · 4e0a77a", "promoted from staging", "through the API by ci-github", "by the
  webhook", "from the console" ("Last deployed 26 minutes ago, promoted from staging."). An entry's run
  link is on the same line.
- Deployments in the history have a stages strip: Queued, Roll out and Live, with the wait, the
  rollout's progress ("1 of 2 new copies healthy") or duration, and the time it went live. The panel is
  drawn for a rollout in progress, the newest deployment and any that failed or was reverted; older
  ones get the same stages as one line. A reverted deployment's raw line from Nomad is prefixed "Nomad
  said:". After a rollback the app and its entry say what the running version repeats: "v3 (v1 again)
  keeps running."
- API 0.22.0: `AppStatus.services` lists, for each service of an app, its wanted and healthy
  copies (`name`, `wantedCopies`, `healthyCopies`), in the app's service order. It is absent for
  an app with no services.
- A Projects page (`/projects`) lists every project with its environments and app count, each row
  a link to the project. "New project" is on it.
- "Back up daily" on the Backups tab: a service with a database image (PostgreSQL, with a port) or a
  volume and no backup gets a row offering it. One click sets the backup (every day at 03:00 UTC,
  the last 7) and deploys; an app that keeps its Compose file keeps it, with the backup in its
  overlay.
- Variables & secrets (`/apps/{id}/variables`) and Domains (`/apps/{id}/domains`), two pages of
  Configure. Variables lists every secret (a lock and ten dots, never a value) and variable of the
  app, sets or replaces one (a secret with "Keep as a secret"), edits a service's variables as a
  `.env` text, and removes a secret. Domains lists the app's domains with a link to open each,
  adds one (with the DNS record to create) and removes one. Each change is a deploy, refused with
  the page again if the app changed since the page was drawn.

### Changed
- The console has one select, 32px tall with the field's 13px mono (it was 38px and 14px); the filter's
  and the Logs toolbar's buttons match it.
- Settings is one page per entry under a grouped nav: Account (`/settings`), Registries
  (`/settings/registries`), Backup storage (`/settings/backup-storage`), Notifications
  (`/settings/notifications`) and API tokens (`/settings/tokens`). The nav shows each entry's count, or a
  mark when something is breaking (a refused registry, a failed backup or a missing destination while a
  service has a backup policy, a failed delivery, a token unused for 90 days); the rows mark more (a paused
  channel, a full token without an end date). Registries say how many apps use each and "changed · not tested
  since" after a save; Notifications and API tokens lead with what needs a look, and an ntfy topic is shown
  by its host only, like a Slack URL. A failed backup says which service of which app, and why.
  `/settings/account` and `/account` redirect to `/settings`; every form posts where it did, and
  answers with the entry's own page. Links to `/settings#registries` and the like now land on Account:
  use the new addresses.
- The console's sidebar and top bar follow the design. The sidebar links Home, Projects and
  Settings (the pages that exist), with the host's initial, the host and the version at the top
  and the account row at the foot, where Sign out is now an icon button. The top bar's
  breadcrumbs read `project / environment` and "New app" is on every page.
- An app's header has its actions in the title row: Restart, Stop… and Deploy (a link to the
  deploy form), or Start when the app is stopped. A "← Home" link sits above the name, and the
  Running tab has a status mark when the app isn't healthy.
- An app with several services names each one and its copies, such as "2 services running v2:
  hollo and postgres, 1 copy each", instead of "2 copies running". A service short of its own
  copies now makes the app degraded even when another has a surplus.
- An app whose newest deployment failed or was reverted shows a "deploy failed" pill even while an
  older version still runs, and the Apps list sorts it first. Its summary and the needs-you list
  say the same sentence, "v3 failed its health checks. v2 keeps running." (or "No copies are
  running."). "0 of 1 copies healthy" now says so when copies exist and none is healthy.
- Configure is a short form: per service, Copies & size (copies, CPU, memory, ceiling) and Deploy
  (image, port and the health check), a read-only "Also set" for what the form leaves alone, then
  Domains and Secrets panels that link to their pages. The environment, the domains and the secrets
  left the form, and saving it keeps them as they are. The registry notice shows when an image
  can't be pulled for want of credentials.
- On the Variables page "Keep as a secret" is ticked by default.
- The Backups tab is redrawn: a row for each backed-up service that opens to its last 30 days (one
  bar per day, each a link to its run), its last ten runs with Restore…, "Restore from the last
  backup" and "Back up now", and the volume's host path and size; the restores follow. The
  console's fields are 32px tall (the sign-in's stays 42px) and a select is 38px.
- The app header offers only what can work: Restart and Stop… need a live version, and "Promote
  to <environment>" needs a healthy newest deployment with its definition recorded; the line is
  labeled "Other environments". On narrow screens the back link also names the project and
  environment.

## 0.11.0 - 2026-10-21

### Fixed
- An app can no longer take the console's own domain. Giving an app the domain in
  `CARAVANA_PUBLIC_URL` made Traefik hold two routes for it, and the console answered 502 while
  that app rolled out. Every way of saving or deploying an app (the API, the console's forms,
  Compose, Promote) now refuses it, naming the domain, and so does a redeploy or webhook of an
  app that already has it. The console's own route in Traefik also now has top priority, so no
  app's route can win over it.
  - **Upgrade:** rerun the installer on an existing host to put the route change in place. If an
    app uses the console's domain today, give it another one first (Configure).

## 0.10.0 - 2026-10-21

### Added
- Coding agents can read and act on an installation: `caravana mcp` is an MCP server that an
  agent such as Claude Code starts on your machine. Give it the console's address and an API
  token (`CARAVANA_URL`, and `CARAVANA_TOKEN` or `CARAVANA_TOKEN_FILE`). The agent can then answer
  "is umbral healthy?" or "why did the last deploy fail?" itself.
  - It reads projects, apps, deployments, copies, logs, volumes, backups, recent actions and the
    needs-you list, and it can wait for a deployment to end.
  - With `--allow-actions` it can also redeploy, deploy a new image to a service, roll back,
    promote, restart, stop, start and back up now.
  - A deploy token keeps it to one app. It never offers deleting, restoring, Run a command, the
    terminal, or any setting that holds a secret, and it never logs the token or an answer.
  - Setup: [docs/mcp.md](docs/mcp.md).
- Releases include the `caravana` binary for macOS (`darwin_arm64` and `darwin_amd64`), for
  running `caravana mcp` where the agent is.

## 0.9.1 - 2026-10-19

### Fixed
- The terminal opens on a host behind HTTPS. It said "Couldn't connect" every time: Traefik
  marks a websocket request as `wss`, not `https`, so Caravana read the request as plain HTTP,
  looked for the wrong session cookie and answered 401. Caravana now takes `wss` from a trusted
  proxy as HTTPS. When the session is the reason a terminal can't connect, the page now says so.

## 0.9.0 - 2026-10-19

### Added
- A service may set its `entrypoint`: the program and its first arguments, replacing the
  image's own, with `command` and `args` after it. A Compose file's `entrypoint` (list or
  string form) is now honored instead of refused. Configure shows it beside the command and
  keeps it when you save, a promotion takes the source's, and the exported jobspec writes it.
  Nothing to do when upgrading beyond rerunning the installer.
- API 0.21.0: `Service.entrypoint` (an array of strings, at most 64 items of at most 4096
  bytes, none empty), and `entrypoint` among the parts a promotion preview can list as changed.
- A terminal in a running app: the Running tab has a Terminal link for each copy, and it opens
  an interactive shell in that copy, drawn in the page (it needs JavaScript; Run a command stays
  for the cases that don't). Pick the shell: Automatic starts bash when the image has it and sh
  otherwise, or choose bash or sh. Colors, the arrow keys, history, resizing the window and
  programs like `top` or an editor work. Nothing typed or printed is kept: not in the logs, not
  in the app's history, not in a notification. What is recorded is that a terminal was opened,
  its shell, how long it lasted and how it ended. A terminal closes after 15 minutes without
  input, or after 60 minutes, and at most 5 are open at once. Only a signed-in console or a
  full API token can open one; a deploy token can't, and neither can another website (the
  request must come from the console's own address). It replaces SSH for looking around inside
  an app. Nothing to do when upgrading beyond rerunning the installer: Nomad's `alloc-exec`
  came with 0.8.0.
- API 0.20.0: `openTerminal` (`GET /v1/apps/{id}/copies/{copyId}/terminal`, a websocket; its
  messages are described in the operation). A new code, `too_many_terminals` (429).

### Changed
- A Compose file as Aspire generates it is accepted: `networks.*.driver: bridge` and
  `volumes.*.driver: local` (the defaults, which Aspire writes out) no longer fail. Another
  driver is still refused, and a refused network driver now says it is about networks, not
  volumes. Networks are warned about only when a file declares more than one ("networks don't
  separate services here", once, on `networks`), since that is when someone meant to keep services
  apart; a single network, like the one Aspire always writes, joins every service already and
  gets no warning. It used to be one warning per service plus one for the file.

## 0.8.1 - 2026-10-19

### Added
- Deploy from CI. Your GitHub workflow builds the image and a new step,
  `Cosmic-Chimps/caravana-action@v1`, deploys it: it waits until the app is healthy, prints the
  deploy's warnings, fails the workflow with the reason when the deploy fails or is reverted, and
  can promote to another environment afterwards. The action is its own repository; Caravana
  never builds an image.
- Deploy tokens: a token that can deploy only one app (its name, in every environment of one
  project). If it leaks it can deploy and promote that app, read its deployments and create it,
  and nothing else: not other apps, not Settings, not tokens. Make one in Settings › API tokens
  ("Only for one app") or on an app's Configure tab ("Create a deploy token for this app"). Like
  every token it is shown once.
- Where a deploy came from: a deploy started by the action records the commit, the branch or tag,
  who pushed and the workflow run. The history says "from CI" with a link to the run, and Slack,
  Discord, ntfy and webhook notifications of that deploy carry it too.
- New app › "From a GitHub repository": create the app without deploying it, get a deploy token
  for it, and copy the workflow and the repository secret to add. Your next push deploys it.
- API 0.19.0: `createToken` takes a `scope` (`{project, app}`) and `listTokens` shows it; a deploy
  token gets 403 `token_scope` for anything outside its app. `deployApp`, `deployCompose`,
  `promoteApp` and the webhook accept optional `Caravana-Origin-Commit`, `-Ref`, `-Actor`, `-Run`
  and `-Repository` headers (422 naming one that breaks its rule), and `Deployment` gains
  `origin`.

### Fixed
- Volume backups and restores failed with "the copy didn't pick up the request" once Nomad had
  been restarted on the host (as rerunning the installer does) after the app's copy started:
  Nomad then stops handing new requests to the copy's backup task until the copy restarts. A
  backup or restore now restarts the copy anyway when the request isn't picked up, which hands
  it over, so it works again without restarting the app by hand.
- A "Back up now" or a restore from the console no longer fails with an error when you leave the
  page while it starts; it goes on to its end.

## 0.8.0 - 2026-10-19

### Added
- The console's sidebar shows which Caravana it is, under the host name: `v0.7.0` for a release,
  `dev` for a build of your own.
- Run a command in a running app: the Running tab has a "Run a command" form for each copy. Type
  a program and its arguments (quotes work like in a shell; for pipes or variables run
  `sh -c '...'`) and the page answers with what it printed, what it wrote to stderr and its exit
  code. A command that runs longer than a minute is stopped and the answer says so; output past
  64 KB is cut and says so. The output is shown once, on that answer, and is kept nowhere: not in
  the logs, not in the app's history, not in a notification, not when you reload. What is
  recorded is that a command ran, its first word (not its arguments) and its exit code. This
  replaces SSH and Nomad's CLI for things like resetting an app's admin credential.
- Stop, Start and Restart for an app, in the app's header. Stop asks first and says what it does:
  every copy stops and the app stops answering, while its definition, secrets, volumes, webhook
  token and history stay. A stopped app shows as stopped (a ring mark) on the Apps page, the
  Apps page doesn't count it as trouble, and anything that would deploy it (the deploy form,
  Configure, the webhook, a promotion into it, a redeploy of a version) is refused with "The app
  is stopped: start it first." Its scheduled backups are skipped, not failed. Start runs exactly
  what ran before, with no new image lookup. Restart restarts the copies one at a time, waiting
  for each to be running (and healthy) before the next, so an app with two copies keeps
  answering (a request that reaches a copy in the second it restarts can still fail); restarts
  you ask for never count as "keeps restarting". Stop, Start and Restart are
  refused while a deploy or a volume backup of the app is running.
- A list of recent actions on the Running tab: restarts, stops, starts and commands, with how
  each ended and whether it came from the console or the API.
- API 0.18.0: `runCommand` (`POST /v1/apps/{id}/copies/{copyId}/run`, answered with
  `Cache-Control: no-store`), `stopApp`, `startApp`, `restartApp` (202, it goes on in the
  background) and `listAppActions`. `AppStatus.state` gains `stopped`, `AppRecord` and
  `AppSummary` gain `stoppedAt`. New codes `app_stopped`, `app_not_stopped`, `app_busy` and
  `copy_not_running` (all 409).

### Fixed
- "Keeps restarting" no longer stays on the Apps page after the app has settled. A copy's
  restarts add up for as long as it runs, so three restarts in the morning kept the warning up
  all day. Now a copy counts only while it has restarted within the last hour, as failed copies
  already did, and the warning clears by itself an hour after the last restart (a notification
  channel then gets "resolved").

### Upgrade
- Rerun the installer: Caravana's Nomad token gains `alloc-exec`, the permission "Run a command"
  needs. Until you do, the form says Nomad refused the command and to run the installer again;
  everything else works as before. Stop, Start and Restart need no new permission.

## 0.7.0 - 2026-10-18

### Added
- Create an app without deploying it: New app has a second button, "Create without deploying".
  Give it a name and the image your CI will push (it doesn't have to exist yet) and nothing is
  deployed, nothing fails and nothing reaches your notifications. The app's page says it is
  waiting for its first deploy and shows how to start it: Deploy now, a webhook token (the first
  call of the webhook deploys the app as it is stored), or the API call. So CI can be set up
  before its first build.
- A name is enough: create an app with only its name and let your automation fill in the rest.
  The app is listed as "not defined yet", can have a webhook token, and its page offers Define it
  in Configure (an image, a port, a domain and a health check, saved and deployed in one step),
  Deploy from Compose, and the API call with a body. Until it has a definition, Deploy now and
  the webhook answer that there is nothing to deploy and record nothing, because the webhook
  never chooses an image. Secret values can't be given when creating without deploying, only
  with a deploy; copying such an app to another environment copies its name.
- The Apps page counts apps that were never deployed as "waiting for a first deploy", not as
  something that needs you.
- API 0.17.0: `createApp` and `createEnvironmentApp` take `?deploy=false`: 201 with the app (its
  `revision` as `ETag`, its URL as `Location`) and no deployment, and the body may hold only an
  `id` (or `appName`) and a `name`. `AppRecord` and `AppSummary` gain `defined`. New code
  `app_not_defined` (409) on `deployApp` with an empty body, `redeployDeployment` and the
  webhook call.

## 0.6.0 - 2026-10-18

### Added
- Notifications: Caravana now tells you when something needs you and when a deploy ends, even
  when nobody has the console open. Settings › Notifications adds channels of four kinds: ntfy
  (a topic, with an optional access token), Slack and Discord (an incoming webhook URL), and a
  plain webhook that gets signed JSON. Each channel picks what it hears: problems, failed
  deploys, successful deploys. "Send a test" checks a channel, Pause and Resume stop and restart
  it, and each channel lists its last 20 deliveries.
- What is sent: a message when a problem on the Apps page's "needs you" list opens (failed or
  reverted deploys, out-of-memory kills, crash loops, unhealthy copies, failed backups and
  restores, no backup destination) and another when it has been gone for 5 minutes. A problem
  that flaps sends one "opened", not many. More than 10 new problems at once arrive as one
  summary. A deploy that ends sends its outcome, the version, how it was started (console,
  API or webhook) and the reason when it failed.
- Messages are queued, so a receiver that is down or slow never holds up deploys: a failed
  delivery is tried again after 30 seconds and after 2 minutes, then marked failed with its
  reason. Messages queued before a restart are still sent after it.
- Webhooks are signed: each message carries `Caravana-Signature: t=<unix seconds>,v1=<hex>`
  (HMAC-SHA256 of `<t>.<body>` with the channel's signing secret), plus `Caravana-Event` and
  `Caravana-Delivery`. The secret is shown once when the channel is added or the secret is
  replaced (the old one stops working at once). Receivers should refuse a `t` older than 5
  minutes. The message's fields are in `api/openapi.yaml`.
- Messages link to the console page about the problem or deploy when `CARAVANA_PUBLIC_URL` is
  set (the installer sets it from the console domain).
- Secrets of a channel (a Slack or Discord URL, an ntfy token, a webhook's signing secret) are
  write-only: kept in Nomad Variables, never shown again, never in a log, an error or a page.
- Settings: `CARAVANA_PUBLIC_URL` (`-public-url`) is the console's address for links;
  `CARAVANA_NOTIFY_RESOLVE_AFTER` (`-notify-resolve-after`, default 5m, at least 10s) is how
  long a problem must be gone before "resolved" is sent.
- API 0.15.0: `GET` and `POST /v1/notifications/channels`, `PATCH` and `DELETE`
  `/v1/notifications/channels/{id}`, `POST .../{id}/test`, `GET .../{id}/deliveries` and
  `POST .../{id}/secret`; a 409 `not_a_webhook`.
- Projects and environments: apps now live in a project and an environment, such as a project
  `shop` with `staging` and `production`, each with its own copy of every app: its own env,
  secrets, domains, memory, copies and backups. New project (and Add environment on the
  project's page) are in the console, and New app has a "Project and environment" choice. The
  Apps page groups apps by project and environment once you add the first one; until then it
  looks as it did. An app's page shows where it is, and lists the project's other environments.
- Copy to environment: "Copy to production" makes the same app in another environment without
  deploying it. The copy has the app's definition but no domains, and none of its secret values
  (they were never stored): its Configure page lists the secrets that need a value before the
  first deploy. Webhook tokens, backups and volume contents are not copied.
- Promote: "Promote to production" shows what would change (image and digest per service, the
  parts of the service's shape that are replaced, services added) and deploys the staging
  version to production by digest, so production runs exactly the image staging ran. The target
  keeps its own env, secrets, domains, memory, copies and backups. It refuses, with the reason,
  when staging's newest deployment isn't healthy, when its image is gone from the registry, or
  when production has a service staging doesn't (promoting would delete it). The history says
  "Promoted from staging" and links to the deployment it came from, and notifications name the
  project, the environment and the promotion.
- The app ID of an app outside Default › production is `<project>--<environment>--<name>`, for
  example `shop--staging--web`; names are lowercase labels and never contain `--`. The ID is
  still the Nomad job, router, secrets path and volume prefix, so a client can compute it and
  deploy with the same `deployApp` as before. The whole ID plus a service name must fit in 63
  characters (the console's New app also keeps names to 31).
- API 0.16.0: `listProjects`, `createProject`, `getProject`, `updateProject`, `deleteProject`,
  `createEnvironment`, `deleteEnvironment`, `listEnvironmentApps`, `createEnvironmentApp`,
  `getEnvironmentApp`, `previewPromotion`, `promoteApp` and `copyApp`. Apps, summaries, needs-you
  items, deployments and webhook messages gain `project`, `environment` and `appName`;
  `listApps` takes `?project=` and `?environment=`; a promotion's deployment has `promotedFrom`.
  New codes: `project_not_found`, `environment_not_found`, `project_exists`, `environment_exists`,
  `not_empty`, `protected`, `app_not_in_environment` and `promotion_removes_service`.

### Security
- An app created with `POST /v1/apps` and secret values in its body kept those values in
  Caravana's SQLite database, beside the names. Secret values now live only in Nomad Variables,
  whichever way an app is created, and the new version removes any such value from the database
  when it starts. Apps made in the console, by a deploy or from Compose were not affected. If you
  created apps with secrets through `POST /v1/apps`, consider changing those secrets, since older
  copies of the database (backups of `/var/lib/caravana`) may still hold them.

### Upgrade
- Rerun the installer so `CARAVANA_PUBLIC_URL` is set to your console domain; without it,
  messages still go out, just without links. The store gains its notification tables when the
  new version starts, and no new Nomad capability is needed.
- Nothing moves on upgrade: every app you have is in the project Default, environment
  `production`, with the ID it has now, so no job, secret, volume, backup, address or webhook
  URL changes and nothing is redeployed. The store gains its project tables when the new version
  starts. Default and its production environment can't be deleted (your existing apps live
  there); Default can be renamed for display. All environments share Nomad's `default`
  namespace: a namespace per environment would need Traefik restarted each time one is added,
  and gives nothing until there are teams.

## 0.5.0 - 2026-10-16

### Added
- Private registries: Settings › Registries keeps a user name and a password or token per
  registry (GitHub's `ghcr.io`, GitLab, Quay, Docker Hub, or your own). Deploys, redeploys,
  webhooks and rollbacks of images from that registry then work. "Test" checks the credentials
  against the registry and shows when they last worked. The password is write-only: it is never
  shown again, never in a log, a page, an export or a deployment record.
- Images from any registry host now deploy, including hosts with a port (`registry.example.com:5000`)
  and your own self-hosted ones. A host on `localhost` or another loopback address is reached over
  plain HTTP; every other host must serve its registry over HTTPS.
- Changing or removing a registry's credentials updates the apps that use them. Nothing restarts;
  the new credentials are used the next time Nomad starts a copy of the app (a deploy, or a copy
  that restarts).
- API 0.14.0: `GET /v1/registries`, `PUT` and `DELETE /v1/registries/{host}`,
  `POST /v1/registries/{host}/test`; a 422 `registry_auth_failed` when a registry turns the stored
  credentials down.

### Changed
- When an image is missing or private, the message now says "add credentials for <host> in
  Settings › Registries", instead of saying credentials aren't supported.
- A deploy that fails because the registry refused the stored credentials says so, with one action
  that opens Settings › Registries.

### Security
- To let Nomad pull a private image, the credentials reach that app's own container as the
  environment variables `CARAVANA_REGISTRY_USERNAME` and `CARAVANA_REGISTRY_PASSWORD`. Only
  apps whose image comes from a registry you added get them, and the job Nomad stores holds
  placeholders, not the password. Use a token that can only read images (for GitHub, a
  personal access token with `read:packages`), never your account password.

### Upgrade
- Nothing to do beyond rerunning the installer: the store gains its registries table when the new
  version starts, and no new Nomad capability is needed.

## 0.4.0 - 2026-10-16

### Added
- Volume backups: a service's backup can now use the engine `volume`, for apps that keep their
  data in files (SQLite, an embedded MariaDB, uploads) rather than in Postgres. On its schedule,
  or with "Back up now", the service stops, its volumes are archived to your backup destination,
  and it starts again. The stop is usually a few seconds, and the Backups tab shows how long the
  last one took.
- Restore a volume backup from the Backups tab. The service stops, its volumes get back exactly
  the backup's files (files added since are deleted), and it starts again. If anything fails
  along the way, the volumes are left as they were.
- The Backups tab opens with a Volumes section: each volume's mount, where it lives on the host,
  its size, and its last backup or "not backed up".
- API 0.13.0: `GET /v1/apps/{id}/volumes`; backups and restores say their `engine` and
  `stoppedSeconds`; a 409 `no_running_copy` when there is no running copy to back up or restore.

### Changed
- Every service with a volume gains a small task, `caravana-volumes`, that runs before the service
  starts (it measures the volumes, and does backups and restores). It reserves 32 MB while the
  service runs.
- Restarts Caravana asks for no longer count towards "keeps restarting" on the needs-you list.

### Upgrade
- Rerun the installer: Caravana's Nomad policy gains `alloc-lifecycle` and `read-fs`.
- Then deploy each app that has a volume once, so it gains the `caravana-volumes` task. Until
  then its volumes show "not measured yet" and can't be backed up with the `volume` engine.

## 0.3.0 - 2026-10-15

### Added
- An app deployed from a Compose file keeps the file, exactly as you wrote it (comments
  included), with the app and with every deployment. Secret values are never kept.
- Configure edits that file: change it and its domains, health checks, secrets and backup, then
  deploy (Preview is there for a look first). The definition below it is read-only, so the file
  is the one thing you edit.
- Apps made from Compose before this release ask for their file once on Configure. Paste it and
  deploy; from then on it is kept.
- Redeploying a past version brings back the file it was deployed from, and each history entry
  made from a file offers "Download Compose file".
- API 0.12.0: `GET /v1/apps/{id}/compose` (with the app's revision as `ETag`, so a client can
  edit and send it back with `If-Match`), `GET /v1/apps/{id}/deployments/{deploymentId}/compose`,
  and `composeKept` on apps and deployments.

### Changed
- Setting or removing a secret, the webhook and redeploys keep the file. Deploying a plain
  definition instead (`POST /v1/apps/{id}/deployments` with a body) drops it, and the deployment
  says so in its warnings.
- An app's top bar no longer has a Deploy button. Each tab's Deploy is its own form's button,
  so pressing it deploys what that page shows.

### Upgrade
- Rerun the installer. The store gains a column for the kept file (migration 0007) when the new
  version starts; nothing else to do.

## 0.2.0 - 2026-10-14

### Added
- Configure is an edit form: image, environment, port, domains, copies, health check, CPU and
  memory per service. Saving deploys, and is refused when the app changed since you opened the
  form.
- New app takes a pasted Compose file, with a preview before anything is created; Configure can
  deploy an existing app from a Compose file.
- The Running tab shows CPU and memory per copy, read from Nomad while the tab is open.
- The Apps home opens with a "needs you" list: failed or reverted deploys, out-of-memory kills,
  crash loops, unhealthy copies, failed backups and restores, and no backup destination.
- API 0.11.0: `getApp` sends the revision as `ETag`; deploys take `If-Match` (412
  `app_changed`) and Compose creates take `If-None-Match: *`; `listCopies?usage=true`;
  `GET /v1/attention`.

### Upgrade
- Rerun the installer: it turns on Nomad's allocation metrics, without which the Running tab
  has no usage to show.

## 0.1.1 - 2026-10-12

### Added
- Memory per service: a reservation (`memoryMB`, default 256) and a ceiling it may burst to
  (`memoryMaxMB`, default 1024 or the reservation if larger). From Compose, `mem_reservation`
  is the reservation and `mem_limit` the ceiling. API 0.10.0.

### Upgrade
- Rerun the installer: it turns on Nomad's memory oversubscription. Without it Nomad ignores the
  ceiling, and the deployment's warnings say so.

## 0.1.0 - 2026-10-11

The first release: a single-node PaaS on Nomad, installed with one command.

### Added
- One-command install on a fresh Ubuntu 24.04 VM: Docker, Nomad with ACLs, Traefik with Let's
  Encrypt, and Caravana under systemd. Rerunning the installer upgrades (and rolls back if the
  new version fails), `--uninstall` leaves your apps running.
- Deploy an image or a Compose file. Tags are pinned to digests, every deploy is health-checked
  and blue/green, and a failed one reverts on its own.
- Redeploy by webhook, with a per-app token.
- Secrets per service, write-only, kept in Nomad Variables.
- PostgreSQL backups on a schedule to S3-compatible storage, with restore.
- Redeploy any past version, and export any app as a plain Nomad jobspec.
- The web console (apps, deployments with live progress, configure, logs, backups) and the HTTP
  API (`api/openapi.yaml`), behind one admin login and API tokens.
