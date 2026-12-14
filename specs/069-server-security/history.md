# 069 Server security (branch `alta/fiery-halo-2rjf`)

Feature 069 (`specs/069-server-security`, task `jmcd`, "32 · A server security page"): the read half. Each server's node agent reads, every 5
minutes, how sshd is set, what Fail2ban holds, which sockets listen on a public address, what ufw lets in and who logged in over SSH; the console
words it on a page of its own (`/ops/servers/{name}/ssh-and-ports`), in `GET /v1/servers/{name}/security` and in two needs-you kinds. Changing
anything on the server is the later half. `plan.md` D1-D13 are the decisions; the designer's rulings R1-R33 are in the task file. API 0.92.0, no
migration, no new module, no new runtime dependency, constitution unchanged.

## What was built

- **The agent** (`internal/nodeagent/security.go`): `Report.Security *SecurityReport` (`security`, `omitempty`). Each part is read on its own and has its
  own `error`; the read is kept in `/etc/caravana-node/security.json` (0600) and goes in every sync, read again when the file is missing, unreadable, five
  minutes old or from another agent version. Parsers are pure and have table tests on output captured on all four systems
  (`testdata/security/<system>/`): `parseSshdT`, `parseFail2ban*`, `parseProcNet`, `parseIPAddrShow`, `parseUfwVerbose`, `parseJournalLogins`. The
  socket owners come from a walk of `/proc/<pid>/fd` under the agent's root.
- **The console** (`internal/service/serversecurity.go`): `NodeSecurity` decodes leniently, `checkSecurity` drops a block with one log line that names
  the reason and never its text, and `serverSecurityState` keeps the newest block per server in memory (never SQLite, the stored report, a log line, the
  audit log or a self-backup; after a restart a server waits for its next sync). `Service.ServerSecurity` is the one view the page and the API draw:
  each socket's kind (`classifySocket`), the firewall's verdict per row (`firewallVerdict`: allowed, blocked, bypassed, no_firewall, unknown), the ports
  apps publish from Nomad's copies and the stored services (041), password login, Fail2ban and firewall states, the reasons (`no_agent`,
  `agent_too_old`, `waiting`) and `Stale` (15 minutes). Rows come in the page's order (R16).
- **Needs-you**: `server_ssh_password_login` and `server_port_open` (warning), judged from the state held (also a stale one, until a fresh reading clears
  them), not judged for a server with no block so a restart neither opens nor resolves them; words in `ProblemParts` only, no address.
- **The page** (`internal/ui/opsssh.go`, `templates/opsssh.html`, the `cv-ssh…` classes in `internal/ui/style/input.css`): four sections (Open ports, SSH,
  Fail2ban, Logins over SSH), built by the pure `sshViewOf` from `service.ServerSecurityView` alone. Read-only: no form, no post; the only controls are a
  jail's `<details>` and the Copy buttons of `cv-cmd`. The server page has the line under its facts (R4) and draws the two items as banners through
  `hostItemsFor`; the page itself draws no banner. `GET /ops/servers/{kind}/{rest}` already caught the path, so `showServerSub` dispatches
  `ssh-and-ports` and no route or access rule was added (the `consoleAccess` entry covers it; `TestSSHPageIsReadOnly` checks a member gets 403). The
  page asks for nothing live: a reload shows a newer reading ("Last read 3 min ago" is the time of the reading, which moves every 5 minutes).
- **Tests**: `internal/ui/opsssh_test.go` (the words of R6-R9, R11, R17, R18, R21, R24, R25, R26-R27 through the server page's banners, every mark, the
  order of the rows, a 39-character IPv6 address in Listens on, the ban list, From and the failed list, no form or post, a member refused, the sentinel
  `203.0.113.77` in no needs-you sentence), `cmd/caravana/console_ops_security_test.go` (lab step `console-ops-security`, below), and
  `deploy/dev/install-test.sh` `check_security` (`ONLY=security`).

## Decisions and deviations from the designer's rulings

- With a reason (R6-R8) the page still lists the ports apps publish on the server, under the reason line: the console knows them from Nomad without an
  agent, and the lab's unmanaged node can show one. A sockets part with an error lists every row read since the follow-up wtkz below.
- Not in the rulings, added as one line each: the firewall couldn't be read (idle line above the table, Firewall column "unknown"); sshd isn't
  installed (idle line); the agent found no socket on a public address; Nomad couldn't be read so published ports aren't listed (a `cv-note`); a stale
  notice past two hours says hours or days instead of "142 minutes"; the SSH row's mark has "needs you: " for screen readers; a `cv-note` under the SSH
  rows that settings inside a `Match` block aren't seen (spec decision 7 says the page says so).
- Not drawn: the logins' `truncated` flag (20,000 lines read and the oldest younger than 7 days); the API carries it.
- `jsonq` (the script's own python helper) is used in `check_security`, not `jq`.

## Facts found

- **sshd's process and logs.** Ubuntu 26.04 (OpenSSH 10.2) is socket-activated: port 22 is held by `systemd` as well as `sshd`, and a unit runs per connection
  (`sshd@…service`), so `journalctl -u ssh` has no login lines. OpenSSH 9.8+ logs them as `sshd-session`, 10 adds `sshd-auth`; Ubuntu 24.04 and Debian 12
  log `sshd`, Debian 13 `sshd-session`. The agent reads by `SYSLOG_IDENTIFIER`; `classifySocket` takes `systemd` on sshd's own ports as SSH.
- **`PermitRootLogin`.** `sshd -T` prints the old `without-password` on Debian 12 and 13 and Ubuntu 24.04, `prohibit-password` on 26.04: both are "with a
  key only" (`rootLoginWord`). The page's note names `prohibit-password`.
- **ufw pads its columns** with spaces to the widest cell and prints app profiles in parentheses (`22/tcp (OpenSSH)`, `22/tcp (OpenSSH (v6))`), ranges
  (`60000:61000/udp`), `Anywhere on lo` and `(v6)` twins; the parser reads the three columns by a regular expression and drops the profile names.
- **Debian listens for LLMNR (5355) and mDNS (5353)** through `systemd-resolve` on a wildcard address (TCP and UDP, IPv4 and IPv6); with ufw's default deny
  they are blocked, but with the firewall off they are `server_port_open` rows ("Not Caravana's or an app's"). The DHCP client's `68/udp` and `546/udp`
  are bound to the interface address and are never an item.
- **WireGuard's mesh socket is a kernel socket**: `51820/udp` has no `/proc/<pid>/fd` owner, so its process is empty and it is told by the port.
- **`UNKNOWN` over Lima.** Lima forwards SSH over a vsock, so an accepted login reads `from UNKNOWN port 65535`; it is kept as `unknown`. Failed attempts
  made from inside the VM to its own address have the address (`Invalid user baduser from 192.168.5.15`).
- **With key-only login a failed key logs no `Failed` line**, only `Connection closed by authenticating user … [preauth]`; a failed attempt is one
  connection (address and port) with any of the three lines and no `Accepted` (spec decision 4).
- **`/var/log/auth.log` is missing on Debian 12 and 13** cloud images, which is why the journal is read.
- **The lab's node is unmanaged**, so a lab step can only show `no_agent` and the ports an app publishes; the agent's facts are checked by
  `install-test.sh`.

## Lab and install-test results

- `TestConsoleLab` step `console-ops-security` (the unmanaged node: R6's sentence, the published port of an app the step deploys listed as published by it,
  going around the firewall; the API's `no_agent` answer with the same port; the server page's line with no link): **passed** 2026-12-12 (24 s).
- `deploy/dev/install-test.sh` with `ONLY=security`: **passed** 2026-12-12 on `debian-12` and `ubuntu-24.04` (about 4 minutes each). On both: 22/tcp
  `ssh` allowed, 80/tcp and 443/tcp `traefik` allowed, 51820/udp `wireguard` allowed (WireGuard's kernel socket: no owner, told by its port), 68/udp
  (DHCP client) and 5353/udp (mDNS) `other` blocked, and on Debian 5355/tcp and udp (LLMNR) `other` blocked; sshd known, password login off, root
  login `keys_only`, 6 tries, key login on, port 22; ufw active; Fail2ban `not_installed`; the check's two failed logins counted (2), three accepted.
  Not run on `ubuntu-26.04` and `debian-13`: their parsers are covered by the fixtures captured on fresh VMs of both (and the lab, 26.04).
- The full `install-test.sh` runs `check_security` after `check_host_io` since the follow-up below.

## Follow-up: the review's and the docs run's gaps (task smkj, 2026-12-12)

- **A cut ports list says so.** The view and the API carry the agent's `sockets.truncated` as `portsTruncated` (API 0.92.0, folded in before it was pushed), and the page
  draws "The server has more open ports than the agent reads, so some aren't listed." with the idle mark above the table, after the
  firewall's line (designer R4, R5). No number: the agent's limit counts sockets, a row is a port and protocol.
- **A jail the agent couldn't read.** The agent keeps the first error of its jails and sends the ones it read. The state line then drops
  its count ("Fail2ban is running."), a line says "The agent couldn't read every jail on its last reading, so some aren't listed." and
  the agent's text follows as "The agent's error: `…`" (R6-R8). No jail read at all stays R10's one line.
- **The needs-you items' time is the reading's** `readAt`, not the time the list is drawn, and never later than now (an agent's `readAt` may be up to 10 minutes ahead; review).
- **Two sentences.** The fix says to create `/etc/ssh/sshd_config.d/00-caravana.conf` with the line(s) (R1, R2): the installer writes no
  file there, and the `00-` name is what makes sshd read it before `50-cloud-init.conf`. The waiting state says "It comes with the
  agent's next report." (R3): after a console restart the reading comes within about 30 s.
- **install-test, 2026-12-12**: the full run on `debian-13` (with `check_security` after `check_host_io`) **passed**: 22/tcp `ssh`,
  80 and 443/tcp `traefik`, 51820/udp `wireguard` allowed; 68/udp, 5353/udp and 5355/tcp+udp `other` blocked; sshd known, password login
  off, root `keys_only`; ufw active; Fail2ban `not_installed`; 2 failed logins. `ONLY=security` on `ubuntu-26.04` **passed** (the same,
  without 5355). The four images have now each passed the check.
- Left to the maintainer (designer): whether the fully unreadable Fail2ban line and the ports couldn't-read line should show the agent's
  error too (decided in wtkz below: yes); that the change half writes exactly `00-caravana.conf`.

## Follow-up: a partly read ports list, and the agent's error on every unread part (task wtkz, 2026-12-14)

- **The ports the agent read are listed.** The agent sends the sockets it could read with its error (one `/proc/net` file or
  `ip addr` failing). The page used to draw "The agent couldn't read the open ports on its last reading." and drop them, listing
  only the ports apps publish. It now lists every row, under the idle line "The agent couldn't read every open port on its last
  reading, so some may not be listed." (designer W1, W2). "may": a file the agent couldn't read may have held no public socket.
  With an error and no socket read the line is the same (W5): the console can't tell that from nothing read at all, and the
  agent's error tells them apart. "The agent found nothing listening" never shows with an error (W6).
- **Order** (W4): the firewall's line, the cut-list line, then the unread line and its note, then the table.
- **The firewall's unread line too** (task z82j, designer F1-F9, the maintainer said yes on 2026-12-14): "The agent couldn't read
  the firewall (`ufw`), so what it lets in isn't known." is drawn through `ssh-unread` (`sshPorts.Unread`) with the agent's error
  under it; the order is now firewall line, its note, cut line, partly read line, its note, table (F3, replacing W4), two notes
  when both fail. `.cv-sshnote + .cv-sshline` takes no top padding, so a line under a note sits as one under a line (F4). Tests:
  `TestSSHPageShowsTheFirewallsError`, `TestSSHViewFirewallLines`.
- **The agent's error under every unread line** (W3, W7, W8; the maintainer said yes on 2026-12-14): Open ports, Fail2ban (fully
  or partly read), SSH and Logins draw "The agent's error: `…`" under their line, one way: the `ssh-unread` partial takes an
  `sshUnread` (the line and the error), and Fail2ban's partly read line moved into it. "`sshd` isn't installed" has no error.
  In SSH's space panel the note keeps only the mark's indent (`.cv-spacepanel > .cv-sshnote`).
- **Tests**: `TestSSHPageListsAPartlyReadPortsList`, `TestSSHPageShowsTheAgentsErrorOnUnreadSections`, and
  `TestSSHViewSaysWhichPartIsUnread` / `TestSSHPageSaysAJailWasntRead` changed for the new lines and notes.
- Left to the reviewer (designer): whether a partly read ports list should soften a needs-you item built from the agent's sockets
  (service logic, unchanged here).
