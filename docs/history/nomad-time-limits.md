# Actions answer within a limit when Nomad stalls

Tasks `7djc` (actions that read Nomad before they act), `7vjm` (writes of credentials and certificates) and `cd8x`
(servers, volumes, backups and restores), after `75bk`, which gave the reads of a page and of an API GET their limit.
API 0.93.5; no migration, module or setting.

- **Problem.** A post that reads Nomad before it acts (Remove server, Restart, a deploy's checks, a provider's test)
  waited for a stalled Nomad for as long as it took. The server's 30 s WriteTimeout then dropped the answer.
- **One clock.** The clock of 75bk now marks posts too: 10 s of Nomad time per request (`service.NomadReadLimit`), over
  its reads, its short writes and the page it is answered with. The route tables of `internal/ui` and `internal/api` mark
  every route that isn't a stream. The agents' routes and the webhook go through the API's own handler, so they have it too.
- **Writes.** `limitWrite` is `limitRead` for a variable, a purge or a stop. A write that ran out may have been applied, so
  its words say "may" or name the action that finishes it (DESIGN.md).
- **Work with a budget of its own** (a deploy, Stop, Start, Run now, Delete, deleting a volume, a restore, and a
  backup of a volume, a SQLite file or an OpenSearch index) runs on `ownTime`: not cancelled, off the clock. A context's
  values survive `context.WithoutCancel`, so the clock has to be dropped by name.
  - `budgetAfter` takes what the request already waited off the 25 s budget, and for the owner's backup or restore
    also the wait for the app's lock (at most 10 s, then 409 `app_busy`; the schedules wait as long as it takes).
  - `spendIfStalled` leaves the clock nothing after such work stalled, so the refusal page asks Nomad nothing more.
  - Putting a failed deploy's secrets back ends at most 3 s after the budget (10 s on top of it before).
- **Only a failed dial proves a write didn't get there.** A write whose connection broke after it left is marked
  `deploy.ErrMayHaveLanded` and is worded as a stall. This holds for the writes of the actions on a server or a volume,
  a backup and a restore.
- **Server labels** are saved first. Nomad not answering or not reached is no failure (the page's quiet note; the API's
  `labelsApplied: false`), and a save waits at most 2 s for a reconcile that holds `labelMu`.
- **Move work off** looks once at the node (3 s of its own) when the write that stops it taking work got no answer: the
  move goes on if it took. Accept work waits at most 10 s for a cancelled move to settle.
- **A leftover volume** Nomad may have deleted is "may already be gone", never "nothing was deleted". A second delete
  that no longer finds it settles the earlier record as done.
- **A database restore's record is saved just before its job is registered.** It stays when Nomad may have taken the
  register, and the watcher calls it failed only once Nomad has had no such job for the register window (2 minutes).
- **A check job** (destination Test, a restore that looks for its backup) is off the request's clock: 10 s to start it,
  10 s a look within 90 s in all, 10 s to read its output, 110 s at most. The handlers move their write deadline to
  130 s (Test) and 145 s (restore). The job is removed after the answer, then retried in the background.
- **A new team or preview password** that Nomad didn't answer for is looked at once, on 3 s of its own. A variable that
  holds it took it, so it is shown. Otherwise, or when the look gets no answer, the old row comes back.
- **A request cancelled while it waits** (the owner closed the page) may have written all the same (`mayHaveLanded`): what
  it undoes runs on `ownTime`, and the put-back and take-back below follow. It gets no look: nobody would see the password.
- **Put back in the background** (`keepTrying`: 10 s a try, 5 s apart, 2 minutes in all, one warning when it gives up,
  ended with Caravana): the Team-only variable, rebuilt from the table so that a newer password wins (3 s a try, since a
  try holds the Team-only lock); the variable of an uploaded certificate that wasn't saved; and the secret of a
  notification channel that wasn't saved.
- **After the change is stored** (backup jobs pointed at a destination, registry copies, a static site's variables), a
  pass takes a few round trips a service and ends at the first call Nomad doesn't answer. Only what differs is written,
  so saving again finishes. Its words begin "Saved, but" or "Removed, but".
- **Arithmetic.** At most 10 s for Nomad, 3 s for the look at a password, 15 s for the one outside thing a request may
  ask (a secret provider's test had 30 s; a DNS zone's save shares 15 s between its calls to the provider), and the rest
  of the 30 s for the store and the page. An agent gives up on its own request after 20 s.
- **Locks.** Nomad is asked before `serverMu` is taken, never while it is held: one stalled sync used to hold up every
  other server's and the owner's actions. A sync waits 2 s for the console address lock, then leaves the change to a later sync.
- **Words that were wrong.** A DNS zone's Test blamed Cloudflare when Nomad didn't give the zone's token, and stored that
  as the test's result. A deploy refused before it was recorded said its attempt was in the history. A built service's
  Git access that Nomad didn't give was called a refusal of the secret store. A Nomad that answered with an error was
  called unreachable (`service.NomadNotReached` and `NomadCause` tell them apart).
- **A cut write may land later.** The console's route write forgets what was written before when it fails, so the next
  pass writes again, also when the change failed meanwhile and the route should say what it said at first.
- **Run a command** reads the app's copies before it sends anything: `service.ErrNothingRan` marks that failure, so only
  it says the command wasn't run. An error of the exec itself proves nothing.
- **Lab (cd8x, 2026-12-22).** `TestConsoleLab` passed, and so did the `TestLab` steps `backup-restore`,
  `volume-backup-restore`, `sqlite-backup-restore`, `backup-copies`, `mysql-backup-restore`, `mongodb-backup-restore`,
  `opensearch-snapshot`, `self-backup`, `placement` and `space`.
- **Rare windows left:**
  - A console address start whose Nomad reads take nearly 10 s and whose DNS provider is slow as well can pass 30 s: the
    provider's calls there have only their own limits.
  - The budget of a deploy starts once it holds the app's lock, so one that waited behind another deploy can answer late.
    The API's deploy routes have 60 s for that, the console's 30 s.
  - A server that joins at the moment it is removed is looked up in Nomad under `serverMu`.
  - Start of an app whose job Nomad purged deploys it again, with a full budget after what Start already used.
  - The DNS provider calls of a deploy, made before it is recorded, share no limit: each has 10 s of its own.
  - Putting a failed deploy's secrets back is skipped when the work before it ran more than 3 s past the budget. The kept
    copy stays and the app's next deploy takes it over.
  - An app that stops building waits at most 3 s for its build cache to be deleted, since that time comes off the deploy
    that follows. A build that takes longer to stop keeps the cache, with a warning, until the app is deleted.
  - A password write that lands after the look, or after the background gave up or had already written the old one, leaves
    Traefik with a password nobody saw. A new password puts it right.
  - A move's write that lands after the look found the node still taking work leaves the server not taking new work,
    with no move: accept work again.
  - A check job's register that lands after the job's removal leaves a job waiting for its deleted variable. It holds
    no secret, and nothing removes it.
  - A restore's register whose connection broke after Nomad took it is indistinguishable from one Nomad never got: the
    record stays running until the watcher settles it.
  - A database backup whose start got no answer leaves no record at once. If it did start, the pass over the backup jobs
    records it later, without the person who asked.
  - Moves queue behind `moveMu`: one that waits for another's stalled reads can pass 30 s.
  - Two restores of one database that start at the same moment both run, and the second takes the first one's job
    away. A restore asks whether another runs again just before its start, after the look for its backup.
  - Posts that wait for the Team-only lock wait up to 13 s for each one before them, and 3 s for a try in the background:
    the third in a row can pass 30 s.
  - An upload that replaces a certificate and can't tell whether the earlier one's variable is gone takes the new one
    back. The earlier one may then be listed and not served: uploading again settles it.
  - Caravana stopping while a put-back is still trying ends it, and the next start doesn't resume it. A new password, or
    the next change that writes the Team-only variable, puts the hash right; an uploaded certificate's variable without a
    row stays.
  - An Unpin, or a Pin that moves a label, that lands after its request stalled or was cancelled: the store has the old
    pins again and the backup job the new ones, until the action is repeated or the app is deployed.
