# Contract: the API (0.92.0)

## `GET /v1/servers/{name}/security` (operationId `getServerSecurity`, tag `servers`)

Owners and admins. Members get 403 `forbidden`; deploy tokens 403 (scope). 404 `server_not_found` for a name that is
neither a server row nor a Nomad node. `Cache-Control: no-store`.

```json
{
  "server": "fsn-1",
  "managed": true,
  "reason": "",
  "lastReport": "2026-12-12T16:44:30Z",
  "stale": false,
  "readAt": "2026-12-12T16:40:00Z",
  "ssh": {"known": true, "error": "", "passwordLogin": false, "passwordAuthentication": false, "keyboardInteractive": false,
          "rootLogin": "keys_only", "maxAuthTries": 6, "keyLogin": true, "ports": [22]},
  "fail2ban": {"state": "running", "error": "",
               "jails": [{"name": "sshd", "currentlyFailed": 2, "totalFailed": 41, "currentlyBanned": 1, "totalBanned": 3,
                          "banned": ["203.0.113.7"], "bannedMore": 0}]},
  "firewall": {"state": "active", "error": "", "defaultIncoming": "deny"},
  "ports": [
    {"protocol": "tcp", "port": 22, "address": "0.0.0.0", "process": "sshd", "kind": "ssh", "firewall": "allowed", "open": true},
    {"protocol": "tcp", "port": 3478, "address": "", "process": "", "kind": "published", "app": "turn", "service": "coturn",
     "firewall": "bypassed", "open": true},
    {"protocol": "tcp", "port": 5432, "address": "0.0.0.0", "process": "postgres", "kind": "other", "firewall": "blocked", "open": false}
  ],
  "portsError": "",
  "logins": {"error": "", "accepted": [{"at": "2026-12-12T15:02:11Z", "user": "root", "method": "publickey", "from": "198.51.100.4"}],
             "failed": 318, "failedTop": [{"from": "203.0.113.7", "count": 120}], "truncated": false}
}
```

- `reason` is `""` when the facts are known; else `no_agent` (a node Caravana doesn't manage), `agent_too_old` or
  `waiting` (no block since the console started). `stale` is true when the server hasn't synced for more than 15
  minutes: the facts are then its last reading. Without facts, `ssh`,
  `fail2ban`, `firewall` and `logins` are `null`; `ports` still lists the published ports of copies on the node.
- `rootLogin`: `yes`, `keys_only` (`prohibit-password`, `without-password`), `forced_commands_only`, `no`.
- `firewall` per port: `allowed`, `blocked`, `bypassed` (a published or Docker port: the mapping is before the
  firewall), `no_firewall` (ufw missing or inactive). `open` is `firewall != "blocked"`.

## Needs-you (`GET /v1/attention`)

`AttentionKind` gains `server_ssh_password_login` and `server_port_open` (warning). Both carry `server`; neither carries
an address. `server_port_open`'s detail names the ports and processes.
