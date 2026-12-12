# Contract: the agent's part (extends 031's `contracts/node.md`)

The agent (`caravana node sync`, root, every 30 s) reads the server's security facts at most every 5 minutes, keeps
them in `/etc/caravana-node/security.json` (0600) and adds them to every report. The console sends nothing for it:
no command, path, jail name or address comes from the console.

## The report (`POST /v1/node/sync`, body `Report`) gains `security`

```json
"security": {
  "readAt": "2026-12-12T16:40:00Z",
  "ssh": {"installed": true, "ports": [22], "passwordAuthentication": "no", "kbdInteractiveAuthentication": "no",
          "usePam": "yes", "pubkeyAuthentication": "yes", "permitRootLogin": "prohibit-password", "maxAuthTries": 6},
  "fail2ban": {"installed": true, "running": true,
               "jails": [{"name": "sshd", "currentlyFailed": 2, "totalFailed": 41, "currentlyBanned": 1, "totalBanned": 3,
                          "banned": ["203.0.113.7"]}]},
  "sockets": {"interface": "eth0", "addresses": ["192.168.5.15"],
              "list": [{"protocol": "tcp", "address": "0.0.0.0", "port": 22, "process": "sshd"},
                       {"protocol": "udp", "address": "0.0.0.0", "port": 51820, "process": ""}]},
  "firewall": {"installed": true, "active": true, "defaultIncoming": "deny",
               "allow": [{"ports": "22", "protocol": "tcp", "from": "Anywhere"},
                         {"ports": "", "protocol": "", "interface": "caravana-mesh", "from": "Anywhere"}]},
  "logins": {"accepted": [{"at": "2026-12-12T15:02:11Z", "user": "root", "method": "publickey", "from": "198.51.100.4"}],
             "failed": 318, "failedTop": [{"from": "203.0.113.7", "count": 120}], "linesRead": 2210}
}
```

- Every part may carry `error` (at most 200 printable bytes) instead of, or beside, its facts: the others still fill.
- `truncated: true` on `sockets`, `firewall` and `logins` when the agent cut the list (64, 64) or the journal (20,000
  lines before 7 days). `firewall` is also `truncated` when it has an allowance the agent can't state (one naming a
  destination address): the console then calls a port no kept rule covers `unknown`, never `blocked`.
- Absent: an agent older than 069. A console older than 069 refuses a sync that carries it (`unknown_field`, as for every earlier report block), so agents must not be newer than the console; a rollback of the console needs the installer of the same version on every server.

## The console's checks

Sizes as in [data-model.md](../data-model.md); addresses parse as IP addresses or prefixes (`unknown` allowed for a
login's `from`); ports 1-65535; counts 0 to 2^40; texts printable and bounded (user 64, process 15, interface 15, method
32, jail 64, error 200); `readAt` RFC 3339, not more than 10 minutes in the future. A block that fails is dropped with a
log line naming the first problem (never a value), and the sync goes on.
