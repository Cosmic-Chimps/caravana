### Added
- **A remote command line for CI and scripts.** `caravana apps`, `app`, `deploy`, `redeploy`, `wait`, `logs`,
  `promote` and `status` call the API with a token (`CARAVANA_URL` and `CARAVANA_TOKEN`), so a Bitbucket
  Pipelines or GitLab CI job can run `caravana deploy web --image web=ghcr.io/acme/web:$COMMIT --wait` and fail
  when the deployment does not become healthy. A deploy sends the CI run's commit, branch and link, from the
  variables of GitHub Actions, GitLab CI or Bitbucket Pipelines. See [The remote CLI](docs/cli.md).

### Fixed
- **An app checked over TCP can be deployed back as it reads.** `getApp` left out a service's empty health
  check (`"health": {}`, which Compose gives a service with ports and no health check in the overlay), so sending the app back
  with a new image, as `caravana mcp`'s `deploy_image` and CI scripts do, was refused for want of a health check.
