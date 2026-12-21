# 003 Deploy flow (branch `003-deploy-flow`)

Feature 003
is implemented on branch `003-deploy-flow` (stacked on 002): `POST /v1/apps/{id}/deployments`
saves and deploys an app (empty body: redeploy the stored one), plus reads for the app and its
deployments. `internal/registry` pins tags to digests (Docker Hub and GHCR, anonymous),
`internal/deploy` registers the job and follows the Nomad rollout, `internal/service` holds the
flow (per-app ordering, newest deploy wins, resume after restart). Test fakes: `registrytest`
and `deploytest`. Deploys are blue/green (canaries hidden from Traefik until promoted).

## A register Nomad answered after the budget (tsc2, 2026-12-17)

**Found.** A deploy runs on `WithTimeout(WithoutCancel(ctx), s.budget)` (25 s). When `register job` runs past it, the Nomad
client drops the connection, but Nomad doesn't cancel the RPC behind it, so it may still store the job. The deploy then
recorded failed with no version ("Nomad didn't answer in time", p235), put the old secret values back under copies that
read the new ones, forgot the Team-only passwords it made, and left the rollout unwatched.
`TestDeployRegisterStalledAfterNomadTookTheJob` shows it with the fake Nomad (`HoldJobRegisters` that applies the
register at once and answers only when the caller gives up).

**Fix.** `deploy.Register` returns an error that `deploy.RegisterUnanswered` recognises when the register call itself
ran out of its deadline (a deadline during an earlier call registered nothing, and a refusal is an answer). It keeps the
cut-short text and carries what the register sent (markers, counts, the translator's warnings). The service then makes
one look at the job's versions (`FindVersion`) on a context of its own, `registerLookTimeout` (3 s): the budget and
the look end before the server's 30 s write timeout.

- Found: the deploy is a started one. The record is running at that version with the sent markers. `RegisteredAt` is
  when the look found it, so Queued shows the wait. The steps after register that talk to Nomad or DNS (counts, Team-only
  and DNS pruning, backup jobs, restore labels) run in the background under the app's lock, unless a newer deploy took
  over, then the rollout is followed (`watchRegistered`, `deployunanswered.go`).
- Nomad answers that no version has it: failed with the register's words, secrets put back, as before.
- The look gets no answer: the pending record keeps the register's error (`store.NoteDeploymentError`), the request
  answers as a started deploy (API 202 + `Location`), and the background looks until Nomad answers, with no time limit,
  as resume does. Found: as above, and the running write clears the error. Not found: failed with the kept error
  (`finish`, so the owner is told and the secrets settle). After a restart, resume fails such a pending record with
  its kept error rather than "Caravana stopped before registering this deployment".

The console follows the designer's rulings T1 to T11, which are in the task file: a started deploy says nothing new. A
pending entry whose error is a cut-short register shows one progress line instead of the raw error: "Nomad hasn't
answered yet. Caravana keeps checking whether it took this deploy."

**A 2-minute window (63x3, 2026-12-20).** One answer from Nomad was taken as the truth: Nomad serves versions from its
state store while a stalled register may still wait to commit, so it could answer "no such version" and apply the
register later, leaving the job running under a failed record with the old secrets. Now a cut-short register is
looked for until 2 minutes after the register ran out of time (`registerWindow`, `awaitRegistered`): a "no such version"
inside the window keeps the record pending with the register's error, as an unanswered look did, and the request
answers as a started deploy. The record must stay pending because `store.allowedNext` has no failed → running. Only a
"no" at or after the window's end fails it (`finish`: notified, secrets put back); a Nomad that answers nothing keeps
being asked after the window, and its first answer decides.
The window counts from the cut-short register, not from the record's creation: a deploy from Git is created when its
build is queued and any deploy may wait for the app's lock, so its register can come minutes later (the review's
finding). Resume reads that moment from the pending record's `updated_at`, which `NoteDeploymentError` wrote with the
error. The console's line became the designer's W1: "Nomad didn't
answer in time. Caravana keeps checking whether it took this deploy." Rulings W1 to W11 are in the 63x3 task file.

**A shown password stays (g3k2, 2026-12-21).** 63x3 answers a cut-short register as a started deploy, so the page
shows the new Team-only password; a deploy that then failed after the window forgot it (`forgetIfLatest`), so the
password the owner had noted stopped working and the next deploy showed another. The maintainer ruled that a password
once shown stays, like any other Team-only password, until the owner turns Team only off or makes a new one. A failed
cut-short deploy now keeps its passwords on the running path as on resume, which never forgot them;
`forgetIfLatest` and `forgetShownPasswords` went. The next deploy finds the host's row and shows nothing new. The
guide's Team only bullet says that a shown password stays; the failed deploy's entry says only W6's words, as the
serving job may lack the host's basic auth until the next deploy reaches Nomad (rulings P1 to P5 in the g3k2 task
file). A deploy that fails before its register (a DNS record, a site variable) or whose register Nomad refuses still
forgets what it made: the request's answer is an error, which shows no password. Rare window, kept: a cut-short
deploy whose caller answers with the record alone (a webhook, a rollback, a promotion, a secret or backup edit, a
build) keeps a password nobody saw, as a healthy one on those paths does; New password replaces it.

Two narrower gaps (review nice findings, kept as they are): a deploy that changes nothing, or only removes a
service, sends no group with its own marker, so the look can't find it and a late answer still reads "didn't
start". And the background skips the steps after register when a newer deploy was asked for since; if that one
fails before Nomad has its job, the backup jobs and counts wait for the next deploy that reaches Nomad.
