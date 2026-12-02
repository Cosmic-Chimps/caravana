# The remote CLI (branch `alta/rapid-cardamom-fs2x`)

The remote CLI (CodeAlta task `jpb5`, worktree branch `alta/rapid-cardamom-fs2x`): `caravana apps|app|deploy|redeploy|wait|logs|promote|status`
call only the public API with a token, for CI that isn't GitHub Actions and for scripts. No API, migration, module or policy change. Operator doc:
`docs/cli.md` (with Bitbucket Pipelines and GitLab CI examples).
- `internal/apiclient` is the client `caravana mcp` had in `internal/mcpserver` (`Client`, `Call`, `Reply`, `Operation` and the operations table,
  `Error`, `Stream` for an event stream with no overall timeout and a 30 s header limit, `ConfigFromEnv`/`CheckURL`/`ReadToken`, `WithImage`,
  `IfMatchHeader`); `apiclient/apitest` is the fake API and the contract check both users' tests share. `internal/cli` (`Run(ctx, args, Env)`) holds
  the commands; both packages' `TestImports` allow only `internal/app` (and, for cli and mcpserver, `internal/apiclient`).
- Same settings as `caravana mcp` (`CARAVANA_URL`, one of `CARAVANA_TOKEN` and `CARAVANA_TOKEN_FILE`, never a flag). `--json` prints the answer as it came
  (the token replaced if a server echoed it), with `--wait`/`wait` the last deployment read; progress and warnings go to stderr. Exit codes: 0 worked
  (a wait: healthy), 1 refused, failed or not healthy, 2 usage or settings. Every command has `-h`; flags may follow the positional arguments.
- `deploy --image [service=]image` reads the app, replaces the images (`WithImage` keeps unknown members) and deploys with a quoted `If-Match`, once
  more on 412; `--compose file [--overlay services.json] [--name]` posts `deployCompose`. `--wait` (also on `redeploy` and `promote`) polls `getDeployment`
  every `cli.PollInterval` (5 s) until a final status; `wait` without a deployment takes `listDeployments?limit=1`; `logs --follow` reads the SSE stream.
- Origin: deploy, redeploy and promote send `Caravana-Origin-*` from GitHub Actions, GitLab CI or Bitbucket Pipelines variables (`--no-origin` stops it); a part
  `app.Origin.Validate` refuses is dropped with one stderr line. `redeploy --version` (`redeployDeployment`) sends none: the contract declares none there.
- A deploy token reaches `app`, `deploy`, `redeploy` (no `--version`), `wait` and `promote`; the rest needs a full token. `apps` shows the state from
  `listApps`; `app` has no state since `getApp` has no status.
- Tests: `internal/apiclient` and `internal/cli` against `apitest.Fake`, including a contract test that every request is an operation of
  `api/openapi.yaml` with declared parameters, headers and a body that matches.
