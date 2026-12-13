# Data model: Server security (read-only)

Nothing is stored in SQLite. Two shapes: the agent's block (in `security.json` on the server and in each sync's report)
and the console's view (in memory, and the API's answer).

## The agent's block (`nodeagent.SecurityReport`, report field `security`, `omitempty`)

| Field | Type | Notes |
| --- | --- | --- |
| `readAt` | RFC 3339 | when the agent read it |
| `ssh` | object | `installed`, `error`, `ports []int`, `passwordAuthentication`, `kbdInteractiveAuthentication`, `usePam`, `pubkeyAuthentication` (`"yes"`/`"no"` as sshd says), `permitRootLogin` (`yes`, `prohibit-password`, `without-password`, `forced-commands-only`, `no`), `maxAuthTries int` |
| `fail2ban` | object | `installed`, `running`, `error`, `jails[]`: `name`, `currentlyFailed`, `totalFailed`, `currentlyBanned`, `totalBanned`, `banned []string` (≤ 50) |
| `sockets` | object | `error`, `interface` (default route's), `addresses []string` (its addresses), `list[]`: `protocol` (`tcp`/`udp`), `address`, `port`, `process` (≤ 15 bytes, `""` for a kernel socket); ≤ 64, `truncated` |
| `firewall` | object | `installed`, `active`, `error`, `defaultIncoming` (`deny`/`reject`/`allow`/`""`), `allow[]`: `ports` (`"22"`, `"80,443"`, `"60000:61000"`, `""` any), `protocol` (`tcp`/`udp`/`""`), `interface`, `from`, `v6`; ≤ 64, `truncated` |
| `logins` | object | `error`, `accepted[]` (≤ 10, newest first): `at`, `user`, `method`, `from`; `failed` (24 h), `failedTop[]` (≤ 5): `from`, `count`; `linesRead`, `truncated` |

## The console's view (`service.ServerSecurityView`; the API's `ServerSecurity`)

- `server`, `managed`, `reason` (`""`, `no_agent`, `agent_too_old`, `waiting`), `lastReport` (the last sync),
  `stale` (no sync for more than 15 minutes: the facts are the last reading), `readAt`.
- `ssh`: `known`, `error`, `passwordLogin` (bool), `passwordAuthentication`, `keyboardInteractive`, `usePam`, `rootLogin`
  (`yes`, `keys_only`, `forced_commands_only`, `no`), `maxAuthTries`, `keyLogin`, `ports`.
- `fail2ban`: `state` (`not_installed`, `not_running`, `running`, `unreadable`), `error`, `jails[]` as the agent's
  with `bannedMore` (banned now minus the listed).
- `firewall`: `state` (`active`, `inactive`, `not_installed`, `unreadable`), `defaultIncoming`, `truncated` (rules the agent didn't keep:
  more than 64, or an allowance it can't state).
- `ports[]`: `protocol`, `port`, `addresses` (every address of the socket, IPv4 first; none for a published port), `process`, `kind` (`ssh`, `traefik`,
  `wireguard`, `nomad`, `caravana`, `docker`, `published`, `other`), `app`, `service` (published only), `firewall`
  (`allowed`, `blocked`, `bypassed`, `no_firewall`, `unknown` when ufw couldn't be read, or when it is `truncated` and no kept rule covers the port), `open` (bool), `needsYou` (an open `other` or `docker` row, not a DHCP client port), `database` (a published port
  whose container port is 5432, 3306, 6379 or 27017, designer R18). Order (designer R16): the needs-you rows, published,
  SSH and Caravana's own, blocked; then by port.
- `portsError`: the sockets part's error. `portsTruncated`: the agent cut the sockets at the 64 it reads, so some aren't listed. `publishedUnavailable`: Nomad couldn't be read, so published ports aren't listed.
- `logins`: `error`, `accepted[]`, `failed`, `failedTop[]`, `truncated`.

## In memory (`serverSecurityState`)

Per server index: `block *NodeSecurity`, `at time.Time` (the sync that carried it), `lastHad bool`. Forgotten when the
server is removed. Not judged for needs-you when `block == nil`; a stale block is still judged (kept until a fresh
reading clears the items).

## Needs-you items

| Kind | Level | Carries | Key |
| --- | --- | --- | --- |
| `server_ssh_password_login` | warning | server | `server_ssh_password_login|||<server>` |
| `server_port_open` | warning | server, ports (≤ 5 `port/proto` + process), more count | `server_port_open|||<server>` |
