# Stop, start, restart, Run a command, Terminal, Files

This page covers what you can do to a running app without deploying it: stop it, start it again, restart its
copies, run one command in a copy, open a shell in a copy, or browse its files. Everything here is on the app's own page.

## The header buttons

The header of an app has **Restart**, **Stop…** and **Deploy**. On a stopped app, **Restart** and **Stop…**
are replaced by **Start**. Each action goes in the app's **Recent actions** list, and the page shows a one-line
notice when you come back to it, such as "Restarting: its copies restart one at a time, so the app keeps
answering. Recent actions shows how it goes."

### Restart

**Restart** restarts the copies of the version that is running, **one at a time**. It waits for each copy to be
running again, and to pass its health check when the service has one, before it touches the next; a copy
that does not come back within two minutes ends the restart as failed, naming that copy, and the copies already
restarted stay restarted. The button answers at once and the restart goes on in the background. It does not
change the image, the settings or the version: use it to clear a stuck process. A service with a single copy is unavailable while that
copy restarts.

A restart is not a deploy, so new values of variables or secrets do not arrive with it: those need a deploy (see
[Variables and secrets](../configure/variables.md)). Restarts you ask for are not counted as a crash loop.

### Stop

**Stop…** opens a confirmation page ("Stop web?") rather than stopping at once. It says: "Every copy stops (2
copies now) and the app stops answering. Deploys, the webhook and scheduled backups wait until you start it."
and "Nothing is deleted: its definition, secrets, volumes, webhook token and history stay. Start runs it again
exactly as it was, without looking up its images again." Press **Stop web** to confirm.

While an app is stopped:

- Every copy is stopped and the app's domains show "app stopped".
- Every way of deploying it is refused: **Deploy**, a redeploy of an older version, a promotion into it, and the
  webhook. So are **Back up now** and **Restore**. The forms say "The app is stopped: start it first." and the
  API answers `409 app_stopped`.
- Its scheduled backups do not run. Its schedules do not start new runs, and a run in progress is stopped
  with the app.
- It is not on the needs-you list, and it shows as **stopped** in lists, not as trouble.

### Start

**Start** runs the stopped app again with the same job and the same image digests it had: nothing is looked up
again, so a tag that has moved since is not picked up. A notice says "Started. It runs the same images and
settings as before it stopped." To deploy something new, start it first, then deploy.

Stop, Start and Restart each take the app's deploy lock. If a deploy, a volume backup or another action of the app is
running, they are refused ("A deploy, a volume backup or another action of this app is running. Wait for it
to finish, then try again.") and do not wait. They also need something to act on: an app that was never
deployed has nothing to stop or restart.

When Nomad fails a **Stop** or a **Start**, the attempt is in **Recent actions** and the page says what Nomad did:
"Nomad didn't answer in time, so the app may not have changed. The attempt is in Recent actions." when Nomad didn't
answer within Caravana's time limit, and "Nomad couldn't be reached or refused it, so the app may not have changed.
The attempt is in Recent actions." when Caravana couldn't connect to Nomad or Nomad answered with an error.
**Restart** first reads the app's copies from Nomad. When that read fails, nothing is recorded in **Recent actions**
and the page says "Nomad didn't answer in time, so the app wasn't restarted. Try again in a moment." when Nomad didn't
answer in time, "Nomad couldn't be reached, so the app wasn't restarted. Try again in a moment." when Caravana couldn't
connect to Nomad, and "Nomad answered with an error, so the app wasn't restarted: " followed by Nomad's answer when
Nomad answered with an error (see [When an action says it](../host/troubleshooting.md#when-an-action-says-it)).

## Run a command

On the **Running** tab, below the copies, **Run a command** has a form for each running copy, labelled "Copy
1a2b3c4d of web". Type a command and press **Run**. The result appears on the page you get back.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/run-command-dark.png">
  <img alt="The Run a command section of the Running tab: a form for each copy, and the result of a command with its exit code and the output of stdout and stderr." src="../../images/run-command-light.png" width="760">
</picture>

- **How the line is read.** It is split into words the way a shell reads them: spaces separate words;
  `'single quotes'` keep everything inside literally; `"double quotes"` keep everything except `\"` and `\\`;
  outside quotes a backslash makes the next character an ordinary one. There is **no shell**: pipes,
  redirects, variables like `$HOME`, and globs like `*.log` are not understood and reach the program as plain
  text. When you need them, ask for a shell yourself: `sh -c 'ls /data | wc -l'`.
- **Where it runs.** In the running copy you chose, inside the service's container. The program has to exist in
  the image: an image with no `ls` cannot run `ls`. A program the image does not have finishes with exit code
  127, and its output says the program was not found.
- **Limits.** A command may run for 60 seconds. One that is still running then is stopped by Caravana (see
  [When a command runs past its limit](#when-a-command-runs-past-its-limit)). A command is 1 to 64 words of at
  most 4 KiB each. The output of each of stdout and stderr is cut at 64 KiB ("The output was cut: only the first
  part is shown.").
- **The result.** The page shows the command, the copy and how it ended: **finished** with "It finished with
  exit code 0." or another exit code, **failed** with "It didn't finish in time, so it was stopped. What it
  printed until then is below.", **not started** with "It couldn't be started. This is what Nomad said:" and
  Nomad's reason, for a command Nomad refuses to run in an image with no shell, **not started** with "It never
  ran: …" for a command Nomad never delivered to its copy, or **unknown** when Caravana can't tell how it ended
  (see [When Nomad answers before the command starts](#when-nomad-answers-before-the-command-starts)). Below
  that are the **Output (stdout)** and **Errors (stderr)**.
- **The output is shown once and never kept.** It is in that one answer and nowhere else: not in the history,
  not in a log line, not in a notice, not in the address. Reload the page and it is gone. The page says "This
  output is shown once; it isn't kept."

There is no way to give a command input, and no terminal. For those, use the Terminal.

### When a command runs past its limit

Nomad does not stop a command when its time runs out: left alone, it would go on running in the copy. So
Caravana stops it. When the image has `sh`, Caravana starts your command through a short script, which also
notes which processes are the command's. At 60 seconds Caravana sends the TERM signal to the command and to
every process it started, waits 5 seconds, sends KILL to those that are still there, and then checks that none
is left. The copy itself keeps running. The result reaches you a few seconds after the limit; the stop is given
45 seconds at most.

The result is **failed**, and it says "stopped" only when that check found nothing left:

- "It didn't finish in time, so it was stopped. What it printed until then is below." No process of the command
  is left in the copy.
- "It didn't finish in time and may still be running: Caravana couldn't confirm that it stopped. Check whether it
  ended before you run it again. What it printed until then is below." The check found a process left, or
  Caravana couldn't run the stop or the check. In an image with no shell (a "distroless" or `scratch` image)
  this is what you get every time: the command runs there without the script, so nothing says which processes
  are its own, and Caravana stops none.

A process that moves itself into a session of its own, as a daemon does when it detaches, is not stopped and not
looked for by the check. A command that starts one can be called stopped while that process runs on.

A command can also reach the limit without having started, because Nomad never delivered it to its copy. Caravana
then stops what was waiting to start it, and when nothing of it is left the result is **not started**, not one of
the two above: see [When Nomad answers before the command starts](#when-nomad-answers-before-the-command-starts).

When the result says the command may still be running, look for it before you run it again: open the
[Terminal](#terminal) and list the processes, if the image has `ps`. **Restart** ends whatever is left, because
it restarts the copies.

Over the API, `runCommand` answers `timedOut` and `stopped`: `stopped` is `true` only when the check found
nothing left. Its answer can take the limit and the stop together, so give a client about two minutes.

If you close the page, or your API client goes away, before the command ends, Caravana stops it the same way.
Nobody sees the result, so the app's [recent actions](#recent-actions) say it: "The request was closed before it
finished.", or "… and the command may still be running." when Caravana couldn't confirm the stop.

### When Caravana stops during a command

Caravana stops when its service is stopped or restarted, and when it is updated. A command that is running in a
copy then is stopped first, the way Caravana stops
[a command that runs past its limit](#when-a-command-runs-past-its-limit), and Caravana waits for that stop, 45
seconds at most, before it ends.

The page you were waiting for doesn't have the command's result. Once the console answers again, the app's
[recent actions](#recent-actions) say how the command ended: **stopped** with "Caravana stopped.", or **failed**
with "Caravana stopped, and the command may still be running." when Caravana couldn't confirm the stop. Read
that row before you run the command again. The command did run, so running it again without looking may run it
twice.

Over the API, `runCommand` answers `503` with the code `stopping`, and `message` says which of two things
happened:

- "Caravana stopped while the command ran. Recent actions say how it ended." The command ran and was cut short.
  The answer has no `Retry-After` header, because asking again could run the command twice: read
  `listAppActions` first.
- "Caravana is stopping, so nothing was run. Try again once it's back." The command came too late and was never
  started, so it leaves no action. The answer has `Retry-After: 30`, and asking again is safe.

### When Nomad answers before the command starts

Now and then Nomad answers a command "exit code 0, no output" before the command has started, and the command
then runs on. Nomad can also end the call with an error of its own, and the command may have started all the
same. Caravana never takes either answer for the end of your command, it does not take the error for a command
that couldn't start, and it never runs your command a second time. When the image has `sh`, it starts the
command through a short script that notes the start and the exit code in a file in the copy, and it reads the
real exit code from that file. Your command still runs as you typed it, and its output is its own. You see one
of these instead of the usual result. Except for a command that never ran, the sentence says "Nomad answered
before the command started" for both kinds of answer:

- **finished**, with "It finished with exit code 3. What it printed was lost: Nomad answered before the command
  started." The exit code is the command's own. The output is gone, so the page has no **Output (stdout)** and no
  **Errors (stderr)**.
- **not started**, with "It never ran: Nomad didn't deliver it to its copy within 15 s, and Caravana made sure it
  won't start later. You can run it again." Caravana waits about 15 seconds for the command to start, and less
  when the 60 second limit comes first. Then it stops the script, which is still waiting for Nomad and has not
  started the command, and checks that nothing of it is left and that the file has no start. The command never
  ran and can't start later, so you can run it again without looking first. It printed nothing, so the page has
  no **Output (stdout)** and no **Errors (stderr)**. A command that waited this way until the 60 second limit
  says the same with the time it waited, and never "It didn't finish in time".
- **unknown**, with "Its result couldn't be confirmed: Nomad answered before the command started, and it hadn't
  started 15 s later, so it may not have run yet or may still start. Check whether it ran before you run it
  again." This is what you see when Caravana can't stop the script, or can't confirm that nothing of it is
  left. It does not run the command again, because a late start would then run it twice.
- **failed**, with "It didn't finish in time, so it was stopped. What it printed was lost: Nomad answered before
  the command started." The command was still going at the 60 second limit, and Caravana stopped it as it stops
  [a command that runs past its limit](#when-a-command-runs-past-its-limit).
- **failed**, with "It didn't finish in time and may still be running: Caravana couldn't confirm that it stopped.
  What it printed was lost: Nomad answered before the command started. Check whether it ended before you run it
  again." The same command, when the check couldn't show that nothing of it is left.

An image with no shell (a "distroless" or `scratch` image) can't run the script, so Caravana runs the command
there as it is. A command that exits with code 0 and prints nothing is then counted as **finished**, with a
note: "It finished with exit code 0. Its result couldn't be confirmed: the image has no shell to check with."
Nothing can check such a command. If Nomad answered early and the command fails afterwards, you are not told.
A command that prints a line when it succeeds gives an answer Caravana can take as real, and so does any exit
code other than 0. Without the script there is also no file to read, so when Nomad refuses to run the command
there, the result is **not started**: "It couldn't be started. This is what Nomad said:", with Nomad's reason
below. Only where the command runs without the script is an error from Nomad taken for a command that didn't
start.

Over the API, `runCommand` says the same with `outputLost` and `unconfirmed`: `outputLost` comes with the
command's real `exitCode`, or with `timedOut`; `unconfirmed` is `not_started` for the **unknown** result, with
no `exitCode`, and `no_shell` for the note. `neverRan` is `true` for the command that never ran: it comes with
`stopped`, with no `exitCode` and no `unconfirmed`, and with `timedOut` when the limit passed first.
`failedToStart` is the **not started** result of a command Nomad refused, with Nomad's reason in `stderr`.

The file is `caravana-run-<time>-<id>.result` in the copy's `/alloc/data` folder, which [Files](#files) lists
under `alloc/data`. It holds the start and the exit code, never the command or its output. A later command
removes the files that are more than a day old.

## Terminal

Next to **Run**, each copy has a **Terminal** button: an interactive shell in that copy, in your browser.
It opens a page, "Terminal in Shop › production › web", for the service and copy.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-terminal-dark.png">
  <img alt="The Terminal page of a copy of web: a shell prompt in a terminal, with the Shell picker, New session and Close above it." src="../../images/app-terminal-light.png" width="760">
</picture>

- **Shell.** The **Shell** picker has **Automatic**, `bash` and `sh`. Automatic starts `bash` if the image has it and
  `sh` otherwise. An image with neither (a "distroless" image) answers "no shell found in this image".
  **New session** starts again; **Close** goes back to the Running tab.
- **It needs JavaScript.** Without it the page says "The terminal needs JavaScript. Run a command (on the
  Running tab) works without it."
- **Limits.** A session closes after 15 minutes without input, or after 60 minutes in all. At most five terminals
  are open at once on an installation; a sixth is refused. If your sign-in ends, or the API token that opened it
  is revoked, the session closes within about 30 seconds; when it was your sign-in, the page then goes to the
  sign-in page, which brings you back to the terminal.
- **Nothing is kept.** What you type and what is printed is never logged or stored. Caravana records only that a
  session happened, which shell, how long it lasted and how it ended.

## Files

Next to **Terminal**, each running copy has a **Files** link (a copy Nomad is stopping has none, as for Terminal): a page, "Files in Shop › production › web", that lists the folders Nomad keeps
for that copy, to read a file or download it. It is for finding a config file, a crash dump or an export
without opening a terminal. It reads only: you cannot edit or upload a file here.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-files-dark.png">
  <img alt="The Files page of a copy of the web app, open at the folder alloc/logs. The path above the list reads copy, alloc, logs. The list has four files, each with its size and time: .web.stdout.fifo, a pipe that is not opened, then names.stdout.0, web.stderr.0 (empty) and web.stdout.0 (4.2 KB), which have a Download button." src="../../images/app-files-light.png" width="760">
</picture>

- **What is there.** The folders of the copy's directory: `alloc`, which the copy's tasks share (`data`, `logs`
  and `tmp`: what an app writes to `/alloc/data`, and its output logs), and one folder for each task with its
  `local` and `tmp` files. In `local/caravana-files` you find the service's content files, named by their place in
  the service's list (`0`, `1`, …), not by the path the app sees them at. A file that holds a secret is in the
  task's `secrets` folder and is never shown. **The container's own files and its volumes are not here**: for those,
  open a Terminal.
- **Browsing.** Each folder is a link, with the path above the list. Folders come first, then files with their
  size and when they changed, each with **Download**. A file's name opens its own page, with **Download** there too.
- **Reading a file.** A text file up to 512 KB is shown on the page. A larger file says "It is larger than 512
  KB: download it to read it." and a file that is not text says "It isn't text: download it." **Download**
  gives the file as it is.
- **Secrets are never shown.** A task's `secrets` and `private` folders are not listed and cannot be opened or
  downloaded, whichever way the path is written. Links are listed but never followed, so a link an app made
  cannot lead into them either, and pipes, sockets and devices (such as the pipes Nomad's log collector keeps in
  `alloc/logs`) are never opened. Such rows say "link, not followed" or "pipe or socket, not opened" and have no
  **Download**.
- **What is recorded.** Viewing or downloading a file is an entry in the [audit log](../../audit-log.md),
  `read a file`, with the copy, the path and whether it was a view or a download, never the content. Listing a folder is
  not, and neither is opening the page of a file too large to show (nothing is read). A file up to 512 KB that isn't
  text is read to find that out, so its page is recorded as a view. The content is not logged, stored or put in a
  notice.
- **When it can't.** The page says why, with the copy's root to start again from: a stopped app (409, "The app is
  stopped: start it first."), a copy that ended or is disconnected (409, "That copy isn't running."), nothing at the
  path (404, "There is nothing at that path."), and a bad path, a secrets folder, a link or a pipe (422, "That path
  can't be shown."). Over the API these are `app_stopped`, `copy_not_running`, `file_not_found` and
  `invalid_field` on `path`. When Nomad can't give the files (502), the page says "Nomad can't be reached." and "The
  files come from Nomad, and it didn't answer. Try again in a moment.", or, when Nomad was reached but didn't answer
  within the page's 10 seconds (see [When a page says Nomad didn't answer in
  time](../host/troubleshooting.md#when-a-page-says-nomad-didnt-answer-in-time)), "Nomad didn't answer in time." and
  "The files come from Nomad. Try again in a moment.", or, when Caravana's Nomad policy lacks the permission to read
  them, "Nomad refused to read the copy's files." and "Caravana's policy needs the read-fs capability. Run the
  installer again to update it."
- **It needs no script.** Every folder and file is a plain link. Over the API the same two reads are
  `listCopyFiles` and `downloadCopyFile`.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-files-view-dark.png">
  <img alt="A text file opened on its own page: config.json in the folder web/local of the copy, 117 bytes, with a Download button, and its content, a small JSON object with the site name, currency and cache time, shown below." src="../../images/app-files-view-light.png" width="640">
</picture>

## Recent actions

Below the copies, **Recent actions** lists the last actions on the app: restarts, stops, starts, commands,
terminal sessions and scaling steps. Each row has what was done, how it ended, who did it ("from the console",
"through the API", "by you" or by a person's email, or "on a schedule"), and when. For a command it shows the
program, which is the first word, the copy, and the exit code or the reason it did not finish. A command stopped
at its limit is listed as **failed**, with `timed out after 1 minute` (a schedule's command has its own limit
there). One that Caravana couldn't confirm it stopped is **failed** with "Timed out after 1 minute and may still
be running." A command whose
result couldn't be confirmed is listed as **unknown**, with the reason below it, not as failed. A command that
never ran is listed as **not started**, with the cause below it: "Nomad didn't deliver the command to its copy
within 15 s." Over the API it is `failed`, with an `error` that begins `never ran:`. A command that
exited with code 0 without printing in an image with no shell is listed as **exit 0**, with the note "Its result
couldn't be confirmed: the image has no shell to check with." For a terminal session it shows the shell and how
long it lasted.

A command that Caravana ended before its limit is listed as **stopped**, with the cause below it: "The request was
closed before it finished." for a command of yours, and for a [schedule's](schedules.md) command in the running copy
"Its run was stopped.", "Its schedule was removed." or "The app was stopped." A command that was going when Caravana
itself stopped says "Caravana stopped." When Caravana couldn't confirm that the command stopped, the row is
**failed** and the cause goes on: "Its run was stopped, and the command may still be running." A command that was
going when Caravana ended without stopping (a crash, a power loss) is **failed** with "Caravana restarted during it,
and the command may still be running." Over the API all of these are `failed`, with the cause in `error`.

It never shows a command's arguments or output. A command like `psql -c "select …"` is listed as `psql`, with
its exit code. Do not rely on the history to know what was run; it only says that something was.

## Who may do what

Restart and Start need the **deploy** role on the app. Stop, Run a command, the Terminal and Files need **maintain**,
because they act inside a running app and a copy's files can hold any secret. A deploy token, which CI uses, can do none of
them. See [People and roles](../../people.md).

## Next

- [Logs](logs.md)
- [Monitoring and the needs-you list](monitoring.md)
- [How a deploy works, history, rollback](../deploy/rollback.md)
