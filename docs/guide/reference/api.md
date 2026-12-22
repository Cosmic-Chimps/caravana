# The HTTP API

Everything the console does is also in the HTTP API, and the console is one of its clients. Scripts, CI
jobs, the [GitHub Action](../deploy/ci.md), [the remote CLI](../../cli.md), the .NET Aspire publisher and
[coding agents](../../mcp.md) use it too. This page is how to use it: authentication, errors, conditional deploys and following a
deployment. The complete description of every operation, request and answer is the OpenAPI file,
[api/openapi.yaml](../../../api/openapi.yaml).

The API's version is still 0.x. Clients must accept error codes they do not know.

## Base URL

The API is on the console's own address, under `/v1`:

```text
https://caravana.example.com/v1
```

On the host, it also answers on `http://127.0.0.1:7070/v1`. Request bodies are JSON, sent with
`Content-Type: application/json` (parameters such as `charset=UTF-8` are fine). Unknown fields in a body
are refused, not ignored. The API never answers with a redirect. Durations, such as a health check's
`interval`, are strings like `"10s"`.

Only three operations need no API token: `GET /v1/health`, the webhook `POST /v1/webhooks/{id}`
(which has its own token) and accepting an invitation. Two more groups are outside the token rules: the
calls a server's own agent makes (`/v1/join` and `/v1/node/…`) carry their own credentials, a join token
or a node token, and the two discovery documents under `/.well-known` (the cluster's OpenID
configuration and its signing keys) are public.

```bash
curl -s https://caravana.example.com/v1/health
```

```json
{"status":"ok","version":"0.x.y"}
```

## API tokens

Send a token in the `Authorization` header:

```bash
export CARAVANA_URL=https://caravana.example.com
export CARAVANA_TOKEN=cvat_…
curl -s -H "Authorization: Bearer $CARAVANA_TOKEN" "$CARAVANA_URL/v1/apps"
```

A token belongs to a person and acts with that person's rights, never more. A token is shown once, when
it is made, and Caravana keeps only a hash of it. Make one:

- in the console, in **Settings › API tokens**, with **New token**: a name, and optionally an expiry date;
- on the host, with `sudo caravana admin create-token --name ci` ([The caravana command](cli.md));
- with the API itself, `POST /v1/tokens`:

```bash
curl -s -X POST -H "Authorization: Bearer $CARAVANA_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"ci-github"}' "$CARAVANA_URL/v1/tokens"
```

The answer includes the token. Revoke one with `DELETE /v1/tokens/{tokenId}`, or **Revoke** in
**Settings › API tokens**.

A request without valid credentials gets `401` with code `unauthorized`, the same for every reason:
missing, malformed, wrong, expired or revoked. Removing a person ends their tokens at once.

A browser signed in to the console can use its session cookie instead of a token. Then every request
that changes something must come from the console's own pages, or it gets `403` `cross_origin`. Tokens
never get that error.

## Deploy tokens

A deploy token is an API token that can only deploy, for CI. It is limited to one project, and optionally
to one environment and to one app name. Make it in **Settings › API tokens** by choosing **Deploy only**
([Sign-in and tokens](../host/sign-in.md#deploy-tokens) shows the form), on the project's **Project settings** page
with **Create a deploy token for this project**, on the app's **Configure › Integrations** page with
**Create a deploy token for this app**, or by sending a `scope` to `POST /v1/tokens`:

```bash
curl -s -X POST -H "Authorization: Bearer $CARAVANA_TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"shop-ci","scope":{"project":"shop"}}' "$CARAVANA_URL/v1/tokens"
```

That token can deploy every app of project `shop`, also apps made later. The `scope` has three parts:

| Field | Meaning |
| --- | --- |
| `project` | Required. The project must exist. |
| `environment` | Optional. One environment of the project, never a preview. Without it: every environment, previews included. |
| `app` | Optional. One app's name, which need not exist yet. Without it: every app of the project. |

So `{"project":"shop","app":"web"}` is the app named `web` in any environment of `shop`, and
`{"project":"shop","environment":"staging"}` is every app of `shop` in `staging`. A bad part is
`400` `invalid_field` naming `scope.project`, `scope.environment` or `scope.app`. You need the deploy level
or more on the environment, or on some environment of the project when the scope names none (`403`
`not_allowed`). `GET /v1/tokens` and `GET /v1/me` return the scope.

For the apps in its scope, a deploy token can read the app, its Compose file and its deployments, create
the app, deploy it from a body, a Compose file or a static site's files, deploy a newer image Caravana found,
preview and make a promotion into an environment in its scope, and refresh its secrets. It can list apps
with `GET /v1/apps?project=shop` (and `&environment=staging`), and gets only the apps in its scope. A token
with no environment can also create and delete the preview environments (`pr-<n>`) of its project, and
delete an app in its scope inside one. Everything else, and everything outside its scope, is refused before
any work with `403` `token_scope`, and the message says what the token can do.
[Deploy from CI](../deploy/ci.md#deploy-tokens) has the rules of a token for one environment, among them the
secret references it may use, and shows a token in a workflow. [Previews](../../previews.md) covers the
preview environments.

## Errors

Every error is JSON with the same shape and the matching HTTP status, including `404` for an unknown
path and `405` for a wrong method:

```json
{"error": {"code": "invalid_field", "message": "must be at least 10 MB, got 5", "field": "services[0].resources.memoryMB"}}
```

`code` is stable and meant for programs. `message` is for people and is not meant to be parsed.
`field` names the one request field at fault, as a path such as `services[0].domains[1].port`, and is
absent when no single field is.

| Status | Codes you will see most | Meaning |
| --- | --- | --- |
| 400 | `bad_request`, `invalid_field`, `unknown_field` | The request is invalid. Nothing was saved. Deploy bodies get 400 for a bad field. |
| 401 | `unauthorized` | No valid token or session. |
| 403 | `cross_origin`, `not_allowed`, `token_scope` | A cookie request from another site; a role that does not allow this (the message names the role and the one needed); a deploy token used outside its scope. |
| 404 | `not_found`, `project_not_found`, `environment_not_found` | No such thing, or one you may not see. |
| 409 | `app_exists`, `job_conflict`, `app_stopped`, `app_busy`, `domain_taken` | The current state does not allow it. |
| 412 | `app_changed` | `If-Match` was sent and the app changed since you read it. |
| 413, 415 | `body_too_large`, `unsupported_media_type` | The body is too big, or not JSON. |
| 422 | `image_not_found`, `registry_auth_failed`, `invalid_field` | The deploy could not start: the image does not exist or the registry refused the credentials. Settings and query parameters, and the `Caravana-Origin-*` headers, get `invalid_field` with 422 instead of 400. |
| 502 | `registry_unavailable`, `nomad_unavailable`, `nomad_rejected` | A registry or Nomad could not be used. |
| 503 | `stopping` | Caravana is stopping for a restart or an update. `runCommand` answers it, with a `Retry-After` header only when the command was not run: see [When Caravana stops during a command](../operate/commands.md#when-caravana-stops-during-a-command). Deleting an app and closing a preview answer it too: see [Delete an app or close a preview](#delete-an-app-or-close-a-preview). |

A read (`GET`) that asks Nomad waits at most 10 seconds for it, in total, however many things it reads. When Nomad is
reached but doesn't answer in that time, the read answers 502 `nomad_unavailable` with a message that says "didn't
answer in time"; a Nomad that can't be reached at all gives the same status and code with other words. A read changes
nothing, so a client can retry such a 502 after a short wait. Reads that stay open on purpose (following logs, a file
or log download, the terminal) are not cut.

A write that asks Nomad answers within the same 10 seconds, with the same 502. Unlike a read, a write answered "didn't
answer in time" may have been applied in part, and so may one whose connection to Nomad broke after the call was sent
(its message says Nomad "is unreachable", then the connection's own error, not a dial's): read the resource to see
where it stands, or call again; calling again finishes it. After a restore, list the restores first (`listBackups`):
the restore may have started. Writes that keep credentials or settings in Nomad's variables answer within the 10
seconds too:
registries, secret providers, notification channels, certificates and the certificate issuer, DNS zones, backup
destinations and a project's settings, Team-only and preview passwords, Git access, and pinning a backup. When such a
write stored its change but couldn't finish what follows it, such as pointing backup jobs at a new destination or
giving deployed apps new registry credentials, its 502 message begins "saved, but": the change is kept, and calling
again finishes the rest. A deploy, a stop, a start, a schedule's run, a command run in a copy, a delete, deleting a
volume, a restore, and a backup of a volume, a SQLite file or an OpenSearch index go on a time limit of their own. Only
a backup destination's test and a restore that looks for its backup wait longer, because they run a job on a server
and wait for it: they answer in up to about two and a half minutes.

A server's labels are stored first: a Nomad that doesn't answer or can't be reached is no failure, and the answer is
200 with `labelsApplied: false` while Caravana applies them later. `createBackup` and `restoreBackup` answer 409
`app_busy` when a deploy or another run still held the app after 10 seconds (for a volume, a SQLite file or an
OpenSearch index). `restoreBackup` answers 502 `backup_destination_unreachable` when a place the backup may be in
couldn't be reached and nothing was restored. `undrainServer` answers 409 `server_moving` when the move it cancelled
hadn't ended after 10 seconds: call again.

Most codes are listed in the description of the `Error` schema in the OpenAPI file; each operation's
description names the ones it adds.

An error raised after a deployment record exists also carries a `Location` header that points at the
record.

## List apps

```bash
curl -s -H "Authorization: Bearer $CARAVANA_TOKEN" "$CARAVANA_URL/v1/apps" |
  jq '.apps[] | {id: .app.id, state: .status.state}'
```

```json
{"id": "shop--production--web", "state": "healthy"}
```

An app's ID says where it is. The bare name is an app in project `default`, environment `production`;
anywhere else it is `<project>--<environment>--<name>`, so `shop--staging--web` is `web` in environment
`staging` of project `shop`. A client computes the ID from the three names. `state` is one of
`rolling_out`, `healthy`, `degraded`, `not_running`, `unknown` and `stopped`.

## Deploy an image

`POST /v1/apps/{id}/deployments` saves an app and deploys it, or, with an empty body, deploys the stored
app again. The simplest change is a new image: read the app, replace the image, send it back. Sending
the revision you read as `If-Match` makes the deploy safe against someone else changing the app in
between.

```bash
id=shop--staging--web
auth="Authorization: Bearer $CARAVANA_TOKEN"

# 1. Read the app. Its revision is in the body and in the ETag header.
curl -s -H "$auth" "$CARAVANA_URL/v1/apps/$id" > app.json
revision=$(jq -r .revision app.json)

# 2. Put the new image in the app and deploy it, only if the app is still as read.
jq '.app | .services[0].image = "ghcr.io/acme/web:1.5"' app.json > body.json
curl -s -D headers.txt -X POST \
  -H "$auth" -H "Content-Type: application/json" \
  -H "If-Match: \"$revision\"" \
  --data @body.json "$CARAVANA_URL/v1/apps/$id/deployments"
```

The revision is a short name for the exact stored app. `getApp` sends it as the `ETag` header, in quotes,
and `If-Match` takes it back in quotes: send `"0123456789abcdef"`, not `0123456789abcdef`. If the app was
saved with a change since you read it, the answer is `412` with code `app_changed`, nothing is saved or
deployed, and the message names the current revision: read the app again and decide. A deploy without a
body ignores `If-Match`, since it changes no definition. `deployCompose` takes `If-Match` too, and so does the upload of a [static site](../deploy/static-sites.md#from-the-command-line-and-ci), `PUT /v1/apps/{id}/site`, which takes the file as the body.

## Follow a deployment

A deploy answers `202` as soon as Nomad has accepted the job, or, when Nomad answers late, while Caravana checks
whether it did. The rollout continues in the background.
The answer is the deployment, usually in status `pending` or `running`, and the `Location` header is its address:

```text
HTTP/2 202
location: /v1/apps/shop--staging--web/deployments/k3v7q2x9m4n8p6r5t1w3y7z2ab
```

Read that address until the `status` is final: `healthy`, `failed`, `reverted` (it failed and Nomad put the
previous version back) or `superseded` (a newer deploy of the same app replaced it).

```bash
location=$(awk 'tolower($1) == "location:" {print $2}' headers.txt | tr -d '\r')
while :; do
  status=$(curl -s -H "$auth" "$CARAVANA_URL$location" | jq -r .status)
  echo "$status"
  case "$status" in healthy | failed | reverted | superseded) break ;; esac
  sleep 5
done
```

The deployment also has `digests` (each service's image as deployed, pinned by digest), `warnings`, `error`,
`progress` while it is rolling out, and `replacedServices` once Nomad has accepted it: the services whose copies it
replaced, `[]` when it changed nothing.

`error`: Why it failed, reverted or was superseded. A pending deployment whose register Nomad didn't answer in time
holds that error while Caravana checks whether Nomad took the job, until 2 minutes after its register ran out of time,
or later while Nomad answers nothing; it is cleared once the deployment runs, and stays as the reason if Nomad still
has no such version then. Absent otherwise.

When two deploys of one app overlap, the one requested last wins and the others end `superseded`, except a deploy that
changes nothing compared with the one rolling out: it joins that rollout and ends with its result.

`GET /v1/apps/{id}/deployments` lists an app's deployments, newest first.
`POST /v1/apps/{id}/deployments/{deploymentId}/redeploy` deploys a past healthy version again, with its image
digests, and `GET /v1/apps/{id}/jobspec` exports the app as a plain Nomad job. A deploy of an app with
a service built from Git builds first, and answers `202` with the build queued.

## Where a deploy came from

A deploy can say where it came from, so the history shows it. `deployApp`, `deployCompose`,
`promoteApp` and the webhook accept these optional headers:

| Header | Meaning |
| --- | --- |
| `Caravana-Origin-Commit` | The commit, 7 to 64 hexadecimal digits. |
| `Caravana-Origin-Ref` | The branch or tag, such as `refs/heads/main`. |
| `Caravana-Origin-Actor` | Who pushed it. |
| `Caravana-Origin-Run` | The CI run's `https://` address. The console links it. |
| `Caravana-Origin-Repository` | The repository as `owner/name`. |

```bash
curl -s -X POST -H "$auth" \
  -H "Caravana-Origin-Commit: abc1234def5678" \
  -H "Caravana-Origin-Ref: refs/heads/main" \
  -H "Caravana-Origin-Run: https://github.com/acme/shop/actions/runs/212" \
  "$CARAVANA_URL/v1/apps/$id/deployments"
```

A header that breaks its rule, or is sent twice, is `422` `invalid_field` with `field` naming the header,
and nothing is deployed. The deployment's `origin` has the values, and the history shows "from CI". The
GitHub Action sets these headers for you.

## Webhooks

An app can have a webhook token, made on **Configure › Integrations**. `POST /v1/webhooks/{id}` with the token in the
`token` query parameter or as `Authorization: Bearer` redeploys the stored app when an image changed; otherwise
it answers `200` with `changed: false` and deploys nothing. A webhook
token and an API token never stand in for each other. A webhook-only listener can expose just this
route: see [Settings](settings.md).

## Delete an app or close a preview

`DELETE /v1/apps/{id}` answers `204` once the app is gone. The answer can take a while. The delete first waits up to
35 seconds for the app to be free, since a deploy, a volume backup, a restore or another action holds it while it
runs. Then its steps with Nomad and the secret store have 15 seconds, plus up to 35 seconds for the app's copies with
volumes to stop, and its clean-up 5 seconds more. Give a client about 100 seconds. Once the delete has the app, it no
longer follows the client: it goes on to the end if the client disconnects.

| Status | Code | What happened |
| --- | --- | --- |
| 409 | `app_busy` | A volume backup, a restore or another action of the app still held it after 35 seconds. Nothing was changed. Call again once it ends. |
| 502 | `nomad_unavailable`, `nomad_rejected`, `secret_store_unavailable` | Nomad couldn't be reached, refused a step or didn't answer in time (the message then says "didn't answer in time"), or the secrets couldn't be deleted. The app is kept, but part of it, such as its copies or its volumes, may already be gone. Call again to finish: what is already gone counts as done. |
| 503 | `stopping` | Caravana stopped before the delete had the app: at its first read, or while it waited for the app. Nothing was changed. The answer has `Retry-After: 30`. |

`DELETE /v1/projects/{project}/previews/{environment}` closes a [preview](../../previews.md): it deletes the preview's
apps one at a time, each as `DELETE /v1/apps/{id}` does, then the environment, so give a client about 100 seconds for
each app. When an app can't be deleted, the close stops there with that app's answer (`409 app_busy`, or a `502`):
the apps before it stay deleted, the environment stays, and the same call finishes the close. When Caravana stops
during a close, the answer is `503 stopping` with `Retry-After: 30`: not every app was deleted and the environment
stays. A stop during the delete of the last app lets the close finish, and the answer is `204`.

## The full description

[api/openapi.yaml](../../../api/openapi.yaml) describes every operation, with its parameters,
request and answer schemas and error codes, and is what the clients are generated from. When you make a token in
**Settings › API tokens**, the page shows a ready `curl` line for it.

## Next

- [Deploy from CI](../deploy/ci.md): a workflow that uses a deploy token
- [The remote CLI](../../cli.md): the API from a shell or any CI system, without `curl` and `jq`
- [MCP for coding agents](../../mcp.md)
- [How a deploy works, history and rollback](../deploy/rollback.md)
