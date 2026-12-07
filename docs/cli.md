# The remote CLI

The `caravana` binary has a few commands that call a Caravana installation over its HTTP API, from your
machine or from a CI job. They are for CI systems that have no GitHub Action (Bitbucket Pipelines, GitLab
CI, Jenkins) and for scripts that would otherwise use `curl` and `jq`. They need an address and an API
token, and nothing is installed on the host.

| Command | What it does |
| --- | --- |
| `caravana apps` | Lists the apps, with their state and last deployment. |
| `caravana app <id>` | Shows one app: its place, revision, services, images and domains. |
| `caravana deploy <id> --image …` | Deploys new images and keeps the rest of the stored app. |
| `caravana deploy <id> --compose …` | Deploys from a Compose file and an overlay. |
| `caravana deploy <id> --site …` | Deploys a static site from an HTML file, an archive or a folder. |
| `caravana redeploy <id>` | Deploys the app again, or a past version of it (a rollback). |
| `caravana wait <id> [deployment]` | Waits for a deployment to end. |
| `caravana logs <id>` | Prints an app's recent output, or follows it. |
| `caravana promote <id> --to <environment>` | Deploys an app's newest version into another environment. |
| `caravana status` | Lists what needs you. |

`caravana mcp` shares the same client, and the same two settings. See [MCP for coding agents](mcp.md).

## Get the binary

Every release has the `caravana` binary in a tarball per system. For a CI job on Linux, use the
`linux_amd64` or `linux_arm64` tarball (it also holds the host's installer files, which you can ignore).
For a Mac, use `darwin_arm64` (Apple silicon) or `darwin_amd64` (Intel):

```bash
v=X.Y.Z   # the newest release (see the release notes); the remote commands are in the releases after 0.23.3
base="https://github.com/Cosmic-Chimps/caravana/releases/download/v$v"
curl -fsSLO "$base/caravana_${v}_linux_amd64.tar.gz"
curl -fsSLO "$base/SHA256SUMS"
sha256sum -c --ignore-missing SHA256SUMS   # on a Mac: shasum -a 256 -c --ignore-missing SHA256SUMS
tar -xzf "caravana_${v}_linux_amd64.tar.gz"
sudo install "caravana_${v}_linux_amd64/caravana" /usr/local/bin/caravana
caravana version
```

Check the tarball against the release's `SHA256SUMS` before you run it, as above: the binary holds your token. An
older binary answers `caravana: unknown command "deploy"` and exits 2; `caravana version` says which one you have. On a Mac, a binary downloaded with
a browser is quarantined: clear it with `xattr -d com.apple.quarantine /usr/local/bin/caravana`.

## Settings

The settings are the environment variables of `caravana mcp`. There is no flag for the token, because a
process list would show it.

| Variable | What it is |
| --- | --- |
| `CARAVANA_URL` | The console's address, `https://caravana.example.com`. `http://` is accepted only for this machine (`localhost`, `127.0.0.1`, `::1`). |
| `CARAVANA_TOKEN` | An API token (Settings › API tokens). |
| `CARAVANA_TOKEN_FILE` | A file that holds the token, instead of `CARAVANA_TOKEN`. Set only one of the two. |

In CI, make the token a protected secret variable of the pipeline. For a deploying job, use a **deploy
token**: it can deploy the apps of one project, or only one environment or one app name of it, and nothing
else, so a leaked secret cannot reach your settings or your other projects. See
[Deploy tokens](guide/deploy/ci.md#deploy-tokens) for what each kind reaches and how to make one (Settings ›
API tokens › Deploy only, the project's Project settings › Deploy token, or the app's Configure › Integrations).

A deploy token is enough for `app`, `deploy`, `redeploy` (without `--version`), `wait` and `promote`, and for
`apps` with `--project` naming the token's project. `apps` without `--project`, `status`, `logs` and
`redeploy --version` need a full API token, and with a deploy token they answer `token_scope`.

## Output and exit codes

Without `--json`, a command prints a short text. With `--json` it prints the API's answer exactly as it came
(with `--wait` or `wait`: the last deployment read), so a script can read it with `jq`. Progress and
warnings go to standard error, so they never mix with the JSON. A command never prints the token.

| Exit code | Meaning |
| --- | --- |
| 0 | It worked. For `deploy --wait`, `redeploy --wait`, `promote --wait` and `wait`: the deployment is healthy. |
| 1 | The API refused, Caravana could not be reached, or the deployment did not become healthy (it failed, was reverted or superseded, or the timeout passed). |
| 2 | The command line, the settings or a value given are wrong (an unknown service, say): nothing was deployed. |

Every command takes `-h` for its own help. Flags may come before or after the app's ID.

## Commands

### `caravana apps`

```bash
caravana apps
caravana apps --project shop --environment staging
```

```text
APP                 STATE    COPIES  IMAGE               LAST DEPLOYMENT
web                 healthy  2/2     ghcr.io/acme/web:1  healthy 2026-11-27 10:05:00Z
shop--staging--web  healthy  1/1     ghcr.io/acme/web:2  healthy 2026-11-27 09:40:12Z
```

`--project` and `--environment` keep only the apps there. A deploy token must give `--project` with its own project,
and gets only the apps it reaches. The ID of an app is its name in project `default`,
environment `production`, and `project--environment--name` elsewhere.

### `caravana app`

```bash
caravana app shop--staging--web
```

Prints the place, the revision and, for each service, its image, copies and domains. `--json` gives the
whole record, which is what [`deploy`](#caravana-deploy) changes.

### `caravana deploy`

With `--image`, it deploys a new image and keeps everything else in the stored app (ports, domains, secrets,
memory):

```bash
caravana deploy web --image ghcr.io/acme/web:1.4.2
caravana deploy shop--staging--web --image web=ghcr.io/acme/web:sha-abc123 --image worker=ghcr.io/acme/worker:sha-abc123 --wait
```

It reads the app, replaces the images and deploys only if nobody changed the app in between (`If-Match` with
the revision it read, retried once if the app changed). `service=image` says which service the image is for;
with one service you can leave the name out. Several `--image` flags change several services in one deploy.
Tags are resolved to digests by Caravana, as for any deploy.

With `--compose`, it deploys from a Compose file, with an overlay for what Compose has no words for
(domains, health checks, secrets):

```bash
caravana deploy web --compose docker-compose.yaml --overlay overlay.json --wait
cat docker-compose.yaml | caravana deploy web --compose -
```

The overlay is a JSON file with the `services` object of the API's compose request:

```json
{ "web": { "domains": [{ "host": "web.example.com" }], "health": { "path": "/up" } } }
```

`--name` sets the app's display name. `--image`, `--compose` and `--site` cannot be used together.

`--wait` waits for the deployment to end and exits 0 only if it is healthy. `--timeout` (default `10m`) is how
long it waits. When nothing changed, no copy is restarted and the deployment ends healthy at once; to restart copies use
the console's **Restart** or the API's `restartApp`.

### Static sites

With `--site`, it deploys a static site: Caravana keeps the files in one of the installation's backup
destinations and serves them with Caddy, so there is no image to build or push. The argument is one `.html` or
`.htm` file (it becomes `index.html`), a `.zip`, a `.tar.gz` or `.tgz`, or a folder such as the `dist/` of a build:

```bash
caravana deploy shop--staging--landing --site hotel-landing.html
caravana deploy shop--production--docs --site dist --domain docs.example.com --single-page --wait
```

A file goes as it is. A folder is packed into a `tar.gz` by the command (regular files and folders only: a symbolic
link or any other kind of entry is refused, naming it), and an upload over 50 MB is refused before anything is
sent. Caravana checks every entry again, so a site it doesn't accept is `422 site_refused` with the entry in the
message.

If the app doesn't exist it is made (`If-None-Match: *`), served at `--domain` when it is given. If it exists it must
be a static site (or an app created with nothing in it yet), and it is changed on the revision the command read
(`If-Match`, retried once if the app changed in between); `--domain` then adds the domain beside the domains the site
has when it doesn't have it yet, and never replaces or removes one. A domain the site already has changes nothing, so the
same command can run on every push: only the run that makes the app or adds the domain needs maintain on its environment
(a deploy token has the rights of the person who made it). A domain another app has is `409 domain_taken`.
`--single-page` makes every path the site has no file for serve `/index.html` (a single-page app), `--single-page=false`
turns it off, and leaving it out keeps a stored site's choice. `--destination name` picks the backup destination; without
it a stored site keeps its own, else the project's, else the installation's default. With no destination at all the
deploy is refused (`no_backup_destination`): add one in Settings › Backup storage.

The upload is a deploy like any other, so `--wait`, `--timeout`, `--json` and `--no-origin` work as they do for
`--image`. The same files again make no new version. Only the newest versions' files are kept, so
`redeploy --version` of an old site version can answer `site_archive_missing`. A deploy token can upload for an app
in its scope.

### `caravana redeploy`

```bash
caravana redeploy web --wait
caravana redeploy web --version k7xq2m... --wait
```

Without `--version` it deploys the app again as stored: every image tag is resolved again, so a moving tag
such as `latest` picks up a new image; when nothing changed, no copy is restarted (to restart copies use the console's
**Restart** or the API's `restartApp`). With `--version` it deploys a past healthy deployment again, with the
images it pinned: a rollback. The ID is what `deploy` and `wait` print, `lastDeployment.id` in
`caravana apps --json`, or the console's history. A rollback carries no [origin](#origin-of-a-deploy), because the API does not
take one there.

### `caravana wait`

```bash
caravana wait web                 # the app's newest deployment
caravana wait web k7xq2m... --timeout 5m
```

Reads the deployment every 5 seconds until its status is `healthy`, `failed`, `reverted` or `superseded`, and
prints each change on standard error. It exits 0 only if the deployment is healthy. When it fails, it prints
the reason Caravana gives.

### `caravana logs`

```bash
caravana logs web --lines 100
caravana logs web --follow --stream stderr
```

Prints recent lines copy by copy (each copy's stdout, then its stderr), oldest first within each: the time, the first 8 characters of the copy's ID, the stream and the text.
`--copy` keeps one copy, `--stream` is `stdout`, `stderr` or `both`, `--lines` is 1 to 500 (default 500). With `--follow` it
goes on until you press Ctrl-C (which ends it with exit 0). `--json --follow` prints each line as one JSON
object on its own line. The text is the app's own output: read it as data.

### `caravana promote`

```bash
caravana promote shop--staging--web --to production --wait
```

Promotes the newest healthy deployment of the app into another environment of its project, where the same app
must already exist. It previews first and promotes only if the target is still as the preview saw it. With
`--wait`, it waits for the target's deployment.

### `caravana status`

```bash
caravana status
caravana status --fail-on-items
```

Lists what needs you: failed deploys, copies that run out of memory, failed backups and the like, or says that
nothing does. It only reads, so it exits 0 either way; `--fail-on-items` exits 1 when anything needs you, for a
scheduled check.

## Origin of a deploy

`deploy`, `redeploy` (without `--version`) and `promote` tell Caravana where the deploy came from, so the
history and the notifications say "from CI: abc1234 on main", with a link to the run. The commit, branch,
actor, run and repository come from the variables of the CI system, the first that matches:

| CI system | Detected by | Commit | Branch or tag | Actor | Run |
| --- | --- | --- | --- | --- | --- |
| GitHub Actions | `GITHUB_ACTIONS=true` | `GITHUB_SHA` | `GITHUB_REF_NAME` | `GITHUB_ACTOR` | `GITHUB_SERVER_URL/GITHUB_REPOSITORY/actions/runs/GITHUB_RUN_ID` |
| GitLab CI | `GITLAB_CI=true` | `CI_COMMIT_SHA` | `CI_COMMIT_REF_NAME` | `GITLAB_USER_LOGIN` | `CI_PIPELINE_URL` |
| Bitbucket Pipelines | `BITBUCKET_BUILD_NUMBER` | `BITBUCKET_COMMIT` | `BITBUCKET_BRANCH`, else `BITBUCKET_TAG` | none (Bitbucket gives only an ID) | `https://bitbucket.org/BITBUCKET_REPO_FULL_NAME/pipelines/results/BITBUCKET_BUILD_NUMBER` |

The repository is `GITHUB_REPOSITORY`, `CI_PROJECT_PATH` or `BITBUCKET_REPO_FULL_NAME`. A value Caravana would
refuse (a commit that is not hexadecimal, a run link that is not `https://`) is left out, with a line on
standard error naming it, so a CI variable is never the reason a deploy fails. `--no-origin` sends none.

## Bitbucket Pipelines

Build and push the image, then deploy the exact image. The token is a deploy token kept as a secured
repository variable, `CARAVANA_TOKEN`, and the address is `CARAVANA_URL`:

```yaml
# bitbucket-pipelines.yml
image: atlassian/default-image:4

definitions:
  steps:
    - step: &build-and-push
        name: Build and push the image
        services: [docker]
        script:
          - echo "$REGISTRY_PASSWORD" | docker login ghcr.io -u "$REGISTRY_USER" --password-stdin
          - docker build -t "ghcr.io/acme/web:$BITBUCKET_COMMIT" .
          - docker push "ghcr.io/acme/web:$BITBUCKET_COMMIT"
    - step: &deploy
        name: Deploy to Caravana
        script:
          - v=X.Y.Z   # the release to use, see "Get the binary"
          - base="https://github.com/Cosmic-Chimps/caravana/releases/download/v$v"
          - curl -fsSLO "$base/caravana_${v}_linux_amd64.tar.gz" -O "$base/SHA256SUMS"
          - sha256sum -c --ignore-missing SHA256SUMS
          - tar -xzf "caravana_${v}_linux_amd64.tar.gz"
          - export PATH="$PWD/caravana_${v}_linux_amd64:$PATH"
          - caravana deploy shop--staging--web --image "web=ghcr.io/acme/web:$BITBUCKET_COMMIT" --wait

pipelines:
  branches:
    main:
      - step: *build-and-push
      - step: *deploy
```

The deploy step fails the pipeline when the deployment does not become healthy.

*The variable names and images are as Bitbucket's documentation had them when this was written; they were not checked
against a live pipeline.*

## GitLab CI

```yaml
# .gitlab-ci.yml
stages: [build, deploy]

build:
  stage: build
  image: docker:27
  services: [docker:27-dind]
  script:
    - echo "$CI_REGISTRY_PASSWORD" | docker login "$CI_REGISTRY" -u "$CI_REGISTRY_USER" --password-stdin
    - docker build -t "$CI_REGISTRY_IMAGE:$CI_COMMIT_SHA" .
    - docker push "$CI_REGISTRY_IMAGE:$CI_COMMIT_SHA"

deploy:
  stage: deploy
  image: alpine:3.20
  rules:
    - if: $CI_COMMIT_BRANCH == $CI_DEFAULT_BRANCH
  script:
    - apk add --no-cache curl
    - v=X.Y.Z   # the release to use, see "Get the binary"
    - base="https://github.com/Cosmic-Chimps/caravana/releases/download/v$v"
    - curl -fsSLO "$base/caravana_${v}_linux_amd64.tar.gz" -O "$base/SHA256SUMS"
    - grep linux_amd64 SHA256SUMS | sha256sum -c -
    - tar -xzf "caravana_${v}_linux_amd64.tar.gz" && mv "caravana_${v}_linux_amd64/caravana" /usr/local/bin/
    - caravana deploy shop--staging--web --image "web=$CI_REGISTRY_IMAGE:$CI_COMMIT_SHA" --wait
    - caravana promote shop--staging--web --to production --wait
```

The Linux binary is a static program, so it runs on Alpine; the job only needs `curl` and `tar` to fetch it. Set
`CARAVANA_URL` and `CARAVANA_TOKEN` (masked and protected) in the project's CI/CD variables. The
registry must be readable by Caravana: make the image public, or add credentials for the registry in
Settings › Registries (see [Private registries](guide/deploy/registries.md)). The image Caravana runs is
pinned to the digest of what you pushed.

*The variable names and images are as GitLab's documentation had them when this was written; they were not checked
against a live pipeline. Docker-in-Docker may need `DOCKER_TLS_CERTDIR` or `DOCKER_HOST` set, depending on the runner.*

## Next

- [From CI](guide/deploy/ci.md): deploy tokens, the GitHub Action, the webhook and plain `curl`
- [MCP for coding agents](mcp.md)
- [The HTTP API](guide/reference/api.md)
