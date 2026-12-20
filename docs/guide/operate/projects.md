# Projects and environments

A **project** groups the apps of one product. Each project has **environments**, such as `staging` and
`production`, and each environment has its own copy of the apps. This is how you run the same product in more
than one place on one installation, and how you move a tested version from one place to the next. The apps of one
environment reach each other by name, and apps of another environment do not resolve them: see
[Connect apps to each other](../configure/connect-apps.md).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/projects-dark.png">
  <img alt="The Projects page: the Default project and the shop project, each with its environments as chips and the number of apps." src="../../images/projects-light.png" width="760">
</picture>

## Default › production

Every installation has a project called **Default** with one environment, **production**. Apps you make
without choosing a place go there, and apps that existed before projects were added live there. While that is
the only environment, the console shows no project or environment anywhere: the pages look as if projects did
not exist. Default and its production cannot be deleted.

## Create a project and environments

1. Open **Projects** in the sidebar and press **New project**. (Creating a project is for admins; see
   [People and roles](../../people.md).)
2. Type a **Name** (lowercase letters, digits and single dashes, at most 63 characters; it cannot be changed
   afterwards) and, if you like, a **Display name**, which is what the console calls the project. Press
   **Create project**. The project starts with a **production** environment.
3. Open the project and press **Environment** (or, on **Project settings**, **Add environment**) to add
   `staging`, giving it a name with the same rules.

A project's page has one tab per environment, with the environment's apps as a table, what needs you in it,
and its latest deploys. **New app here** makes an app in the environment you are looking at. On **New app**,
once there is more than one environment, a **Project and environment** select chooses where the app goes.

What needs you is only about the apps of the environment you have open. If you installed the [image
scanner](../../image-scanning.md), its findings are one closed row at the end of that list, and an app that
has fixable findings shows a tag such as "■ 2 critical · update fixes 2" under its status in the table (the row is already a link,
so the tag is plain text here; open the app's **Security** tab for the findings). See
[Monitoring](monitoring.md#image-findings).

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/project-page-dark.png">
  <img alt="The page of the shop project: tabs for its environments, the apps of the open environment as a table with a tag under three statuses (2 critical with what its update fixes, a plain 1 critical with no mark, and 3 high), and a side panel with what needs you (a failed schedule run and a closed row for image findings), the Promote to buttons and the latest deploys." src="../../images/project-page-light.png" width="760">
</picture>

## App IDs

Every app has an ID, and the ID says where the app lives:

| Where | ID of an app named `web` |
| --- | --- |
| Default › production | `web` |
| Project `shop`, environment `staging` | `shop--staging--web` |
| Project `shop`, environment `production` | `shop--production--web` |

The rule: in Default › production the ID is the bare name; anywhere else it is
`<project>--<environment>--<name>`. A project, environment or app name is a lowercase DNS label (letters,
digits and single dashes, at most 63 characters) and must not contain `--`, which separates the parts. The
service name is added to the ID in the address Traefik routes to, and `<id>-<service>` has to fit in 63
characters, so a long project and environment name leaves less room for the app's name. The **New app** form
keeps the app's name to 31 characters for that reason.

The ID is what matters outside the console. It is the `{id}` in every `/v1/apps/{id}/…` call, so the staging
app above is `/v1/apps/shop--staging--web`; the webhook of an app is `/v1/webhooks/{id}`; and CI refers to an
app by it. Deploying to an ID that does not exist yet creates the app, in the place the ID names (the project
and the environment must already exist). A [deploy token](../deploy/ci.md#deploy-tokens) for CI is made for one
**project**. Limited to one app **name**, it deploys that app in any environment of the project, so the same token
serves `staging` and `production`; limited to one environment, it stays there.
The API also has a route by names, `/v1/projects/{project}/environments/{environment}/apps/{name}`,
so a client need not compute the ID. See [The HTTP API](../reference/api.md) and
[From CI](../deploy/ci.md).

## Copy to

An app's header lists its **Other environments**. For one where the app does not exist yet, it offers
**Copy to <environment>**. A copy creates the app there **without deploying it**.

What is copied:

- the app's services as stored: images, ports, health checks, copies, memory, command, plain variables and
  their values, volume declarations and backup policies;
- whether the app is hardened: the copy of an app that runs with Docker's defaults runs with them too (see
  [Container security](../configure/security.md));
- the names of the secrets;
- a kept Compose file, if the app has one.

What is not copied:

- **domains**: an address belongs to one environment, so the copy has none, and its services' published port
  numbers are cleared too. Set them for the new environment;
- **secret values**: Caravana never kept them in its database. A deploy of the copy is refused until each
  secret has a value. Right after the copy you land on its **Configure** tab (**Overview**), which names once the secrets that
  still need one ("Copied to `staging`. Set its domains and these secrets before deploying: …"). Secrets that are
  references to a secret provider need nothing, since they are read at each deploy;
- the webhook token, the deploy history, and the contents of volumes and of backups.

Copy to is refused when the other environment already has an app of that name; use Promote instead. See
[Variables and secrets](../configure/variables.md) and [Domains and HTTPS](../configure/domains.md).

## Promote to

**Promote to <environment>** deploys the version that is running in this environment into the same app in
another environment of the project, which must already have it (Copy to makes it). It does not build or look
up a tag again: the target runs the **same image digests** the source's newest deployment pinned, so what you
tested is what you get.

The page that opens is a preview, and nothing is deployed yet. For each service it shows the **Image** (from
what the target runs now to what it will run), the **Digest**, and what is **Replaced**; then the warnings the
deploy will carry, and a sentence saying what the target keeps.

The preview asks for what the promotion asks for: view on the source and the deploy level on the target
environment (see [People and roles](../../people.md)). The console offers a promotion only where you have the
deploy level on the app in the target environment. That holds in both places it is offered: the app's header,
with **Promote to <environment>** beside the environment under **Other environments**, and the project's page,
whose **Environment** panel has a **Promote to <environment>** row with one button, named after the app, for
each app that can go there. An app you may only view in the target has no button, and a row with no app left is
not shown.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/promote-preview-dark.png">
  <img alt="The promote page for web from staging to production: for each service the image and digest that change, the warnings, the line saying production keeps its env, secrets, domains, memory, copies and backups, and the Promote to production button." src="../../images/promote-preview-light.png" width="760">
</picture>

**The target keeps** its own plain variables, its secrets and their values, its domains, its number of copies,
its memory and CPU, its backup settings, its identities, its published port numbers, and whether it is hardened
(see [Container security](../configure/security.md)).

**The target takes from the source**: the image, entrypoint, command and arguments, ports, health check,
volume declarations, stop timeout, DNS settings, ulimits, sysctls and files (not the values of the secrets they name),
placement rules, container security settings, disconnect time and Git build source. A
service that only the source has is added whole, without domains; its secrets need values in the target first.

Press **Promote to <environment>** to deploy. You land on the target's **Deployments** tab, where the entry
says "promoted from staging". The preview carries the target's revision, so if someone changed the target
after you opened the preview, nothing is promoted: the page is drawn again with a fresh preview ("production
changed since this preview; review it again.").

The preview refuses for every reason the promotion would, so you learn it before you press anything: the page
shows the reason in place of the preview and its button. Promotion is refused when:

- you do not have the deploy level on the target environment ("Your role in shop › production is view; this
  needs deploy.");
- the source has no healthy deployment yet, or its newest deployment is not healthy, or it was made before
  Caravana recorded what each deployment deployed;
- the target is stopped ("start it there first");
- the target has a service the source does not, since promoting would remove it ("remove it from the target
  yourself, or add it to the source");
- the target does not have the app ("Copy it there first");
- an image is gone from its registry, or the secrets or settings of the result would fail an ordinary deploy;
- the target is a [preview](../../previews.md#secrets-in-a-preview), your role in the project is below maintain,
  and a service that only the source has would bring in a secret reference the app does not have in an
  environment of the project that is not a preview ("a preview may only use the secret references its base app
  already has; adding one needs maintain on the project").

Through the API, `POST /v1/apps/{id}/promote/preview` refuses the same way as the promotion. A missing deploy
level and a secret reference the caller may not bring in are both `403 not_allowed`; the second is also what a
[deploy token for one environment](../deploy/ci.md#a-token-for-one-environment) gets.

A target that keeps a Compose file is not a refusal: the promotion drops the file, and the preview warns "This
app's Compose file was dropped: it was deployed from a definition, not a file."

## Delete

On **Project settings**:

- An environment has a **Delete <environment>** button. It is disabled while the environment has apps ("Move
  or delete its 2 apps first."). Default's production cannot be deleted.
- **Delete project…** asks you to type the project's name, and works only when the project has no apps ("no
  app is deleted for you"). Default cannot be deleted.

### Delete an app

Deleting an app is on its **Configure** tab: **Overview** has **Delete app…** at the bottom. Type the app's ID, such
as `shop--production--web`, to confirm and press **Delete shop--production--web**. It removes its copies, its history
and its volumes, and for a static site its files in the backup destination. When it is done, the Apps page says
"shop--production--web was deleted." A delete cannot be undone; the ID can be used for a new app afterwards.

A deploy, a volume backup, a restore or another action of the app holds the app while it runs. **Delete** waits up to
35 seconds for the app to be free, which is long enough for a deploy to end. Once it has the app, the delete runs to
the end on its own, also when you leave the page. Its steps with Nomad have 15 seconds, plus the time the app's copies
with volumes take to stop (5 seconds and the service's stop timeout, which is 30 seconds unless the service sets a
shorter one). So the page answers within about a minute, or about a minute and a half for an app with volumes. A build
of the app that is running is stopped once the delete has the app. A static site's files in the backup destination
are deleted in the background, after the page answers.

When the delete can't finish, the app stays listed and the confirmation says why:

- "A volume backup, a restore or another action of this app is running, so nothing was deleted. Wait for it to
  finish, then delete the app again." The app was still held after 35 seconds. Nothing was changed.
- "Nomad didn't answer in time, so the delete didn't finish. Its copies may already be gone. Delete it again to
  finish."
- "Nomad couldn't be reached or refused it, so the delete didn't finish. Its copies may already be gone. Delete it
  again to finish."
- "The app's job is stopped, but its secrets couldn't be deleted, so the app is still here. Try again."
- "Caravana is stopping, so nothing was deleted. Try again once it's back." Caravana stopped before the delete
  had the app: at its first read, or while it waited for it.

After a Nomad or secrets message, part of the app may already be gone, such as its copies or its volumes. Delete it again:
what is already gone counts as done, and the second delete finishes the rest. Over the API, `DELETE /v1/apps/{id}`
answers the same cases with `409 app_busy`, `502` and `503 stopping`; see
[Delete an app or close a preview](../reference/api.md#delete-an-app-or-close-a-preview).

## Settings of a project

**Project settings** also holds:

- **Display name**: the name the console shows; the project's own name cannot change.
- **Backups go to**: the backup destination a project's services use when their own policy names none. See
  [Backup destinations](../../backup-destinations.md).
- **Deploy token**: a form that makes a deploy token for CI, for every app of the project in every environment or in
  one. It is for people who maintain the project and deploy in it. See
  [For a whole project](../deploy/ci.md#for-a-whole-project).
- **Previews**: a sentence about preview environments (`pr-<number>`) and a link to the Previews page, where
  you set how many may be open, how long they last and their shared password. See [Previews](../../previews.md).

Who may see and change a project is decided per person: a role per project, with an optional override per
environment. See [People and roles](../../people.md).

## Next

- [Variables and secrets](../configure/variables.md)
- [Previews](../../previews.md)
- [From CI](../deploy/ci.md)
- [How a deploy works, history, rollback](../deploy/rollback.md)
