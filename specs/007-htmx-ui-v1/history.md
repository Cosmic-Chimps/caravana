# 007 HTMX console v1 (branch `007-htmx-ui-v1`)

Feature 007 is
implemented on branch `007-htmx-ui-v1`: the web console, `internal/ui` calling only
`internal/service`. Pages: Apps (list, headline, activity), New app, and per app Running,
Deployments (deploy form, history with rollout progress), Configure (definition, webhook token,
delete) and Logs; `/settings` is the old `/account` (which redirects). Live updates are
server-sent events carrying only notices ("deployments changed"); the page refetches that region
from a `/parts/...` route, so everything also works as plain HTML and forms without JavaScript.
htmx and its SSE extension are vendored, not fetched at run time: `tools/ui-vendor.sh fetch`
downloads the pinned versions (`tools/ui-vendor.versions`) and verifies their checksums,
`tools/ui-vendor.sh check` verifies the committed files offline (CI runs it). The API gained
`listApps`, `createApp`, `deleteApp`, `listRecentDeployments`, `listCopies` and `getLogs`
(`api/openapi.yaml` 0.5.0), and Caravana's scoped Nomad policy gained `read-logs`. `TestLab` runs
the console steps (`cmd/caravana/console_lab_test.go`; `TestConsoleLab` runs only those, in about
a minute) before the gate steps, and the gate has a step `console-reads` that catches a missing
`read-logs`. For local work the console is at `http://127.0.0.1:7070/`. Feature 007 is merged
into `main`.
