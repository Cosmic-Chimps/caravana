# Implementation Plan: Server security (read-only)

**Spec**: [spec.md](./spec.md) · **Tasks**: [tasks.md](./tasks.md) · **Research**: [research.md](./research.md) ·
**Data model**: [data-model.md](./data-model.md) · **Contracts**: [agent](./contracts/agent.md), [api](./contracts/api.md) ·
**Quickstart**: [quickstart.md](./quickstart.md)

## Summary

The node agent (031) reads, at most every 5 minutes, sshd's effective settings (`sshd -T`), Fail2ban
(`fail2ban-client`), the sockets bound to public addresses (`/proc/net/*` and `/proc/<pid>/fd`), the firewall
(`ufw status verbose`) and the SSH messages of the journal (`journalctl -o json`), keeps the read in
`/etc/caravana-node/security.json` and sends it in every sync as an optional `security` block. The console checks the
block, keeps each server's last one in memory (never SQLite), and words it: `service.ServerSecurity` classifies each
socket (Caravana's own, Docker, Other), adds the published ports (041) of the copies running on that server, says whether
the firewall lets each in, and judges two needs-you kinds, `server_ssh_password_login` and `server_port_open`. The API
gains `GET /v1/servers/{name}/security` (**0.92.0**), the console the page the designer ruled (task file, R-placement).
No new Go module, no runtime dependency, no migration, constitution unchanged.

## Technical context

Go 1.27, standard library only (`encoding/json`, `os`, `strconv`, `net/netip`). The agent runs as root under
`caravana-node.service` (oneshot, every 30 s, `TimeoutStartSec=5min`); all host access goes through `Agent.Root`
(files) and `Agent.Runner` (programs), so tests use a temporary root and the fake runner. Supported systems: Debian 12
and 13, Ubuntu 24.04 and 26.04 (`docs/history/supported-systems.md`).

## Decisions

- **D1 Read rarely, send always.** `Agent.securityRead` runs when `security.json` is missing, unreadable, or older than
  5 minutes (`securityReadEvery`), or its agent version differs; it writes the file (root, 0600, in the agent's 0700
  folder) and the report carries the file's block on every sync. A read that fails as a whole (the file can't be written)
  still goes in that sync's report. Each of the five parts is read on its own; a part that fails has an `error`
  (`clean`ed, at most 200 bytes, never a program's full output) and the others still fill.
- **D2 sshd.** `/usr/sbin/sshd -T` (no `-C`; spec decision 7). Parsed keys: `port` (several), `passwordauthentication`,
  `kbdinteractiveauthentication`, `usepam`, `permitrootlogin`, `maxauthtries`, `pubkeyauthentication`. A missing
  `/usr/sbin/sshd` is `installed: false`. Values are passed as read (lowercase words); the console decides.
- **D3 Fail2ban.** Installed when `/usr/bin/fail2ban-client` exists under the root. `fail2ban-client ping` answering
  `pong` is running. Then `fail2ban-client status` for the jail list and `fail2ban-client status <jail>` per jail (at
  most 16; a jail name is checked against `^[A-Za-z0-9_.@-]{1,64}$` before it becomes an argument). Per jail: currently
  failed, total failed, currently banned, total banned, the banned list (at most 50, each parsed with `netip.ParseAddr`
  or `ParsePrefix`, the rest counted).
- **D4 Sockets.** `/proc/net/tcp` and `tcp6` (state `0A`, LISTEN) and `udp` and `udp6` (state `07`, with a local
  port). Public: the wildcard (`0.0.0.0`, `::`) or an address of the default route's interface (`State.PublicInterface`,
  else `defaultRouteInterface`; its addresses from `ip -o addr show dev <iface>`). IPv4-mapped IPv6 is unmapped.
  The process: a walk of `/proc/<pid>/fd/*` links `socket:[inode]` for the inodes of the public sockets, `comm` of the
  owner; when several processes hold it (socket activation), the first that isn't `systemd`. Inode 0 or no owner (a
  kernel socket: WireGuard) is `""`. Duplicates (same proto, address, port) are one; at most 64, sorted by port.
- **D5 Firewall.** `/usr/sbin/ufw` missing is `installed: false`. `ufw status verbose`: `Status: active|inactive`,
  `Default: <x> (incoming)`, and the rules whose action is `ALLOW IN` (or `ALLOW`): `to` split into ports
  (`22`, `80,443`, `60000:61000`, or any) / protocol / `on <iface>`, and `from` (`Anywhere` or an address/prefix);
  `(v6)` marks the IPv6 twin. App-profile names in parentheses are dropped (verbose prints the ports). At most 64 rules.
- **D6 Logins.** `journalctl SYSLOG_IDENTIFIER=sshd SYSLOG_IDENTIFIER=sshd-session SYSLOG_IDENTIFIER=sshd-auth
  --since=-7d -r -n 20000 -o json --output-fields=MESSAGE --no-pager -q` (research R3). `MESSAGE` may be a byte
  array (non-UTF-8); `__REALTIME_TIMESTAMP` is microseconds. Accepted: `Accepted <method> for <user> from <addr> port
  <p>`; the newest 10 kept. Failed (spec decision 4): a connection (address, port) with `Invalid user`, `Failed
  <method> for`, or `Connection closed by|Disconnected from authenticating user … [preauth]`, and no `Accepted`, in the
  last 24 hours; counted, and the top 5 addresses by count (ties by address). `UNKNOWN` (a connection over a socket
  with no address) is kept as `unknown`. `truncated` when 20,000 lines were read and the oldest is younger than 7 days.
  A user name is cut to 64 bytes of printable text.
- **D7 Console: in memory.** `serverSecurityState` (like `hostIOState`): per server index, the last block, when it
  came, and whether the last sync had one. `NodeSync` notes it and sets `report.Security = nil` before storing the
  report. `RemoveServer` forgets. Reasons: `no_agent`, `agent_too_old`, `waiting` (no block since the console started). Stale
  (no sync for more than 15 minutes, designer R9) is not a reason: the view keeps the last reading and says since when.
- **D8 Console: checks.** `checkSecurity` (pure, like `checkIO`): sizes of D1-D6, addresses parse, ports 1-65535,
  `readAt` within 10 minutes of the console's clock or older (a read up to 1 hour old is fine; older is `stale`), texts
  printable and bounded. A block that fails is dropped with one log line naming why (never its text); it never fails the
  sync. An undecodable block is marked invalid (lenient `UnmarshalJSON`).
- **D9 Console: meaning.** `service.ServerSecurity(ctx, name)` builds the view: SSH with `PasswordLogin` (D2 rule),
  root login in words, the Fail2ban state; each socket's kind by `classifySocket` (pure): `ssh` (a port of sshd's, an
  sshd/sshd-session/systemd process), `traefik` (80 or 443, `traefik`), `wireguard` (udp `mesh.Port`), `nomad`,
  `caravana` (`caravana`, `caravana-node`), `docker` (`docker-proxy`), else `other`; published ports from
  `deployer.AllCopies` (running copies on this node) and the stored apps' `Port.Published`, kind `published` with app
  and service. Firewall verdict per row by `firewallVerdict` (pure): `bypassed` for docker and published (DNAT before
  ufw, 041 research R2), `no_firewall` when ufw is missing or inactive, `allowed` when an `ALLOW IN` rule from
  `Anywhere` on no interface or on the default route's interface covers the port and protocol (or the default incoming is
  allow), else `blocked`, or `unknown` when the agent cut the rule list (review, must 1). WireGuard is a udp socket on
  `mesh.Port` that no process holds. A row
  is open when its verdict isn't `blocked`.
- **D10 Needs-you.** In `attention_servers.go`, from the in-memory state only: `server_ssh_password_login` when
  `PasswordLogin`; `server_port_open` when an `other` or `docker` row is open, except the DHCP clients (`68/udp`,
  `546/udp`), with the ports (at most 5 named, then a count) and process names, no address. Level warning. Key
  `kind|||<server>`. Judged from the last block held, also when it is stale (designer's decision: kept until a fresh
  reading clears them); not judged (`judged`) for a server without a block, so a console restart neither opens nor
  resolves them. Words in `sentenceparts.go` (designer R-needs-you), and the kinds join `AttentionKinds`, the notifier's
  and the activity's server cases, the UI's and the API's server-item handling.
- **D11 API.** `GET /v1/servers/{name}/security`, schema `ServerSecurity` ([contracts/api.md](./contracts/api.md)),
  `Cache-Control: no-store`; rule `admin()` in `accessRules`; not in `scopeRules` (deploy tokens refused); 0.92.0.
  The two kinds join the `AttentionKind` enum.
- **D12 Console page.** Designer rulings R1-R33 (task file): its own page `GET /ops/servers/{name}/ssh-and-ports`
  ("SSH and open ports", not "Security": Operator › Security is the image scanner), sections Open ports, SSH,
  Fail2ban, Logins over SSH; a line on the server page linking it (R4); the two items as banners on the server page
  (R29), none on the sub-page. Built from `service.ServerSecurity` only; new `cv-ssh…` table classes and a sans value
  modifier of `cv-spacerow` (`tools/ui-css.sh build`), recorded in DESIGN.md (R32). No button or form but the Copy
  buttons of `cv-cmd`. Routes get `admin()` in `consoleAccess`; the needs-you action "Open SSH and ports".
- **D13 Logging and privacy.** The agent prints nothing of the block. The console logs only reasons. Addresses and
  user names appear only in the page and the API answer for owners and admins.

## Constitution Check

- **I Small**: no module, no service, no runtime dependency. `ufw`, `iproute2`, `openssh-server` and `systemd` are on
  every supported system (the installer installs ufw); Fail2ban is read only when present. ✓
- **II One model**: no change to `app.App` or the translator; published ports are read from the stored model. ✓
- **III Deploys**: untouched. ✓
- **IV Fail loudly**: every part that can't be read says so on its own; a dropped block is logged with its reason;
  nothing unknown is shown as "off" or "none". ✓
- **V API-first**: the page and `GET /v1/servers/{name}/security` read the same `service.ServerSecurity`;
  `api/openapi.yaml` 0.92.0 changes in the same commit as the route. ✓
- **VI Nomad-native**: Nomad is read only for the copies on the node (existing `AllCopies`). ✓
- **VII Secure by default**: read-only; the agent takes nothing from the console for this (no command, path or jail
  name comes from it); addresses stay in memory and reach owners and admins only; no secret is read. ✓
- **VIII Plain Go**: pure parsers with table tests on real captured output per supported system
  (`internal/nodeagent/testdata/security/<system>/`); errors returned. ✓
- Governance: the maintainer asked for this task on 2026-12-12 (it was in `later`); the read half only.

## Complexity tracking

None.

## Tests

Agent: each parser on fixtures from every supported system (D2-D6) and odd lines; `securityRead` with a fake root
(cadence, a part failing, the file written 0600). Service: `checkSecurity`, `classifySocket`, `firewallVerdict`,
`PasswordLogin`, the state's reasons, the two kinds (and not judged without a block), `ProblemParts` words through
`TestEveryKindSaysTheSameWordsEverywhere`, no address in any item or log (sentinel address). API: the route through a
real agent join (like `host_io_test.go`), the role walk, members and deploy tokens refused, the contract. UI: the page
for known data and each reason, operators only. Lab: a `TestConsoleLab` step on the lab's unmanaged node (the reason,
and an app's published port listed from Caravana's records). `deploy/dev/install-test.sh` `check_security`
(`ONLY=security`) on Debian and Ubuntu: the API answer has real sshd, socket, firewall and login facts.
