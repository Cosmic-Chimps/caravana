# Runbook: test Add a server (031) on three EC2 instances

What `deploy/dev/cluster-test.sh` does on Lima VMs, done by hand on real machines in a real network,
with a real certificate. About two hours, most of it waiting; three small instances cost well under
a dollar for that time. The steps build a development release from a checkout of the repository and copy it to each
machine; with a published release, use its tarball and `install.sh` instead.

## Why three

| Machines | Nomad schedulers | Survives losing a server? |
| --- | --- | --- |
| 1 | 1 | no |
| 2 | 1 (server 1) | no: the page says "With one more server the cluster survives the loss of one." |
| 3 | 3, promoted once all three are ready | yes, one at a time |

Two machines show adding, spreading and removing, but not losing one. Server 1 always holds the
console, Caravana's data, Traefik and the only way in from the internet; losing it stops the console
and public traffic while copies on the other servers keep running.

## 0. What you need

- An AWS account, a key pair, and a domain whose DNS you control (here `example.com`).
- On the Mac: a checkout of the repository, Go, `jq`, `ssh`/`scp`.
- Names used below: servers `one` (first), `two`, `three`; console `cluster.example.com`;
  test app `spread.example.com`. Replace freely.

## 1. Three instances

In one region and one VPC (nothing requires the same VPC; it just keeps it simple):

- **AMI**: Ubuntu Server 24.04 LTS. **Type**: `t4g.medium` (arm64, 4 GB) for all three. The installer
  needs at least 2 GB; 4 GB leaves room for the test apps. `t3.medium` (amd64) works the same.
- **Disk**: 20 GB gp3.
- **Elastic IP** on each, associated before installing. Each server's address is remembered when
  it joins, and an instance that stops and starts without an Elastic IP comes back at another
  address, which breaks the mesh to it.
- Name them `cv-one`, `cv-two`, `cv-three` and note the three Elastic IPs: `IP1`, `IP2`, `IP3`.

**Security group** `caravana-cluster`, attached to all three:

| Type | Port | Source | Why |
| --- | --- | --- | --- |
| SSH | 22/tcp | your IP | you |
| HTTP | 80/tcp | 0.0.0.0/0 | Let's Encrypt and the redirect (server one only needs it, harmless on all) |
| HTTPS | 443/tcp | 0.0.0.0/0 | the console and apps (server one) |
| Custom UDP | 51820/udp | `IP1/32`, `IP2/32`, `IP3/32` (three rules) | WireGuard between servers |

Nothing else opens between servers: Nomad's RPC and gossip run inside the WireGuard mesh. Use the
Elastic IPs as sources, not the security group itself: the servers talk over their public addresses,
and AWS shows that traffic with the public source address.

Check each machine has nothing in `10.97.0.0/16`, `10.98.0.0/24` or `10.99.0.0/24`: a default VPC
(`172.31.0.0/16`) is fine; a custom VPC in `10.97`–`10.99` makes the installer refuse.

## 2. DNS

At Cloudflare, two **A** records, **DNS only** (grey cloud):

| Name | Points at |
| --- | --- |
| `cluster` | `IP1` |
| `spread` | `IP1` |

Apps are only ever reached through server one; joined servers need no record. Check with
`dig +short cluster.example.com` until it prints `IP1`.

## 3. Build the release and copy it to the three

```bash
cd ~/src/caravana   # a checkout of the repository
V="0.0.0-dev.$(date +%s)"; REL="/tmp/cv-$V"
tools/release.sh build "$V" "$REL"
for ip in IP1 IP2 IP3; do scp -r "$REL" "ubuntu@$ip:/home/ubuntu/rel"; done
```

The same folder serves the first install, every join, and later `--leave` (a joined server keeps
no copy of the installer, so keep `~/rel` on each machine).

## 4. Install server one

```bash
ssh ubuntu@IP1
sudo bash ~/rel/install.sh --from ~/rel --email you@example.com --domain cluster.example.com
```

- It asks for the admin password on the terminal. `--acme` defaults to production Let's Encrypt;
  use `--acme staging` for repeated runs (then add `--insecure` to each join command by hand: the
  printed command only adds it for `--acme none`).
- `--address` defaults to the public IP, which is the Elastic IP. Leave it.

Check: `https://cluster.example.com` signs in, and **Operator › Servers** lists `one`, ready, with
the marks `console`, `ingress`, `scheduler`.

Make an API token for the checks below (Settings › API tokens, or
`sudo caravana admin create-token --name runbook`) and, on the Mac:

```bash
export CV=https://cluster.example.com TOKEN=cvat_...
api() { curl -fsS -H "Authorization: Bearer $TOKEN" "$CV$@"; }
api /v1/servers | jq '.cluster, (.servers[] | {name, state, nomadServer})'
```

## 5. Join server two

1. Console: **Operator › Servers › Add server**, name `two`, **Make the join command**. The token is
   shown once and lives one hour. A development build shows
   `sudo bash install.sh --from <the release folder> --join cvjn_… --url https://cluster.example.com`.
2. On `two`:
   ```bash
   ssh ubuntu@IP2
   sudo bash ~/rel/install.sh --from ~/rel --join cvjn_... --url https://cluster.example.com
   ```
   It prints four checks (connected, docker, network, ready) and ends **This server joined as two.**
   (up to 3 minutes).

Check:
- The list shows `one` and `two`, both ready; `survivesLoss` is false; one scheduler.
- Run the same command again on `two`: exit 0, nothing changed. The used token on `three` is refused
  ("This join token isn't valid"), and leaves nothing behind.

## 6. Join server three

Same as step 5 with the name `three`. Within about 4 minutes:
- three servers ready, all three `nomadServer`, `survivesLoss: true`, and the page says
  "The cluster survives the loss of one server."
- On `one`: `sudo caravana-nomad operator raft list-peers` shows three voters.

## 7. Placement

Deploy a three-copy app with a domain (console › New app, or the API), e.g. image `traefik/whoami`,
port 80, domain `spread.example.com`, 3 copies, health path `/`. Then:

- `api /v1/apps/spread/copies | jq '[.copies[] | select(.status=="healthy") | .node]'` gives three different servers, and the Running tab
  names each copy's server.
- `for i in $(seq 30); do curl -s -o /dev/null -w '%{http_code}\n' https://spread.example.com; done | sort | uniq -c`
  is 30 × 200 (Traefik on `one` sends requests to copies on all three over the mesh).
- `sudo caravana-nomad job status traefik` on `one`: one allocation, on `one`.
- Optional: a Compose app with two volumes on one service; `api /v1/apps/<app>/volumes` gives both
  the same `server`, the one its copy runs on.

## 8. Lose a server (three)

Keep a call loop running on the Mac:

```bash
while true; do curl -s -o /dev/null -m 2 -w "%{http_code} $(date +%T)\n" https://spread.example.com; sleep 0.5; done
```

**Stop `cv-three`** in the EC2 console (Instance state › Stop; not Terminate). Expect:

- Some failed calls for up to about a minute (Traefik keeps sending a share to `three` until Nomad
  calls it down, about 45 s), then only 200s.
- `three` is `down` on Servers, its page says it is down since a time and its copies were replaced.
- The Apps home's needs-you list has **three is down**, and your notification channels get it.
- `spread` has 3 healthy copies on 2 servers.
- **Remove** on a running server is refused: `api -X DELETE /v1/servers/two` answers 409
  `server_running`.

**Start `cv-three`** again: within about 3 minutes it is ready and a scheduler again. Copies don't
move back by themselves.

## 9. Lose server one (optional, the hard one)

Stop `cv-one`. The console and every public address go away: that's expected, server one is the
only way in. On `two`: `sudo caravana-nomad operator raft list-peers` shows a leader other than
`10.98.0.1` within about a minute, and copies on `two` and `three` keep running
(`sudo docker ps`). Start `cv-one`: the console answers, `spread` answers, three voters, three ready.

## 10. Remove a dead server

Stop `cv-three`, wait for **down**, then on its server page **Remove server… › Remove three**
(or `api -X DELETE /v1/servers/three`, 204). Within about 90 s `one` and `two` have one WireGuard
peer each (`sudo wg show caravana-mesh`). Note: anything with a volume on `three` can't start
elsewhere; removing it deletes nothing on its disk.

Terminate `cv-three` (or keep it to reuse: `--leave` on it first, see below, then join it again with a
new token).

## 11. Remove a running server (`--leave`)

```bash
ssh ubuntu@IP2
sudo bash ~/rel/install.sh --leave
```

It takes `two` out of Nomad first (a graceful leave), then stops the mesh and removes the node's
units and keys. Docker and the containers it ran stay. Then in the console, `two` turns down and
**Remove** succeeds (within about 3 minutes; the API answers 204). Check on `one`: one voter, with a
leader. `--leave` is refused on `one` (it uses `--uninstall`).

## 12. Optional: convert an existing single host

To test the upgrade path the maintainer's netcup host will take: install server one from a release
built at `d13c37c` (before 031), deploy an app, then rerun this branch's `install.sh --from ~/rel`
with no other options. It says **Nomad restarts twice, once only**; the app should miss at most a
few seconds, and Servers then lists `one` as ready. Until a host is rerun this way, Add server
answers "Run the installer again on this server first".

## 13. Tear down

Terminate the three instances, release the three Elastic IPs (they cost money while unattached),
delete the security group and the two DNS records.

## What to report back

For each step: passed or not, and for failures the step, what the page or command said, and
`sudo journalctl -u caravana-node -u nomad --since "-15 min"` from the server involved (it never
holds a token). The things most worth watching: the failed-call window in step 8 (the spec's target
is answering again within 90 s), whether `survivesLoss` turns true in step 6, and step 11's leave
not taking the cluster's leader with it.
