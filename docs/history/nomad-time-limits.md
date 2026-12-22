# Actions answer within a limit when Nomad stalls

Tasks `7djc` (actions that read Nomad before they act), `7vjm` (writes of credentials and certificates) and `cd8x`
(servers, volumes, backups and restores), after `75bk`, which gave the reads of a page and of an API GET their limit.
API 0.93.4; no migration, module or setting.

- **Problem.** A post that reads Nomad before it acts (Remove server, Restart, a deploy's checks, a provider's test)
  waited for a stalled Nomad for as long as it took. The server's 30 s WriteTimeout then dropped the answer.
- **One clock.** The clock of 75bk now marks posts too: 10 s of Nomad time per request (`service.NomadReadLimit`), over
  its reads, its short writes and the page it is answered with. The route tables of `internal/ui` and `internal/api` mark
  every route that isn't a stream. The agents' routes and the webhook go through the API's own handler, so they have it too.
- **The writes still without it** are named in `postlimit.go` of both packages, each with the task that will limit it. A
  test walks both route tables and fails on a name that is no route any more.
- **Writes.** `limitWrite` is `limitRead` for a variable, a purge or a stop. A write that ran out may have been applied, so
  its words say "may" or name the action that finishes it (DESIGN.md).
- **Work with a budget of its own** (a deploy, Stop, Start, Run now, Delete, a volume backup) runs on `ownTime`: not
  cancelled, off the clock. A context's values survive `context.WithoutCancel`, so the clock has to be dropped by name.
  - `budgetAfter` takes what the request already waited off the 25 s budget.
  - `spendIfStalled` leaves the clock nothing after such work stalled, so the refusal page asks Nomad nothing more.
  - Putting a failed deploy's secrets back ends at most 3 s after the budget (10 s on top of it before).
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
  - Posts that wait for the Team-only lock wait up to 13 s for each one before them, and 3 s for a try in the background:
    the third in a row can pass 30 s.
  - An upload that replaces a certificate and can't tell whether the earlier one's variable is gone takes the new one
    back. The earlier one may then be listed and not served: uploading again settles it.
  - Caravana stopping while a put-back is still trying ends it, and the next start doesn't resume it. A new password, or
    the next change that writes the Team-only variable, puts the hash right; an uploaded certificate's variable without a
    row stays.
  - An Unpin, or a Pin that moves a label, that lands after its request stalled or was cancelled: the store has the old
    pins again and the backup job the new ones, until the action is repeated or the app is deployed.
