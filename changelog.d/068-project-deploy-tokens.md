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
