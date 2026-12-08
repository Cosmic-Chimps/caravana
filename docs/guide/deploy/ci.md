# From CI

The usual way to run your own code on Caravana is to let your CI system build the image and push it to a registry, and
then tell Caravana to deploy it. Caravana pulls the image, pins it to a digest, rolls it out, and tells CI whether it
came up healthy. Your CI holds one narrow token, and the app's settings (ports, domains, secrets, memory) stay in
Caravana, where you can change them without touching the pipeline.

(If you would rather have Caravana build the image from a repository itself, see
[Build from a Git repository](../../building-from-git.md).)

This page covers four ways to do it, from the most guided to the most plain:

1. New app › **GitHub repository**, which sets everything up for GitHub Actions.
2. The GitHub Action `Cosmic-Chimps/caravana-action`, by hand.
3. The app's **webhook**, when a call with no image is enough.
4. The `caravana` command or plain `curl`, for any other CI system.

All of them use a **deploy token** or the webhook's own token, so start there.

## Deploy tokens

A deploy token is an API token that can only deploy, so a leaked CI secret cannot reach Caravana's settings, your other
projects, or anything a deploy does not need. It is made for one **project**, and you choose how much of that project it
reaches:

| The token names | It reaches | The token list says |
| --- | --- | --- |
| a project | every app of the project in every environment, also apps made later | Deploy · apps of project shop |
| a project and an environment | every app of the project in that environment | Deploy · apps of project shop in staging |
| a project and an app name | the app of that name in every environment: `shop--staging--web` and `shop--production--web` | Deploy · app web of project shop |
| a project, an environment and an app name | one app in one environment | Deploy · app web of project shop in staging |

A pipeline that deploys one app needs a token for that app name. A pipeline that deploys several apps of one project
(a repository with many services, an Aspire AppHost deployed as [one app per resource](aspire.md#one-app-per-resource))
needs one token for the project, not a token per app and not a full API token. A workflow that must never reach
production gets a token for `staging`.

For the apps it reaches, a deploy token may:

- read the app, its deployments and its Compose file, and list the apps of its project;
- deploy it (with an image, a definition, a Compose file or a static site's files), take the newer image Caravana
  found for it, create it without deploying, and refresh its secrets from a provider;
- preview and run a [promotion](../operate/projects.md) into an environment it reaches;
- open and close [previews](../../previews.md) of its project and delete an app inside one, when the token is not
  limited to one environment.

Everything else answers `403 token_scope`, with a message such as *this token can only deploy apps of project shop in
staging*: apps outside its scope, settings, tokens, people, secret providers, stopping an app, deleting an app in a real
environment, logs, a terminal, running a command, and so on.

A deploy token also has no more rights than the person who made it. To make one, that person needs the deploy level or
more in the token's environment, or in at least one environment of the project when the token names none. Every call is
then checked against both the token and the person's role: deploying a new image needs deploy, a promotion and its
preview need deploy on the environment promoted into, and creating an app or sending a definition or a Compose file
needs maintain (see [People](../../people.md)).

To list apps, the token names its project: `GET /v1/apps?project=shop`, with `&environment=staging` if you want one
environment, or `caravana apps --project shop`. The list holds only the apps the token reaches. Without `project`, or
with another project, the answer is `403 token_scope`.

### A token for one environment

A token that names an environment stays in it:

- A call about an app in another environment of the project is `403 token_scope`.
- It promotes only into its own environment. What counts is where the promotion goes: a token for `staging` cannot
  promote into `production`, and a token for `production` can promote staging's `web` into `production`.
- It opens and closes no previews. Use a token with no environment for [previews](../../previews.md).
- It may only use the secret references (a secret's `from`, or the references of a template: provider and path) that the
  apps of its environment already have. This keeps a staging token from defining an app in `staging` that reads a
  production secret. A new reference is `403 not_allowed`, the `field` names it
  (`services[0].secrets[0].from`), and the message says "a deploy token for one environment may only use the secret
  references the apps of that environment already have; adding one needs a token for every environment of the project,
  or a maintainer signed in".

So the first deploy that brings a new secret reference into an environment is done once by a maintainer (in the
console, or with a full API token), or with a deploy token for every environment of the project. After that the
environment's token can deploy apps that use that reference. Secrets sent as values are not held to this rule. See
[Secret providers](../../secret-providers.md).

A promotion is held to the rule too. A service that only the source has arrives with the source's secret references,
so when one of them is new to the token's environment, the promotion and its preview both answer `403 not_allowed`.

If the environment is deleted, the token stays active and reaches nothing. An environment made later with the same name
is in its scope again, so revoke a token you no longer need.

### Making one

You can make one in three places:

- **Settings › API tokens**, under **New token**: choose **Deploy only**, then pick the project and its environments
  under **Deploy to** (**Shop · Every environment**, or one environment such as **Shop · staging**). Fill
  **App name (optional)** for a token for one app name, or leave it empty for every app of the project. A named app does
  not have to exist yet. [Sign-in and tokens](../host/sign-in.md#deploy-tokens) shows the form.
- **Project settings** of the project, under **Deploy token**: **Create a deploy token for this project**. This token
  is for every app of the project, in every environment or in one. See [For a whole project](#for-a-whole-project).
- **Configure › Integrations** of the app, under **Deploy token**: **Create a deploy token for this app**. This token
  is for the app's name, in every environment of its project.

The token (`cvat_…`) is shown once, so copy it into your CI system's secrets right away. Caravana stores only a hash of it.
Wherever you made it, it is one of your tokens: it is listed on **Settings › API tokens**, and that is where you revoke
it.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-configure-integrations-dark.png">
  <img alt="Configure › Integrations for the web app: the Webhook panel with No webhook token and Create token, the Deploy token panel with Create a deploy token for this app and a note that a token for every app of project shop is made in its project settings, and the Export panel with Export jobspec." src="../../images/app-configure-integrations-light.png" width="760">
</picture>

### For a whole project

The token for every app of a project is made where the project is: open the project, press **Project settings**, and
go to **Deploy token**.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/project-settings-deploy-token-dark.png">
  <img alt="The Deploy token section of the shop project's settings: what the token can do, the fields Name (ci-github), Expires (optional) and Deploy to (Every environment), the button Create a deploy token for this project, and a line that says tokens are listed and revoked in Settings › API tokens." src="../../images/project-settings-deploy-token-light.png" width="760">
</picture>

1. Type a **Name** that says where the token is used, for example `ci-github`.
2. Optionally set **Expires (optional)**. The token ends at the end of that day, UTC. Without a date it never expires.
3. Under **Deploy to**, keep **Every environment**, or pick one environment. The list holds the environments where you
   have the deploy level or more, and no previews. "Every environment includes ones added later."
4. Press **Create a deploy token for this project**.

The page answers "Token `ci-github` is ready. Copy it now. It won't be shown again." with the token and the inputs
`Cosmic-Chimps/caravana-action@v1` needs: `url` and `project`, with `environment` too when the token is for one
environment. Each app's `name` (and its `environment`, for a token for every environment) goes in your workflow: see
[The GitHub Action](#the-github-action).

It is the token **Settings › API tokens** makes with **Deploy only** and an empty **App name (optional)**, with the same
rules for the name and the date: for example, "An active token already has that name." appears under **Name**. A token
for one environment follows [A token for one environment](#a-token-for-one-environment), so use **Every environment**
for a workflow that opens [previews](../../previews.md).

The form is for people who maintain the project and deploy in at least one of its environments. If you deploy in the
project without maintaining it, the section tells you to make the token in **Settings › API tokens** instead: "choose
Deploy only, then this project." If you only look at the project, or deploy in none of its environments, the page has no
**Deploy token** section.

For the people who see the form, the app's **Deploy token** panel under **Configure › Integrations** links to it: "A
token for every app of project `shop` is made in its project settings."

## From a GitHub repository

This is the quickest way to wire up GitHub Actions. Open **New app** and choose the **GitHub repository** tab.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/new-app-github-dark.png">
  <img alt="The New app page on the GitHub repository tab: name, image on ghcr.io, port, domain and health check path, and one button, Create the app and its deploy token." src="../../images/new-app-github-light.png" width="760">
</picture>

Fill in the same fields as for [an image](image.md): the **Name**, the **Image** your workflow pushes (it must be on
`ghcr.io`, for example `ghcr.io/acme/web`, and it does not have to exist yet), the **Container port**, a **Domain** and a
**Health check path**. Press **Create the app and its deploy token**. Caravana:

1. creates the app without deploying it (nothing runs yet);
2. makes a deploy token named after the app (`web-ci`, or with a number added if that name is taken), limited to that
   app name in the app's project;
3. answers with a page, **Created** followed by the app's ID, that has three parts. The page is the only place the token is shown.

The three parts are **1. Deploy token** (copy it), **2. Repository secret** (in your GitHub repository, open Settings ›
Secrets and variables › Actions and add a secret named `CARAVANA_TOKEN` with the token; *as of writing, not checked live*),
and **3. Workflow**, which you commit as `.github/workflows/deploy.yml`. The workflow builds the repository's Dockerfile,
pushes the image to `ghcr.io` and deploys the exact digest it pushed. It is the first job of "A complete workflow"
below in compact form, with `app:` (the app's ID) in place of `project`, `environment` and `name`, and with your
console's address filled in.

The first run deploys the app as you defined it on this page. For Caravana to pull the image, the package must be
readable by it: make the package public, or add credentials for `ghcr.io` in **Settings › Registries**
([Private registries](registries.md)).

## The GitHub Action

[`Cosmic-Chimps/caravana-action`](https://github.com/Cosmic-Chimps/caravana-action) is a step that calls Caravana's API
for you. It sends the deploy, follows the deployment every five seconds until it is healthy, prints Caravana's warnings,
and fails the workflow with Caravana's own reason when the deploy fails or is reverted. It can also promote the
deployment to another environment.

It is one shell script (curl and jq), so it runs on any GitHub-hosted Linux or macOS runner.

### The inputs

| Input | Required | What it does |
| --- | --- | --- |
| `url` | yes | Your Caravana address, for example `https://caravana.example.com`. |
| `token` | yes | A deploy token or a full API token. Store it as a repository secret. |
| `app` | one of | The app ID: the bare name in project `default`, environment `production`, otherwise `<project>--<environment>--<name>`. |
| `project`, `environment`, `name` | one of | The app's place, instead of `app`. All three are needed. |
| `image` | no | The image to deploy, best pinned by digest. Only this image changes: the app's other settings stay as stored. Without it, the stored app is deployed again and its tags are looked up again. |
| `service` | no | Which service gets the image. Needed when the app has more than one. |
| `definition` | no | A JSON file holding the app, used only when the app does not exist yet or has no definition. After that the app stored in Caravana is the truth, so edits made in the console are never overwritten. |
| `wait` | no | `true` by default. `false` prints the deployment ID and finishes. |
| `timeout` | no | Seconds to wait for a deployment, 600 by default. |
| `promote` | no | An environment of the app's project to promote to. With `image`, the deployment is made first and promoted once healthy. Alone, nothing is deployed: the newest healthy deployment of the app is promoted. Needs `wait: true`. |
| `fail-on-superseded` | no | Fail the step when a newer deploy replaced this one. Caravana's newest deploy wins, so by default the older step passes. |

### The outputs

`app-id`, `deployment-id`, `job-version`, `status` (`healthy`, `failed`, `reverted`, `superseded`, or the last status seen),
`promotion-id` and `promotion-status` (when `promote` is set), and `mode`: what the step did (`define`, `replace-image`,
`redeploy` or `promote-only`). The step also writes a table to the job summary and prints Caravana's warnings as
workflow warnings.

### A complete workflow

This builds on every push to `main`, pushes to `ghcr.io`, deploys the digest it pushed to **staging**, and then promotes
that same deployment to **production**, once someone approves it. It uses one deploy token for the app name `web` of
project `shop`, which reaches both environments.

```yaml
name: Release
on:
  push:
    branches: [main]

jobs:
  staging:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: write
    steps:
      - uses: actions/checkout@v7

      - uses: docker/login-action@v4
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}

      - id: build
        uses: docker/build-push-action@v7
        with:
          context: .
          push: true
          tags: ghcr.io/${{ github.repository }}:latest

      - uses: Cosmic-Chimps/caravana-action@v1
        with:
          url: https://caravana.example.com
          token: ${{ secrets.CARAVANA_TOKEN }}
          project: shop
          environment: staging
          name: web
          image: ghcr.io/${{ github.repository }}@${{ steps.build.outputs.digest }}

  production:
    needs: staging
    runs-on: ubuntu-latest
    environment: production   # protection rules and required reviewers go here
    steps:
      - uses: Cosmic-Chimps/caravana-action@v1
        with:
          url: https://caravana.example.com
          token: ${{ secrets.CARAVANA_TOKEN }}
          project: shop
          environment: staging
          name: web
          promote: production
```

How it works:

- The first job deploys the image by digest into `shop--staging--web` and waits for the rollout. The deploy replaces only
  the image. If the app changed between the step reading it and deploying, Caravana refuses with `app_changed` and the
  step reads again and retries once.
- The second job gives `promote` and no `image`, so it deploys nothing: it asks Caravana to promote staging's newest
  healthy deployment to `production`. Production runs exactly the image digests staging pinned, with its own variables,
  secrets and domains. If that deployment is not healthy, Caravana refuses (`deployment_not_healthy`) and the step fails
  with that message.
- The `production` app must already exist in the project. Create it first; see [Projects and
  environments](../operate/projects.md) for **Copy to** and **Promote to**.
- The job's GitHub `environment:` is how you put required reviewers in front of the production step. That is GitHub's
  feature, *as of writing, not checked live*.

For the very first deploy of an app that does not exist, pass `definition:` with a JSON file of the app, as the action's
README shows.

Each deploy carries where it came from: the commit, the ref, the actor and a link to the run, in `Caravana-Origin-*`
headers the action sets. The app's **Deployments** history then says, for example, *pushed to main by ana*, with the
short commit and a **run** link, and notifications say the same. Nothing else about your repository or workflow is sent.

For a preview environment for every pull request, see [Previews](../../previews.md).

An image your CI builds does not pick up its base image's fixes by itself. To rebuild it on a schedule, see
[Rebuild in CI](../operate/image-updates.md#rebuild-in-ci).

## The webhook

If a call with no image is enough, the app's webhook is simpler: it needs no definition and no workflow knowledge. A
call to it makes Caravana look every image of the app up again, and **redeploys the stored app only if one of the digests
changed**, the app was saved since its last healthy deployment, or it was never deployed. It is the right tool when your CI pushes to a moving tag (`latest`, `main`)
and the app already points at that tag.

1. On the app's **Configure › Integrations** page, find **Webhook** and press **Create token**. The page shows the webhook address once
   (**Copy it now. It won't be shown again.**): `https://caravana.example.com/v1/webhooks/shop--staging--web?token=cvwh_…`.
2. Call it from CI. Prefer the header to the query string, so the token stays out of URLs and logs:

   ```sh
   curl -fsS -X POST \
     -H "Authorization: Bearer $CARAVANA_WEBHOOK_TOKEN" \
     https://caravana.example.com/v1/webhooks/shop--staging--web
   ```

3. The answer is `202` with `"changed": true` and the new deployment when something changed, and `200` with
   `"changed": false` when no image changed and nothing was deployed. A wrong or missing token, or an unknown app, is a plain `401`. A stopped app answers `409 app_stopped`.

**Replace token** and **Revoke token** on the same panel make the old address stop working at once. A webhook token is not
an API token: it can only do this one thing for this one app. The webhook never chooses an image, so it cannot give an
app its first definition: an app that was created with only a name answers `409 app_not_defined`. If you run a
webhook-only listener (see [Settings](../reference/settings.md)), the webhook is served there and nothing else is.

An app built from Git also uses this webhook as the repository's push webhook; see
[Build from a Git repository](../../building-from-git.md).

## Other CI systems

The `caravana` binary does this in one line, `caravana deploy <app> --image web=<image> --wait`, and fails the job when
the deployment does not become healthy. [The remote CLI](../../cli.md) has it, with Bitbucket Pipelines and GitLab CI
examples. For a [static site](static-sites.md#from-the-command-line-and-ci) the line is `caravana deploy <app> --site dist --domain docs.example.com --wait`.

Without it, anything that can run `curl` can deploy, because the action is only a client of the [HTTP API](../reference/api.md). The
action's script (`caravana-deploy.sh` in its repository) can be run as it is from another system. A minimal deploy of one
image, in shell:

```sh
BASE=https://caravana.example.com
APP=shop--staging--web
IMAGE=ghcr.io/acme/web@sha256:…   # the digest your CI just pushed
AUTH="Authorization: Bearer $CARAVANA_TOKEN"

# Read the app and its revision.
curl -fsS -H "$AUTH" "$BASE/v1/apps/$APP" > record.json
REVISION=$(jq -r .revision record.json)

# Put the new image on the service and deploy, only if nobody changed the app meanwhile.
jq --arg image "$IMAGE" '.app | .services |= map(if .name == "web" then .image = $image else . end)' record.json > app.json
curl -fsS -X POST -H "$AUTH" -H 'Content-Type: application/json' -H "If-Match: \"$REVISION\"" \
  --data-binary @app.json "$BASE/v1/apps/$APP/deployments" | jq -r '.id'
```

The answer is `202` with the deployment. Follow it with `GET /v1/apps/{id}/deployments/{deploymentId}` until its `status` is
one of `healthy`, `failed`, `reverted` or `superseded`. The revision goes in `If-Match` in quotes, as in the app's
`ETag`; a `412 app_changed` means someone changed the app after you read it. A POST with an empty body redeploys the
stored app and looks its tags up again. [The HTTP API](../reference/api.md) has the authentication, the error format and
the conditional-deploy rules.

## Next

- [How a deploy works](rollback.md): what happens after the deploy call, and how to undo it.
- [Projects and environments](../operate/projects.md): copy and promote between staging and production.
- [Notifications](../operate/notifications.md): hear about a failed deploy without watching CI.
