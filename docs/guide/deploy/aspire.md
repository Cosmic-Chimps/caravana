# From a .NET Aspire AppHost

If you build your system with [.NET Aspire](https://aspire.dev), you can deploy the whole AppHost to Caravana with one
extra line and `aspire deploy`. The publisher is a NuGet package, `CosmicChimps.Aspire.Hosting.Caravana`, kept in its own
repository: [Cosmic-Chimps/aspire-hosting-caravana](https://github.com/Cosmic-Chimps/aspire-hosting-caravana). Its README
is the manual for the C# side. This page explains what it does to Caravana, so you know what you will see in the console.

## What it does

`aspire deploy` builds your images and pushes them to a container registry, as Aspire always does. The publisher then
turns the AppHost into Caravana apps, deploys them, waits until they are healthy and prints Caravana's warnings. If a
deploy fails, it fails the step with Caravana's reason.

It works from the Compose file Aspire wrote. Each app is sent to Caravana's API (`POST /v1/apps/{id}/compose`, the same
call as [Compose deploys](compose.md)), together with an **overlay** for what Compose cannot say: public domains, health
checks, secret values and backups.

- **You choose the layout.** The AppHost becomes one app with a service per resource, or one app per resource. See
  [One app, or one app per resource](#one-app-or-one-app-per-resource).
- **Run it again and the same apps are updated.** Each deploy sends the whole definition, so Caravana records each run as
  a deployment you can [roll back](rollback.md) to, like any other deploy; a run that changes nothing restarts nothing.
- Every app it makes is kept with its Compose file, like any [Compose app](compose.md#the-file-is-kept): the console
  shows it on **Configure › Source** and in the history.
- Inside GitHub Actions the publisher also sends the commit, the ref, the actor and the run, so the app's
  **Deployments** history says where each deploy came from, as it does for [the GitHub Action](ci.md#the-github-action).

## Add it to the AppHost

```bash
dotnet add package CosmicChimps.Aspire.Hosting.Caravana
```

```csharp
using CosmicChimps.Aspire.Hosting.Caravana;

var builder = DistributedApplication.CreateBuilder(args);

// Deployment settings are Aspire parameters: prompted for when missing, secret when marked.
var caravanaUrl = builder.AddParameter("caravana-url");                  // https://caravana.example.com
var caravanaToken = builder.AddParameter("caravana-token", secret: true); // cvat_…

var caravana = builder.PublishToCaravana("shop", s =>
{
    s.Url = caravanaUrl.AsCaravanaValue();
    s.Token = caravanaToken.AsCaravanaValue();
    s.Project = "shop";
    s.Environment = "production";
});

builder.AddDotnetProject("web", "../Shop.Web/Shop.Web.csproj")
    .WithExternalHttpEndpoints()
    .WithCaravanaDomain(caravana, "shop.example.com")
    .WithCaravanaHealthCheck(caravana, "/health");

builder.Build().Run();
```

The `/health` check works only if the app maps that path in Production; Aspire's ServiceDefaults doesn't by default (see
[What you can say about a resource](#what-you-can-say-about-a-resource)).

You also need a container registry that `aspire deploy` can push to and Caravana can pull from; if it is private, add it
to Caravana first (see [Private registries](registries.md)). The package's README has the complete example, the list of
settings, and [a GitHub Actions workflow](https://github.com/Cosmic-Chimps/aspire-hosting-caravana#github-actions) that
runs `aspire deploy`.

The package needs .NET 10 and Aspire 17.0, with the Aspire 17 CLI to run `aspire deploy`, and Caravana 0.9.0 or later.
Its version number follows Aspire's: the 17.0.x packages are for Aspire 17.0, and the 13.6.x packages for Aspire 13.6,
where the web project in the example is written `builder.AddProject<Projects.Shop_Web>("web")`. The README has the
requirements of each line. [Which Caravana each feature needs](#which-caravana-each-feature-needs) is below.

## One app, or one app per resource

The `Layout` setting of `PublishToCaravana` says how the AppHost is laid out in Caravana.

| | `Compose` (the default) | `AppPerResource` |
| --- | --- | --- |
| What you see in the console | One app, with a service for each resource | One app for each resource, with one service named after it |
| Where the apps go | Project `default`, unless you set `Project` | A project named after the AppHost, unless you set `Project` |
| What a deploy sends | The whole app | Each app on its own, and it can leave some alone |
| Caravana | 0.9.0 or later | 0.25.2 or later |
| The token to use | A full API token, or a deploy token that reaches the app | A deploy token for the whole project (Caravana 0.27.0 or later) |

The environment is `production` in both, unless you set `Environment`. The layout is for the whole AppHost: resources
cannot be grouped into an app, and you cannot choose it per resource. `AppPerResource` came with version 17.0.2 of the
package.

### One app for the AppHost

Without `Layout`, **one AppHost is one Caravana app**, and each resource is a service. The app is named after the name
you give `PublishToCaravana` (or `AppName`), and its ID follows [the usual rule](../operate/projects.md#app-ids): the
bare name in `default`/`production`, otherwise `<project>--<environment>--<name>`. Its services reach each other by
name, as in any [Compose app](compose.md#services-reach-each-other-by-name).

A deploy replaces only the services that changed, but it looks every image tag up again (see
[What a deploy does](rollback.md#what-a-deploy-does)). So when a tag such as `postgres:17` has moved to a new image
since the last deploy, the run that was meant to update `web` replaces the database's copy too. If you do not want
that, use the other layout.

### One app per resource

With `Layout = CaravanaLayout.AppPerResource`, each resource is an app of its own, all in one project. An AppHost with
the resources `web`, `api` and `db` becomes three apps, each with its own deployments, status, rollback and promotion.
A deploy can then update `web` and leave `db` alone.

```csharp
var caravana = builder.PublishToCaravana("shop", s =>
{
    s.Url = caravanaUrl.AsCaravanaValue();
    s.Token = caravanaToken.AsCaravanaValue();   // a deploy token for project shop
    s.Layout = CaravanaLayout.AppPerResource;    // project "shop", environment "production"
});

builder.AddPostgres("db")
    .WithDataVolume()
    .WithCaravanaSkipRedeploy(caravana);
```

- **The project.** It is named after the name you give `PublishToCaravana`, here `shop`, unless you set `Project`. The
  apps are `shop--production--web`, `shop--production--api` and `shop--production--db`. A deploy token cannot create the
  project or the environment, so [create them first](../operate/projects.md#create-a-project-and-environments).
- **What is sent.** The publisher cuts Aspire's Compose file into one file per resource and deploys each to its own app
  with the same call as before. Every domain, health check, backup, memory setting and secret lands on that resource's
  app.
- **Names.** Apps of one project and environment reach each other by name, and an app with one service answers to its
  bare app name. So `db:5432` and `http://api:8080`, as Aspire wrote them, keep working: see
  [Connect apps to each other](../configure/connect-apps.md#the-names). This needs **Caravana 0.25.2 or later**, where a
  service with no port has a name too. The publisher reads Caravana's version first and refuses an older one before it
  sends anything. If two apps claim the same name, it reaches neither; the apps' pages say so, and the step warns.
- **Order.** The apps are deployed in the order of your `WaitFor` calls. Apps that do not wait for each other are
  deployed at the same time, and an app waits until the ones it depends on are healthy. If one fails, the apps after it
  are not deployed and the apps already deployed stay as they are. The step fails with Caravana's reason and lists
  every app as deployed, unchanged, skipped, excluded, failed or not reached.
- **Name lengths.** Caravana needs the app's ID, a dash and the service's name to fit in 63 characters
  (`shop--production--web-web`), so a long project or resource name can break it. The step refuses before it sends
  anything and names the resource.
- **An app the AppHost no longer has** (you removed or renamed the resource) is never deleted. The step warns and names
  it; delete it yourself on the app's **Configure › Overview**, with **Delete app…**.
- `AppName` is an error in this layout, since each app is named after its resource, and `DisplayName` is ignored with a
  warning.

### Skip a resource, or leave it out

| Call | With `Compose` | With `AppPerResource` |
| --- | --- | --- |
| `WithCaravanaSkipRedeploy` | Refused before anything is sent: one app cannot skip one of its services. | Creates the resource's app if it does not exist, and sends nothing for it if it does. |
| `WithCaravanaExclude` | Leaves the service out of the app. An app that already has that service loses it at the next deploy. | Sends nothing for the resource: its app, if there is one, stays as it is. The step warns when no app of that name exists. |

Put `WithCaravanaSkipRedeploy` on a database or a cache, so a moved tag cannot replace it while you deploy the web app.
It also holds back the changes you mean to send: to send one, deploy once without the call, or make the call depend on
a configuration value (for example `Deploy:RedeployPostgres=true`) and set it for that deploy.
Use `WithCaravanaExclude` when something outside the AppHost decides, for example a CI setting that turns a resource off. In both cases the apps that wait for
the resource do not wait for a deploy of it. The README's
[Skip or exclude](https://github.com/Cosmic-Chimps/aspire-hosting-caravana#skip-or-exclude) has an example.

## What you can say about a resource

Each of these goes on a resource and takes the `caravana` builder. In both layouts it applies to that resource's
service.

| Call | Effect in Caravana |
| --- | --- |
| `WithCaravanaDomain` | A public host over HTTPS. See [Domains and HTTPS](../configure/domains.md). |
| `WithCaravanaHealthCheck` | An HTTP check on a path, or a TCP check without one. |
| `WithCaravanaBackup` | A backup policy: `Postgres` (a dump) or `Volume` (the volumes archived while the service is stopped briefly). It needs a backup destination in Caravana. See [Backups and restore](../operate/backups.md). |
| `WithCaravanaScheduledRestore` | Restores a pinned backup on a schedule, for example a demo that resets every night. |
| `WithCaravanaIdentity`, `WithCaravanaBellaIdentity` | Asks for a [workload identity](../../workload-identity.md). |
| `WithCaravanaMemory` | The memory reservation and ceiling, written into the Compose file as `mem_reservation` and `mem_limit`. |
| `WithCaravanaExclude`, `WithCaravanaSkipRedeploy` | See [Skip a resource, or leave it out](#skip-a-resource-or-leave-it-out). |

> [!WARNING]
> The `MapDefaultEndpoints()` of Aspire's ServiceDefaults project maps `/health` and `/alive` only when the app runs in
> Development, and an app deployed to Caravana runs in Production. An HTTP check on either path then always fails, and
> the deploy fails (Nomad goes back to the running version, if there is one). Take the two `MapHealthChecks` calls in the
> ServiceDefaults project's `Extensions.cs` out of their `if (app.Environment.IsDevelopment())`; the paths are then public
> on the app's domains too, and by default they answer only `Healthy` or `Unhealthy`. Leaving the path out gives a TCP
> check instead, but that only proves the port is open, so for a web app mapping the path is the better choice.

## Secrets

A parameter marked `secret: true` is sent as a Caravana secret. The publisher moves every environment entry that holds it,
including one inside a connection string, out of the Compose file and into the overlay's `secrets`. Caravana stores the
value only in its [secret store](../configure/variables.md), the container receives it as an environment variable, and the
Compose file Caravana keeps has no secret value in it. A secret found anywhere else in the file (a `command`, a label) is
refused, naming the field.

A secret can also come from a [secret provider](../../secret-providers.md) such as Bella Baxter, with
`AsCaravanaProviderSecret`: the publisher then sends a reference and never the value, and Caravana reads it from the
provider when it deploys. A value that holds the parameter inside longer text is sent as a template; see
[Templates](../../secret-providers.md#templates-a-value-built-from-text-and-references).

## Volumes

Aspire names a volume with dots and a hash. Caravana's volume names allow neither, so the publisher renames each one to the
part after the hash, lowercased (`seq-data`), the same on every run, so the data survives redeploys. Renaming a volume in
the AppHost makes a new, empty volume. A volume belongs to the app that declares it, so with one app per resource it
belongs to its resource's app. See [Volumes](../configure/volumes.md).

## Tokens

The token in the AppHost is a Caravana API token (`cvat_…`).

- **A full API token** acts as the person who made it. With it the publisher creates the project and the environment
  when they do not exist, if that person may: creating a project is for admins, and adding an environment needs the
  maintain role in the project.
- **A [deploy token](ci.md#deploy-tokens)** can only deploy in one project (all of it, one environment of it, or one app
  name) and cannot create projects or environments, so create the project and environment first. It cannot stop an
  app, open a terminal, run a command or reach the settings. The person who makes it needs the maintain role where
  the apps go: the publisher sends Compose files, which needs maintain, and a deploy token has no more rights than its
  person.

For one app (`Compose`), a deploy token for the app's name is enough.

For one app per resource, use a deploy token **for the whole project**, which needs Caravana 0.27.0 or later. A token
for one app name cannot create or deploy the other apps. A token for the project reaches every app of it, also the app
of a resource you add later. Make it on the project's **Project settings**, under **Deploy token**: see
[For a whole project](ci.md#for-a-whole-project).

A token for one environment may only use the secret references (`AsCaravanaProviderSecret`) that the apps of that
environment already have. The first deploy that brings a new reference into the environment needs a token for every
environment of the project, or a maintainer's own token. The step says so when Caravana answers `403 not_allowed`. See
[A token for one environment](ci.md#a-token-for-one-environment).

**Before Caravana 0.27.0** a deploy token reaches one app name only. For one app per resource, an admin creates the
project and [invites a person](../../people.md#inviting-someone) for CI as a member with the maintain role in that
project only, and CI uses a full API token of that person. That token does everything maintain allows in the project,
such as stopping and deleting its apps, so replace it with a deploy token for the project once you run 0.27.0.

## Moving from one app to one app per resource

An AppHost that is already deployed as one app cannot change layout by changing the setting. Data and domains belong
to an app:

- A volume is kept under its app's ID and cannot be moved to another app. The new `db` app would start with an empty
  volume.
- A domain belongs to one app. While the old app has `shop.example.com`, a deploy of the new `web` app with that
  domain is refused (`409 domain_taken`).
- A backup is restored only into the app and service it came from. The backups of the old app cannot be restored into
  the new apps.

So the step refuses `AppPerResource` before it sends anything while an app with more than one service exists at the ID
the `Compose` layout uses, and names that app. A deploy token for the project cannot read an app of another project.
When the old app is in another project, such as `default`, the step cannot make this check with such a token: it says
so and goes on, and the new apps start empty beside the old one.

To move:

1. **Take the data out yourself.** Dump each database with its own tool (`pg_dump` for Postgres) and copy out what the
   volumes hold, to a place of your own.
2. **Delete the old app**, on its **Configure › Overview**, with **Delete app…**.
3. **Deploy with `Layout = CaravanaLayout.AppPerResource`.** The apps are created, and the new `web` app takes the
   domains.
4. **Load the data** into the new apps: the dump into the new `db` app, the files into the new volumes.

> [!WARNING]
> Deleting the app deletes its volumes and the data in them, and what the AppHost serves is down from then until the
> new apps run with their data. Check that the dump can be read before you delete anything.

To go back to one app, delete the per-resource apps first: their domains and volumes belong to them, and the `Compose`
deploy would make one more app beside them. The README's
[Switching from one Compose app](https://github.com/Cosmic-Chimps/aspire-hosting-caravana#switching-from-one-compose-app)
has the same steps from the AppHost's side.

## Which Caravana each feature needs

| Feature | Caravana |
| --- | --- |
| The publisher, with the `Compose` layout | 0.9.0 or later |
| `WithCaravanaScheduledRestore`, `WithCaravanaIdentity`, `WithCaravanaBellaIdentity` | 0.21.0 or later |
| `AsCaravanaProviderSecret`, when the value is the whole secret | 0.21.0 or later |
| `AsCaravanaProviderSecret`, when the secret is part of a longer value (a template) | 0.23.0 or later |
| `Layout = CaravanaLayout.AppPerResource`, `WithCaravanaSkipRedeploy` | 0.25.2 or later |
| A deploy token for a whole project | 0.27.0 or later |

An older Caravana refuses a deploy that uses a scheduled restore or an identity. For secrets from a provider and for
`AppPerResource`, the publisher reads Caravana's version before it sends anything and stops there when it is too old.
[Release notes](../../../CHANGELOG.md) has what each release added.

## Limits

- Caravana's rules for an app apply: a volume belongs to one service, service names are DNS labels, and anything Caravana
  cannot honor fails the deploy and names the field. Warnings (for example about `depends_on`)
  appear in the step's output and on the deployment.
- Images are built and pushed by Aspire, not by Caravana.
- Services reach each other as Aspire writes it, `http://<service>:<port>`, which resolves by name inside one Caravana
  app, and between the apps of one project and environment with one app per resource. Aspire's own service discovery is
  not used.
- **The AppHost is the source of truth.** Each deploy sends the whole definition, so what someone changed in the console
  for something the AppHost describes is replaced by the next deploy.
- The publisher never deletes an app, and it moves no data and no domain from one layout to the other.
- The Aspire dashboard is not deployed unless you ask for it.

## Next

- [From a Compose file](compose.md): what Caravana does with the files the publisher sends.
- [From CI](ci.md): deploy tokens, and the other ways to deploy from a pipeline.
- [Connect apps to each other](../configure/connect-apps.md): the names the apps of a project use.
- [Projects and environments](../operate/projects.md): where the apps of an AppHost live.
