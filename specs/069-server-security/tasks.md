# Tasks: Server security (read-only)

**Input**: `plan.md` (D1–D13), `spec.md`, `data-model.md`, `contracts/`, the designer's rulings in the task file
(`.alta/tasks/…-jmcd.md`, main checkout). Each phase ends with `go build ./... && go vet ./... && go test ./<changed
packages>` and `gofmt -l .`; the last runs the full CI list (CLAUDE.md "Commands").

## Phase A: the agent reads (US1, US2, US3)

- [x] T001 [FR-001, FR-009] Fixtures: `internal/nodeagent/testdata/security/<debian-12|debian-13|ubuntu-24.04|ubuntu-26.04>/`
  from the captures (research R2-R5; personal user names replaced by `ubuntu`/`debian`, key fingerprints shortened).
- [x] T002 [FR-001] `internal/nodeagent/security.go`: `SecurityReport` and its parts; pure parsers `parseSshdT`,
  `parseFail2banPing`, `parseFail2banStatus`, `parseFail2banJail`, `parseProcNet` (tcp/udp, v4/v6, states 0A/07),
  `parseIPAddrShow`, `parseUfwVerbose`, `parseJournalLogins` (D6 rules, `now` given). `security_test.go`: tables on every
  system's fixtures plus odd lines (a `MESSAGE` byte array, `UNKNOWN`, IPv4-mapped IPv6, an app profile in ufw, a range,
  a jail with no bans, 60 bans).
- [x] T003 [FR-001, FR-002, FR-003] `Agent.securityRead` (each part on its own, D1-D6, the process walk of `/proc/<pid>/fd`
  under `a.path`, the non-systemd holder), `Agent.security(ctx)` (the 5-minute cadence, `security.json` 0600, the
  version check) and `Report.Security` (`omitempty`); `Report` calls it. Tests with a fake root and the fake runner:
  the cadence, a part failing, not installed (Fail2ban, ufw, sshd), the caps.

## Phase B: the console understands (US4, US5, US6)

- [x] T004 [FR-003, FR-005] `internal/service/serversecurity.go`: `NodeSecurity` (lenient decode), `checkSecurity`,
  `serverSecurityState` (note, forget, reason); `NodeReport.Security`; `NodeSync` notes and drops it before storing;
  `RemoveServer` forgets. Tests: each check, drop with a log line and the sync going on, the reasons.
- [x] T005 [FR-004] `classifySocket`, `firewallVerdict`, `passwordLogin`, `rootLoginWord`, the published ports of copies
  on the node; `Service.ServerSecurity(ctx, name)` and `ServerSecurityView`. Table tests.
- [x] T006 [FR-006] Needs-you: `AttentionSSHPasswordLogin` (`server_ssh_password_login`), `AttentionServerPortOpen`
  (`server_port_open`) in `attention.go` and `AttentionKinds`; judged in `attention_servers.go` from the state only, not
  judged without a block; words in `sentenceparts.go` (`ProblemParts`) per designer R-needs-you; the notifier's,
  activity's, UI's and API's server cases. Tests incl. `TestEveryKindSaysTheSameWordsEverywhere`, a sentinel address that
  appears in no item, event or log line.

## Phase C: the API (US5)

- [x] T007 [FR-007] `api/openapi.yaml` 0.92.0: `GET /v1/servers/{name}/security`, `ServerSecurity`, the two kinds;
  `internal/api` handler; `accessRules` `admin()`; not in `scopeRules`. Tests: a real agent join and sync with a block
  (like `host_io_test.go`), members and deploy tokens refused, the contract test, no address in the log.

## Phase D: the console (US1-US4, US6)

- [x] T008 [FR-008] The page or section the designer ruled (R-placement), built from `service.ServerSecurity` with the
  rulings' words; its routes in `consoleAccess` (`admin()`), the parity table if console-only; `tools/ui-css.sh build`
  only if a class was added. Tests: known data, each reason, each Fail2ban and firewall state, a part's error, the
  published row, no form or button, a member refused.
- [x] T009 Lab: `cmd/caravana` console step `console-ops-security` (the lab's unmanaged node: the reason sentence, and an
  app with a published port deployed by the step listed as published by it).

## Phase E: records and gates

- [x] T010 `deploy/dev/install-test.sh` `check_security` and `ONLY=security`; shellcheck.
- [x] T011 `changelog.d/069-server-security.md`; `specs/069-server-security/history.md`; CLAUDE.md feature line.
- [ ] T012 Runs: the lab step (lab lock), `ONLY=security` install-test on Debian and Ubuntu, the CI list with
  `go test -race` on the changed packages (`internal/ui` with `-timeout 40m`).
