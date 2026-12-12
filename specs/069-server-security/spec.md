# Feature Specification: Server security (read-only)

**Feature Branch**: `alta/fiery-halo-2rjf` (task `jmcd`) · **Created**: 2026-12-12 · **Status**: Draft · **Plan**: [plan.md](./plan.md) · **Tasks**: [tasks.md](./tasks.md)

**Input**: Task `jmcd` (32 · A server security page: Fail2ban, SSH settings and open ports), asked for by the maintainer on
2026-12-12: the read half only. "Read-only first, like Updates."

## Why

The owner of a budget VM rarely checks how SSH is set, whether Fail2ban runs, or what listens on the public internet.
Bots try SSH passwords on every public address all day; a database bound to `0.0.0.0` by a hand-run container is the
classic leak. Caravana's node agent already runs as root on every managed server (031) and reports what the console
can't read itself (045's space, 055's I/O). This feature has it read the server's security facts and the console show
them per server, with a needs-you item for the two that matter most: password login on, and a port open to the internet
that is neither Caravana's own nor an app's published port.

## User stories

### US1 (P1): see how SSH is set and whether Fail2ban guards it
An operator opens a managed server in **Operator › Servers** and sees its SSH settings as sshd applies them (not as the
files say): password login on or off, root login (allowed, keys only, off), the most tries per connection, the port(s),
key login. Beside them, Fail2ban: not installed, installed and not running, or running with its jails; per jail the
addresses banned now (capped), how many are banned and failed now and in total.

**Acceptance**: on a server installed by Caravana's installer, the section shows the image's real sshd settings and
"Fail2ban isn't installed" within about five minutes of the agent's first report; on a server with Fail2ban running and
an `sshd` jail, it shows the jail and its banned addresses.

### US2 (P1): see what is open to the internet, and why
The operator sees every port the server listens on from the internet: sockets bound to all addresses or to the address
of the interface of the default route, with their protocol, port and process. Each is marked as **Caravana's own** (SSH,
Traefik on 80 and 443, WireGuard's mesh port, Nomad, Caravana), **Docker** (published by a container outside Caravana,
which goes around the firewall), or **Other**; and the published ports of apps (041) running on the server are listed
with the app and service that publish them, explained: a published port is open while its copy runs, whatever the
firewall says. For each socket the page says whether the firewall lets the internet in, and the firewall's own state
(on or off).

**Acceptance**: on an installed server, SSH (22), and on the first server Traefik (80, 443), and WireGuard (51820/udp)
are listed as Caravana's own and let in; an app with a published port running there is listed by name; a process that
listens on `0.0.0.0:5432` is listed as Other.

### US3 (P2): see who logged in, and how often someone tried
The operator sees the last successful SSH logins (up to 10, in the last 7 days: when, user, method, from which address)
and the failed attempts of the last 24 hours (how many, and the five addresses that tried most, with their counts).

**Acceptance**: after a login and a few failed attempts on the server, the next read lists them; the addresses are on the
operator's page and API answer only.

### US4 (P1): be told when it matters
Two new needs-you kinds, per server, on the needs-you list, the server page and in notifications (018): **password login
is on** for SSH, and **a port is open to the internet** that is not Caravana's own and not an app's published port (Other or
Docker, and the firewall lets it in or Docker goes around it). Neither carries an address.

**Acceptance**: turning `PasswordAuthentication yes` on a server raises the first item within about five minutes; a
container run by hand with `-p 5432:5432` raises the second; undoing either clears it.

### US5 (P2): read it through the API
`GET /v1/servers/{name}/security` answers the same facts the page shows (constitution V), for owners and admins only.

### US6 (P2): know why there is nothing
A server whose facts can't be shown says why in one sentence, never an empty or zeroed section: a node Caravana doesn't
manage (the lab's) has no agent; an older agent doesn't read security (run the installer again); an agent that stopped
reporting for more than 15 minutes shows its last reading under a line saying so; a console that just started waits for the agent's next report. Each part the agent
couldn't read (sshd, Fail2ban, sockets, the journal, the firewall) says so on its own and the others still show.

## Requirements

- **FR-001** The agent reads, as root, with programs every supported system has (Debian 12 and 13, Ubuntu 24.04 and
  26.04) and no new runtime dependency or Go module:
  - sshd's effective settings (`sshd -T`): password authentication, keyboard-interactive authentication, PAM, root
    login, max auth tries, public-key authentication, the ports;
  - Fail2ban (`fail2ban-client`): installed or not, running or not, its jails and per jail the counts and the banned
    addresses;
  - the listening TCP sockets and bound UDP sockets (`/proc/net/{tcp,tcp6,udp,udp6}` and the owning process from
    `/proc/<pid>/fd` and `/proc/<pid>/comm`), and the addresses of the interface of the default route;
  - the firewall (`ufw status`): active or not, and the rules that let traffic in from anywhere;
  - SSH logins from the journal (`journalctl`, the messages of sshd, sshd-session and sshd-auth), newest first, in the
    last 7 days, at most 20,000 lines.
- **FR-002** The agent reads these at most every 5 minutes, keeps its last read on the server, and sends it in every
  report as an optional block. A report without the block (an older agent) is accepted. A console older than 069 refuses a sync that carries it (`unknown_field`, as for every earlier report block), so agents must not be newer than the console; a rollback of the console needs the installer of the same version on every server.
- **FR-003** Each part is bounded: at most 64 sockets, 16 jails, 50 banned addresses per jail (with the total), 10
  successful logins, 5 top failed addresses, 64 firewall rules; texts are cut to their limits. A block the console can't
  use is dropped with a log line naming why, never failing the sync.
- **FR-004** The agent sends only the sockets bound to the wildcard address or to an address of the default route's
  interface, with that interface and its addresses. The console decides what the facts mean: which sockets are
  Caravana's own, which ports are published by which app (from Caravana's own records of copies on that server), whether
  the firewall lets each in, and whether password login is on (password authentication on, or keyboard-interactive on
  with PAM).
- **FR-005** The console keeps each server's last block in memory only: no login or banned address is written to
  SQLite, a log line, the audit log, a notification, a self-backup or an export.
- **FR-006** Two needs-you kinds, `server_ssh_password_login` and `server_port_open`, with their words in
  `service.ProblemParts`, judged only for servers whose block the console holds, at warning level.
- **FR-007** `GET /v1/servers/{name}/security` (owner and admin, refused to members and deploy tokens), `Cache-Control:
  no-store`; `api/openapi.yaml` describes it and moves to 0.92.0. The console's page is owner and admin only too.
- **FR-008** Nothing on the page or in the API changes anything on the server: no button, no form.
- **FR-009** Every parser has table tests with real output captured on each supported system.

## Decisions (confirmed by the maintainer, 2026-12-12)

The spec flow ran without stopping; each open question took the recommended answer, and the review raised six more.
The maintainer confirmed all of them as built on 2026-12-12.

1. **Read every 5 minutes, kept on the server, sent with every sync.** Reading every 30 s would start `fail2ban-client`
   (Python) and read the journal twice a minute on a 2 GB VM; once a read is kept, a console restart gets it back with
   the next sync (30 s). The page says when the facts were read.
2. **In memory on the console, like 055's I/O counters.** Login and banned addresses never reach SQLite or a self-backup.
   The cost: for up to 30 s after a console restart the section says it waits for the next report, and the two needs-you
   kinds aren't judged (not opened, not resolved) for that server meanwhile.
3. **The journal only, not `/var/log/auth.log`.** All four supported systems keep sshd's messages in the journal; only
   Ubuntu's rsyslog also writes `auth.log`. Read by identifier (sshd, sshd-session, sshd-auth), because OpenSSH 9.8+ logs
   as `sshd-session` and Ubuntu 26.04 runs a unit per connection (`sshd@…`), so a unit filter misses logins.
4. **A failed attempt is one connection** (source address and port) with an "Invalid user", a "Failed <method>" or a
   "Connection closed by authenticating user … [preauth]" line and no "Accepted" line, so one bot connection that logs
   three lines counts once.
5. **Public is the wildcard address or an address of the default route's interface** (055's "what the internet sees").
   Loopback, the mesh, Docker's and Nomad's bridges aren't public. On a cloud VM behind NAT the default route's interface
   has a private address: it still counts, since that is where the internet's traffic arrives.
6. **Published ports (041) are explained, not an item.** The owner published them on purpose in the app's definition;
   the page says they are open while the copy runs, whatever the firewall says. Only Other and Docker ports that are open
   raise `server_port_open`; a published database port gets a line on the page instead (designer R18).
7. **`sshd -T` without connection parameters**: `Match` blocks aren't applied, so a `Match` that turns passwords on for
   some users isn't seen. Said on the page under the settings.
8. **Warning level** for both kinds: neither is an outage.
9. **No "Read now" button.** It would be a request the agent acts on, which belongs with the later half.
10. **Its own page, "SSH and open ports"** (`/ops/servers/{name}/ssh-and-ports`), linked from the server page: the
    server page is long, and "Security" already names Operator › Security, the image scanner (designer R1).
11. **Items from a stale reading are kept** until a fresh reading clears them (designer's recommendation).
12. **A ufw rule lets a port in only on no interface or on the default route's interface.** A rule on another interface
    (the mesh, a second public interface) doesn't make the port open (review).
13. **ufw's DENY and REJECT rules are ignored**: a port is allowed by an ALLOW or LIMIT rule or the default, else blocked.
14. **An allowance the agent can't state** (a rule naming a destination address, a source or interface it can't read)
    marks the rule list truncated, as do rules past the 64 it keeps: a port no kept rule covers is then `unknown`, not
    `blocked`, and isn't open. The page says so above the ports.
15. **51820/udp is Caravana's mesh only as a kernel socket** (no process holds it). A program on that port reads as
    neither Caravana's nor an app's: Caravana never runs a userspace WireGuard.
16. **"unknown" is the Firewall cell's word** for a firewall the agent couldn't read or a cut rule list, and the line
    above the ports for a cut list reads "The firewall (`ufw`) has rules the agent doesn't read, so for a port marked
    unknown, one of them may let it in." Both are outside designer rulings R1–R33 and kept as built.
17. **An agent must not be newer than its console.** A console older than 069 refuses a sync carrying the block
    (`unknown_field`), so a console rollback needs the installer of the same version on every server (FR-002, changelog).

## Out of scope (the later half)

Changing anything on the server: turning password or root login off, installing or setting Fail2ban, banning or
unbanning an address, changing the firewall. Each will be a request the agent applies on its next sync, like 051's
console address switch, with its automatic revert: the agent keeps the old settings, applies the new, then must reach
the console again (and, for SSH, sshd must still accept a key login on loopback) within a deadline, or it puts the old
settings back and reports the revert. Also later: a "Read now" request, history of logins beyond the last read, alerts per
failed-login rate, and reading `Match` blocks (`sshd -T -C`). The firewall stays ufw as the installer sets it.
