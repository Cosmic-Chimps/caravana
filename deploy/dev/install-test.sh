#!/usr/bin/env bash
# Tests the installer (deploy/install/install.sh) end to end on a throwaway Lima VM: a fresh
# image of one supported system, nothing else. It installs, reruns, upgrades with an app answering throughout,
# rolls back a release that doesn't come up, updates from the API through the root updater (a
# crafted request runs nothing, a release is installed, a broken one is rolled back), refuses a release
# whose SHA256SUMS the release key didn't sign (the installer and the updater both), refuses every update
# but the installer's under --manual-updates, refuses an older one, and uninstalls with the app still answering. Feature 038's issuer is checked on the first
# server, also as a host from before it takes it. Feature 031's first-server steps are in it:
# the private network (caravana0, the WireGuard mesh), Nomad's RPC on the mesh address with TLS, the
# cluster's CA and gossip key in Nomad Variables with no key left on disk, the server registered with
# Caravana, the refusals of both roles, and what --uninstall leaves. A reboot must come back whole, with
# no ordering cycle in the boot's journal (task c6wd). Then it deletes the VM. About 20 minutes. Adding
# a server and converting an older host need more machines: deploy/dev/cluster-test.sh.
#
#   deploy/dev/install-test.sh          run it on Ubuntu 24.04 (KEEP=1 keeps the VM for a look afterwards)
#   IMAGE=debian-12 deploy/dev/install-test.sh    on another supported image: Lima's ubuntu-24.04 (the
#                                       default), ubuntu-26.04, debian-12 or debian-13
#   deploy/dev/install-test-all.sh      all four, one after the other (before a release)
#
# The Updates page's reads (feature 027) are checked as the image has them: Ubuntu's updates-available
# file or, without it, `apt list --upgradable` run inside Caravana's sandbox; the reboot marker written
# as root; pro's package names on Ubuntu only.
#
# Feature 041's published port is checked from a container on the VM's own Docker bridge, whose traffic
# passes the firewall as external traffic does.
#
# Feature 045's clean-up is checked with four versions of an app: Nomad forgets the images it pulled when it
# restarts, the agent reports them, and a clean-up removes the one the keep rule doesn't keep.
#
# Feature 034's certificates are checked with a private CA made by openssl on the Mac: Traefik's policy, an
# older Traefik job replaced with one restart, an upload served on 443, and an ACME certificate the upload
# covers dropped from Traefik's store by a rerun. ONLY=certificates runs just those on a fresh VM (about ten
# minutes).
#
# Feature 051's change of the console's address runs last, before the uninstall: it leaves the VM on
# console2.caravana.test. ONLY=console-address runs just that check on a fresh VM (install, admin, whoami,
# the check: about ten minutes); KEEP=1 keeps the VM.
#
# Feature 063's restore is its own run (it uninstalls with --purge): ONLY=restore, on a fresh VM, about ten
# minutes. Caravana backs itself up to an S3 server on the VM (rclone's), the installation is uninstalled with
# its data purged and whoami's job and variables deleted, and the installer's --restore brings it back from the
# bucket with the recovery key.
#
# Feature 069's server security is checked after the agent's counters (055); ONLY=security runs just that check
# on a fresh VM (install, admin, the check: about ten minutes). The agent's reading is made fresh (two failed SSH
# logins to the VM's own address, the last reading removed, the agent started at once), and
# GET /v1/servers/<first>/security must say what the VM really has: sshd's settings, the sockets on a public
# address with whose they are, ufw, Fail2ban not installed and the failed logins counted. It prints the ports and
# sshd's lines for the log and no address of a login.
#
# Let's Encrypt and the public ports need a real VM: deploy/vm/host.sh prove covers those.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
IMAGE="${IMAGE:-ubuntu-24.04}"
case "$IMAGE" in ubuntu-24.04 | ubuntu-26.04 | debian-12 | debian-13) ;; *)
  echo "IMAGE=$IMAGE isn't a supported image: ubuntu-24.04, ubuntu-26.04, debian-12 or debian-13" >&2
  exit 2
  ;;
esac
NAME=caravana-install-test
DOMAIN=caravana.test
APP=whoami.test
EMAIL=admin@example.com
PASSWORD="an install-test password"
# Under the home folder, which Lima mounts read-only at the same path inside the VM.
WORK="$ROOT/.cache/install-test"

say() { echo "--- $*"; }
die() {
  printf 'FAIL: %b\n' "$*" >&2
  exit 1
}
vm() { limactl shell --workdir / "$NAME" "$@"; }
# https GET inside the VM, with DOMAIN or APP resolved to the VM itself (Traefik's own certificate).
vm_curl() { vm curl -ksS --max-time 5 --resolve "$DOMAIN:443:127.0.0.1" --resolve "$APP:443:127.0.0.1" "$@"; }
# traefik_exec CMD...: runs CMD in Traefik's running task. Traefik's rendered files are in the task's
# secrets/ folder (feature 034), which Nomad's fs API can't read. A rerun of the installer may be replacing
# Traefik's allocation: it waits up to 90 s for a running one, and tries again when the exec failed because
# the allocation it chose was stopped meanwhile. A failure in the allocation that still runs is returned.
traefik_exec() {
  local alloc out end=$((SECONDS + 90))
  while :; do
    alloc="$(traefik_alloc)"
    if [ -n "$alloc" ]; then
      if out="$(vm sudo caravana-nomad alloc exec -task traefik "$alloc" "$@" 2>"$WORK/traefik-exec.err")"; then
        printf '%s\n' "$out"
        return 0
      fi
      if [ "$(traefik_alloc)" = "$alloc" ]; then
        cat "$WORK/traefik-exec.err" >&2
        return 1
      fi
    fi
    [ "$SECONDS" -lt "$end" ] || die "Traefik has no running allocation"
    sleep 2
  done
}
# traefik_conf: Traefik's static configuration as its task rendered it. Without a custom issuer it holds
# no secret. Nomad's exec can answer exit 0 with no output before the command ran (Docker inspects the exec
# before it starts; see CLAUDE.md "Exec"), and the file is never empty, so an empty answer is asked again.
traefik_conf() {
  local conf try
  for try in 1 2 3 4 5; do
    conf="$(traefik_exec cat /secrets/traefik.yml)"
    if [ -n "$conf" ]; then
      printf '%s\n' "$conf"
      return 0
    fi
    sleep "$try"
  done
  printf '%s\n' "$conf"
}

# conf_has KEY PATTERN TEXT: whether a line of TEXT that matches KEY, or the line after it, matches PATTERN
# (both grep patterns). The lines are read into a variable before grep -q reads them: under pipefail, a
# grep -q that leaves early can fail the pipeline through SIGPIPE although it found its match.
conf_has() {
  local lines
  lines="$(grep -A1 -- "$1" <<<"$3")" || return 1
  grep -q -- "$2" <<<"$lines"
}

# check_domains_host: Caravana's env file has the three lines feature 023 added, and Traefik's job
# reads a directory with the Team only template, whose file exists in the running allocation.
check_domains_host() {
  local env spec conf
  env="$(vm sudo cat /etc/caravana/caravana.env)"
  grep -q '^CARAVANA_ACME=none$' <<<"$env" || die "the env file has no CARAVANA_ACME=none:\n$(grep -v NOMAD_TOKEN <<<"$env")"
  grep -q "^CARAVANA_ACME_EMAIL=$EMAIL$" <<<"$env" || die "the env file has no CARAVANA_ACME_EMAIL"
  grep -q '^CARAVANA_EDGE_ADDRESS=127.0.0.1:443$' <<<"$env" || die "the env file has no CARAVANA_EDGE_ADDRESS"
  spec="$(vm sudo caravana-nomad job inspect traefik)"
  grep -q 'secrets/dynamic/team.yml' <<<"$spec" || die "Traefik's job has no team.yml template"
  conf="$(traefik_conf)"
  conf_has '^  file:' 'directory: /secrets/dynamic' "$conf" || die "Traefik doesn't read /secrets/dynamic:\n$conf"
  traefik_exec test -f /secrets/dynamic/team.yml || die "team.yml isn't in Traefik's allocation"
}

# check_monitoring_host: what feature 025 needs from the host. Caravana's env file names Docker's
# root as Docker says it, Caravana's Nomad policy lets it read nodes, and Traefik's job has the
# two metrics arguments and serves its numbers on the loopback entrypoint.
check_monitoring_host() {
  local env conf policy root code
  env="$(vm sudo cat /etc/caravana/caravana.env)"
  root="$(vm sudo docker info --format '{{.DockerRootDir}}')"
  [ -n "$root" ] || die "docker info didn't say where Docker's root is"
  grep -qx "CARAVANA_DOCKER_ROOT=$root" <<<"$env" ||
    die "the env file should say CARAVANA_DOCKER_ROOT=$root:\n$(grep -v NOMAD_TOKEN <<<"$env")"
  policy="$(vm sudo caravana-nomad acl policy info caravana | tr -d '\n')"
  grep -Eq 'node \{ *policy = "write" *\}' <<<"$policy" || die "Caravana's Nomad policy has no node { policy = \"write\" }"
  conf="$(traefik_conf)"
  conf_has '^  prometheus:' 'buckets: \[0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10\]' "$conf" ||
    die "Traefik doesn't turn on its metrics with the finer buckets:\n$conf"
  local end=$((SECONDS + 60))
  until code="$(vm curl -sS --max-time 5 -o /dev/null -w '%{http_code}' http://127.0.0.1:8081/metrics 2>/dev/null)" && [ "$code" = 200 ]; do
    [ "$SECONDS" -lt "$end" ] || die "http://127.0.0.1:8081/metrics answers $code, not 200"
    sleep 2
  done
}

# check_requests_host: what feature 047 needs from the host. Traefik's job writes its access log as JSON
# (with the fields the Requests page reads and no query string), and GET /v1/requests answers 200 with
# accessLog true and, once the app has been called, a request of it. Needs TOKEN and the app whoami
# answering, so it runs after "deploy whoami".
check_requests_host() {
  local conf body
  conf="$(traefik_conf)"
  conf_has '^accessLog:' 'format: json' "$conf" || die "Traefik doesn't write its access log as JSON:\n$conf"
  conf_has '^    headers:' 'defaultMode: drop' "$conf" || die "Traefik's access log doesn't drop the headers"
  conf_has '^    queryParameters:' 'defaultMode: drop' "$conf" || die "Traefik's access log doesn't drop the query string"
  local end=$((SECONDS + 60))
  until body="$(api -fsS "https://$DOMAIN/v1/requests?app=whoami" 2>/dev/null)" &&
    grep -q '"accessLog":true' <<<"$body" && grep -q '"path":"/"' <<<"$body"; do
    [ "$SECONDS" -lt "$end" ] ||
      die "GET /v1/requests?app=whoami should say accessLog true and list a request of whoami within 60 s:\n$(api -sS "https://$DOMAIN/v1/requests?app=whoami" 2>&1 | head -c 1500)"
    app_answers >/dev/null 2>&1 || true
    sleep 2
  done
}

# check_old_traefik_host VERSION: a Traefik job from before feature 034 (no caravana_certificates meta) is
# replaced by a rerun of VERSION's installer, which says Traefik restarts once for the certificates.
check_old_traefik_host() {
  local ver="$1" out
  vm sudo bash -c "grep -v 'caravana_certificates' /opt/caravana/$ver/traefik.nomad.hcl >/tmp/traefik-old.hcl &&
    caravana-nomad job run -detach -var console_domain=$DOMAIN -var acme=none -var acme_email=$EMAIL /tmp/traefik-old.hcl >/dev/null" ||
    die "couldn't put back a Traefik job without the certificates meta"
  ! grep -q 'caravana_certificates' < <(vm sudo caravana-nomad job inspect traefik) || die "the old Traefik job still has the certificates meta"
  out="$(install "$ver")"
  grep -q 'Traefik is restarted once for your own certificates (a few seconds without HTTP)' <<<"$out" ||
    die "the rerun over an older Traefik job should say it is restarted for the certificates:\n$out"
  grep -q 'caravana_certificates' < <(vm sudo caravana-nomad job inspect traefik) || die "the rerun didn't put back the certificates meta"
  # The rerun registers the job with -detach: wait until its version is the one running.
  local want end=$((SECONDS + 120))
  want="$(vm sudo caravana-nomad job inspect -t '{{.Version}}' traefik)"
  until [ "$(vm sudo caravana-nomad job allocs -t '{{range .}}{{if eq .ClientStatus "running"}}{{.JobVersion}} {{end}}{{end}}' traefik | tr -d ' ')" = "$want" ]; do
    [ "$SECONDS" -lt "$end" ] || die "Traefik's job version $want should be the one running within 2 minutes"
    sleep 2
  done
}

# make_certs: in $WORK/certs (which the VM reads at the same path), a private CA and a certificate it signs
# for $APP, and two self-signed certificates for a fake ACME store: one for $APP and one for other.test.
make_certs() {
  local d="$WORK/certs" h
  mkdir -p "$d"
  openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=Caravana install-test CA" \
    -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign" \
    -keyout "$d/ca.key" -out "$d/ca.pem" 2>/dev/null || die "openssl couldn't make the test CA"
  openssl req -newkey rsa:2048 -nodes -subj "/CN=$APP" -keyout "$d/app.key" -out "$d/app.csr" 2>/dev/null ||
    die "openssl couldn't make the request for $APP"
  printf 'basicConstraints=CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:%s\n' \
    "$APP" >"$d/app.ext"
  openssl x509 -req -in "$d/app.csr" -CA "$d/ca.pem" -CAkey "$d/ca.key" -CAcreateserial -days 2 \
    -extfile "$d/app.ext" -out "$d/app.pem" 2>/dev/null || die "openssl couldn't sign the certificate for $APP"
  for h in "$APP" other.test; do
    openssl req -x509 -newkey rsa:2048 -nodes -days 2 -subj "/CN=$h" -addext "subjectAltName=DNS:$h" \
      -keyout "$d/acme-$h.key" -out "$d/acme-$h.pem" 2>/dev/null || die "openssl couldn't make the fake ACME certificate of $h"
  done
  # The upload: the leaf and its root (a private CA's chain is complete when it ends at the root).
  python3 -I -c 'import json, sys; print(json.dumps({"certificate": open(sys.argv[1]).read() + open(sys.argv[2]).read(), "key": open(sys.argv[3]).read()}))' \
    "$d/app.pem" "$d/ca.pem" "$d/app.key" >"$d/upload.json"
  # The fake ACME certificates as Traefik's store holds them (PEM bytes, base64 in JSON).
  python3 -I -c '
import base64, json, sys
d, hosts = sys.argv[1], sys.argv[2:]
b64 = lambda p: base64.b64encode(open(p, "rb").read()).decode()
print(json.dumps([{"domain": {"main": h}, "certificate": b64(f"{d}/acme-{h}.pem"), "key": b64(f"{d}/acme-{h}.key"), "Store": "default"} for h in hosts]))
' "$d" "$APP" other.test >"$d/acme-fake.json"
  # Run as root in the VM: adds the fake certificates to the store of Traefik's default resolver, keeping
  # what the store has (Traefik writes its account there), mode 0600 for a new file.
  cat >"$d/acme-inject.py" <<'PY'
import json, os, sys

store, fake = sys.argv[1], sys.argv[2]
data = {}
if os.path.exists(store):
    with open(store) as f:
        text = f.read()
    if text.strip():
        data = json.loads(text)
resolver = data.setdefault("letsencrypt", {})
resolver.setdefault("Account", None)
resolver["Certificates"] = (resolver.get("Certificates") or []) + json.load(open(fake))
mode = os.stat(store).st_mode & 0o777 if os.path.exists(store) else 0o600
tmp = store + ".install-test"
with open(tmp, "w") as f:
    json.dump(data, f, indent=2)
os.chmod(tmp, mode)
os.replace(tmp, store)
PY
}

# app_verified: $APP answers 200 over HTTPS with a certificate the test CA signed (curl verifies it).
app_verified() {
  [ "$(vm curl -sS --max-time 5 --resolve "$APP:443:127.0.0.1" --cacert "$WORK/certs/ca.pem" -o /dev/null -w '%{http_code}' "https://$APP/" 2>/dev/null)" = 200 ]
}

# acme_store_hosts: the main names of the certificates in Traefik's ACME store, one per line.
acme_store_hosts() {
  vm sudo cat /var/lib/caravana-host/traefik/acme.json |
    python3 -I -c 'import json, sys
for r in (json.load(sys.stdin) or {}).values():
    for c in (r.get("Certificates") or []) if isinstance(r, dict) else []:
        print((c.get("domain") or {}).get("main", ""))'
}

# check_certificates_host VERSION: feature 034 on the host. Traefik's policy reads only caravana/acme and
# caravana/certificates/*; a certificate uploaded through the API (from a private CA made here) is served on
# 443 for $APP, which it covers, without a Traefik restart, and its key reaches neither Traefik's job nor
# Caravana's journal; an ACME certificate Traefik held for $APP before the upload is dropped by a rerun of
# VERSION's installer, which says so, and the store keeps the one it doesn't cover; the same through the API
# (feature 056: POST /v1/certificates/drops, the agent drops it, Traefik's task restarts once in place, a second
# drop finds nothing); removing the upload gives $APP back to Traefik. Needs TOKEN and whoami answering on $APP.
check_certificates_host() {
  local ver="$1" policy out code body id drop alloc0 end keyline mode0 hosts
  policy="$(vm sudo caravana-nomad acl policy info traefik-read)"
  grep -qF 'path "caravana/acme"' <<<"$policy" || die "Traefik's policy doesn't read caravana/acme:\n$policy"
  grep -qF 'path "caravana/certificates/*"' <<<"$policy" || die "Traefik's policy doesn't read caravana/certificates/*:\n$policy"
  ! grep -qF 'path "caravana/*"' <<<"$policy" || die "Traefik's policy reads all of caravana/:\n$policy"

  make_certs
  ! app_verified || die "$APP already presents a certificate of the test CA"
  alloc0="$(traefik_alloc)"
  out="$(api -X POST -H 'Content-Type: application/json' -w '\n%{http_code}' "https://$DOMAIN/v1/certificates/uploaded" -d "@$WORK/certs/upload.json")"
  code="${out##*$'\n'}" body="${out%$'\n'*}"
  [ "$code" = 201 ] || die "uploading the certificate for $APP should be 201, got $code: $body"
  id="$(jsonq 'd["id"]' <<<"$body")"
  [ "$(jsonq '",".join(d["names"]) + " " + str(d["trusted"])' <<<"$body")" = "$APP False" ] ||
    die "the upload should name $APP and be untrusted (a private CA): $body"
  end=$((SECONDS + 120))
  until app_verified; do
    [ "$SECONDS" -lt "$end" ] || die "Traefik should serve the uploaded certificate for $APP within 2 minutes"
    sleep 3
  done
  [ "$(traefik_alloc)" = "$alloc0" ] || die "Traefik restarted to serve the upload; the file provider should pick it up"
  keyline="$(sed -n 2p "$WORK/certs/app.key")"
  ! grep -qF "$keyline" < <(vm sudo caravana-nomad job inspect traefik) || die "the uploaded key is in Traefik's job"
  ! grep -qF "$keyline" < <(vm sudo journalctl -u caravana -o cat) || die "the uploaded key is in Caravana's journal"

  say "an ACME certificate held before the upload is dropped by a rerun"
  vm sudo python3 -I "$WORK/certs/acme-inject.py" /var/lib/caravana-host/traefik/acme.json "$WORK/certs/acme-fake.json" ||
    die "couldn't write the fake ACME certificates into Traefik's store"
  hosts="$(acme_store_hosts)"
  { grep -qx "$APP" <<<"$hosts" && grep -qx other.test <<<"$hosts"; } || die "the store should hold $APP and other.test:\n$hosts"
  mode0="$(vm sudo stat -c '%a %U' /var/lib/caravana-host/traefik/acme.json)"
  out="$(install "$ver")" || { echo "$out"; die "the rerun over the fake ACME certificates failed"; }
  grep -qF "dropped the earlier certificates of $APP: an uploaded certificate covers them" <<<"$out" ||
    die "the rerun should say it dropped the ACME certificate of $APP:\n$out"
  ! grep -q 'dropped the earlier certificates of.*other\.test' <<<"$out" || die "the rerun dropped other.test, which no upload covers:\n$out"
  grep -q '^changed: .*certificates' <<<"$out" || die "the rerun should list certificates as changed: $(grep '^changed:' <<<"$out")"
  hosts="$(acme_store_hosts)"
  ! grep -qx "$APP" <<<"$hosts" || die "the store still holds the ACME certificate of $APP:\n$hosts"
  grep -qx other.test <<<"$hosts" || die "the rerun dropped other.test from the store:\n$hosts"
  [ "$(vm sudo stat -c '%a %U' /var/lib/caravana-host/traefik/acme.json)" = "$mode0" ] || die "the rerun changed the store's mode or owner"
  end=$((SECONDS + 120))
  until app_verified; do
    [ "$SECONDS" -lt "$end" ] || die "after the rerun Traefik should serve the uploaded certificate for $APP again within 2 minutes"
    sleep 3
  done
  out="$(install "$ver")" || { echo "$out"; die "the second rerun failed"; }
  ! grep -q 'dropped the earlier certificates' <<<"$out" || die "a second rerun dropped something again:\n$out"

  say "the console's button drops an earlier certificate the same way, and restarts Traefik once"
  vm sudo python3 -I "$WORK/certs/acme-inject.py" /var/lib/caravana-host/traefik/acme.json "$WORK/certs/acme-fake.json" ||
    die "couldn't write the fake ACME certificates into Traefik's store again"
  hosts="$(acme_store_hosts)"
  { grep -qx "$APP" <<<"$hosts" && grep -qx other.test <<<"$hosts"; } || die "the store should hold $APP and other.test again:\n$hosts"
  mode0="$(vm sudo stat -c '%a %U' /var/lib/caravana-host/traefik/acme.json)"
  alloc0="$(traefik_alloc)"
  started0="$(traefik_started)" || die "couldn't read when Traefik's task started"
  # The agent says it holds the store with its next report (every 30 s): an answer of no_agent is tried again.
  end=$((SECONDS + 120))
  while :; do
    out="$(api -X POST -w '\n%{http_code}' "https://$DOMAIN/v1/certificates/drops")"
    code="${out##*$'\n'}" body="${out%$'\n'*}"
    [ "$code" = 409 ] && grep -q '"no_agent"' <<<"$body" && [ "$SECONDS" -lt "$end" ] || break
    sleep 5
  done
  [ "$code" = 202 ] || die "dropping the earlier certificates should be 202, got $code: $body"
  drop="$(jsonq 'd["id"]' <<<"$body")"
  wait_certificate_drop "$drop" 180
  [ "$(jsonq '",".join(d["dropped"])' <<<"$DROP_BODY")" = "$APP" ] ||
    die "the drop should name $APP and not other.test:\n$DROP_BODY"
  hosts="$(acme_store_hosts)"
  ! grep -qx "$APP" <<<"$hosts" || die "the store still holds the ACME certificate of $APP after the drop:\n$hosts"
  grep -qx other.test <<<"$hosts" || die "the drop removed other.test from the store:\n$hosts"
  [ "$(vm sudo stat -c '%a %U' /var/lib/caravana-host/traefik/acme.json)" = "$mode0" ] || die "the drop changed the store's mode or owner"
  [ "$(traefik_alloc)" = "$alloc0" ] || die "Traefik's allocation changed: a restart through Nomad is in place"
  [ "$(traefik_started)" != "$started0" ] || die "Traefik's task wasn't restarted by the drop (it started at $started0 and still did)"
  end=$((SECONDS + 120))
  until app_verified; do
    [ "$SECONDS" -lt "$end" ] || die "after the drop Traefik should serve the uploaded certificate for $APP within 2 minutes"
    sleep 3
  done
  # Nothing is covered now: a second drop ends done with no names, and leaves Traefik running as it was.
  started0="$(traefik_started)" || die "couldn't read when Traefik's task started"
  out="$(api -X POST -w '\n%{http_code}' "https://$DOMAIN/v1/certificates/drops")"
  code="${out##*$'\n'}" body="${out%$'\n'*}"
  [ "$code" = 202 ] || die "a second drop should be 202, got $code: $body"
  wait_certificate_drop "$(jsonq 'd["id"]' <<<"$body")" 180
  [ "$(jsonq 'len(d["dropped"])' <<<"$DROP_BODY")" = 0 ] || die "a second drop should name nothing:\n$DROP_BODY"
  [ "$(traefik_started)" = "$started0" ] || die "a drop with nothing to drop restarted Traefik"

  say "removing the upload gives $APP back to Traefik's own certificate"
  code="$(api -o /dev/null -w '%{http_code}' -X DELETE "https://$DOMAIN/v1/certificates/uploaded/$id")"
  [ "$code" = 204 ] || die "removing the upload should be 204, got $code"
  end=$((SECONDS + 120))
  while app_verified; do
    [ "$SECONDS" -lt "$end" ] || die "$APP still presents the removed certificate after 2 minutes"
    sleep 3
  done
  app_answers || die "whoami should answer after the upload is removed"
}

# check_updates_host MODE: what feature 027's Updates page needs from the host, through the API: the unit's
# sandbox (ProtectSystem=strict, ProtectHome, PrivateTmp) lets Caravana read the host's files, so
# GET /v1/updates says os.readable with this image's distribution and, within the sampler's first ticks,
# knows the waiting updates (Ubuntu's updates-available file, or on an image without it `apt list
# --upgradable` run inside that sandbox), and GET /v1/host has the node's kernel. With MODE "packages" it
# also checks the reboot state (check_reboot_marker) and asks for the package names, which runs `pro
# security-status` inside that sandbox: the check is accepted (202) and ends with no error. A VM without
# a pro command (409: every Debian) skips that part with a note.
check_updates_host() {
  local mode="$1" up host code end
  up="$(api -fsS "https://$DOMAIN/v1/updates")" || die "GET /v1/updates failed"
  grep -q "\"os\":{\"readable\":true,\"distro\":{\"id\":\"$OS_ID\"," <<<"$up" ||
    die "GET /v1/updates should say os.readable with $OS_ID (does the unit's sandbox stop the reads?):\n$up"
  end=$((SECONDS + 150))
  until up="$(api -fsS "https://$DOMAIN/v1/updates")" && [ "$(jsonq 'd["os"]["updates"]["known"]' <<<"$up")" = True ]; do
    [ "$SECONDS" -lt "$end" ] ||
      die "GET /v1/updates should know the waiting updates within 150 s (apt list --upgradable inside the unit's sandbox?):\n$up"
    sleep 3
  done
  echo "    (waiting updates: $(jsonq 'str(d["os"]["updates"]["total"]) + " total, " + str(d["os"]["updates"]["security"]) + " security, checked " + str(d["os"]["updates"]["checkedAt"])' <<<"$up"))"
  end=$((SECONDS + 150))
  until host="$(api -fsS "https://$DOMAIN/v1/host")" && grep -q '"kernel":"[^"][^"]*"' <<<"$host"; do
    [ "$SECONDS" -lt "$end" ] || die "GET /v1/host has no node.kernel after 150 s:\n$host"
    sleep 3
  done
  [ "$mode" = packages ] || return 0
  check_reboot_marker
  code="$(api -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/updates/check" -d '{"what":"packages"}')"
  if [ "$code" = 409 ]; then
    echo "    (this VM has no pro command: Check package names is skipped)"
    return 0
  fi
  [ "$code" = 202 ] || die "POST /v1/updates/check for the package names answered $code, not 202"
  end=$((SECONDS + 150))
  until up="$(api -fsS "https://$DOMAIN/v1/updates")" && grep -q '"packagesCheckedAt":"' <<<"$up"; do
    [ "$SECONDS" -lt "$end" ] || die "the package check didn't end within 150 s:\n$up"
    sleep 3
  done
  grep -q '"packagesError":""' <<<"$up" ||
    die "the package check failed inside the unit's sandbox (pro needs HOME, which is the data directory, and may write elsewhere):\n$up"
}

# jsonq PYTHON_EXPRESSION: the value of an expression over the JSON on standard input (d is the document).
jsonq() { python3 -c 'import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }

# wait_reboot WANT SECONDS: wait until GET /v1/updates says os.reboot.required is WANT (True or False), and
# leave the answer in REBOOT_UP.
REBOOT_UP=""
wait_reboot() {
  local end=$((SECONDS + $2))
  until REBOOT_UP="$(api -fsS "https://$DOMAIN/v1/updates")" && [ "$(jsonq 'd["os"]["reboot"]["required"]' <<<"$REBOOT_UP")" = "$1" ]; do
    [ "$SECONDS" -lt "$end" ] || die "GET /v1/updates should say reboot.required $1 within $2 s:\n$REBOOT_UP"
    sleep 3
  done
}

# check_reboot_marker: the reboot state reaches the page on every supported image. The marker is what
# the host's own tools write as root (Ubuntu's notify-reboot-required, unattended-upgrades' kernel hook,
# needrestart): written here the same way, it is seen within the sampler's next ticks with its package,
# and so is its removal. An image whose packages already asked for a reboot keeps its marker.
check_reboot_marker() {
  if vm test -e /run/reboot-required; then
    echo "    (this VM already asks for a reboot: its marker is left as it is)"
    wait_reboot True 150
    return 0
  fi
  vm sudo sh -c 'echo linux-image-install-test >/run/reboot-required.pkgs && echo "*** System restart required ***" >/run/reboot-required'
  wait_reboot True 150
  grep -q '"linux-image-install-test"' <<<"$REBOOT_UP" || die "the reboot should name linux-image-install-test:\n$REBOOT_UP"
  vm sudo rm -f /run/reboot-required /run/reboot-required.pkgs
  wait_reboot False 150
}

# check_mesh_host: what feature 031 makes of the first server (contracts/node.md): the two private
# interfaces with their addresses and routes, Nomad's config written by the agent (root only) and
# its RPC on the mesh address with TLS, the cluster's secrets in Nomad Variables and no CA key left on
# disk, the units, the firewall's two rules, and node.env, which never holds anything but the console's
# loopback address and the node token. The rpc-tls.py file is written by main.
check_mesh_host() {
  local route out
  grep -q ' 10.99.0.1/32 ' < <(vm ip -4 -o addr show dev caravana0) || die "caravana0 should have 10.99.0.1/32"
  vm grep -q '^MACAddressPolicy=none$' /etc/systemd/network/10-caravana-veth.link || die "the veth link file isn't there (research L17)"
  grep -q ' 10.98.0.1/32 ' < <(vm ip -4 -o addr show dev caravana-mesh) || die "caravana-mesh should have 10.98.0.1/32"
  for route in 10.97.0.0/16 10.98.0.0/24 10.99.0.0/24; do
    grep -q 'dev caravana-mesh' < <(vm ip -4 route show "$route") || die "no route $route through caravana-mesh"
  done
  [ "$(vm sudo wg show caravana-mesh listen-port)" = 51820 ] || die "the mesh should listen on 51820"
  [ "$(vm sudo stat -c '%a %U' /etc/nomad.d/nomad.hcl)" = "600 root" ] || die "nomad.hcl should be root 0600 (it holds the gossip key)"
  [ "$(vm sudo stat -c '%a' /etc/nomad.d/tls/agent-key.pem)" = 600 ] || die "agent-key.pem should be 0600"
  vm sudo grep -q 'Written by' /etc/nomad.d/nomad.hcl || die "nomad.hcl wasn't written by the agent"
  vm sudo grep -q 'rpc  = "10.98.0.1"' /etc/nomad.d/nomad.hcl || die "nomad.hcl should put Nomad's RPC on 10.98.0.1"
  [ "$(vm sudo stat -c '%a' /etc/caravana-node)" = 700 ] || die "/etc/caravana-node should be 0700"
  out="$(vm sudo caravana-nomad operator raft list-peers)"
  grep -Eq '10\.98\.0\.1:4647 +leader' <<<"$out" || die "raft should list this server at 10.98.0.1:4647 as the leader:\n$out"
  ! grep -Eq '^(0\.0\.0\.0|\*|\[::\]):(4647|4648)$' < <(vm sudo ss -ltnH | awk '{print $4}') || die "Nomad's RPC or serf listens on every address"
  out="$(vm sudo python3 "$WORK/rpc-tls.py")" || die "Nomad's RPC on 10.98.0.1:4647 doesn't answer a TLS handshake against the cluster's CA:\n$out"
  grep -q 'TLSv1.3 server.global.nomad' <<<"$out" || die "unexpected RPC handshake: $out"
  vm sudo test ! -e /etc/caravana-node/ca-key.pem || die "the CA's key is still on disk"
  vm sudo test -f /var/lib/caravana-host/raft-mesh || die "no raft-mesh marker"
  vm sudo test ! -e /var/lib/caravana-host/nomad.hcl.before-mesh || die "a fresh host has no config to keep"
  grep -q 'BEGIN' < <(vm sudo caravana-nomad var get -item key caravana/cluster/ca | head -1) || die "the CA's key isn't in the Nomad Variable caravana/cluster/ca"
  grep -q 'BEGIN CERTIFICATE' < <(vm sudo caravana-nomad var get -item cert caravana/cluster/ca | head -1) || die "the CA's certificate isn't in caravana/cluster/ca"
  [ "$(vm sudo caravana-nomad var get -item key caravana/cluster/gossip | wc -c)" -ge 24 ] || die "the gossip key isn't in caravana/cluster/gossip"
  vm systemctl is-active --quiet caravana-mesh || die "caravana-mesh.service isn't active"
  vm systemctl is-enabled --quiet caravana-mesh || die "caravana-mesh.service isn't enabled"
  vm systemctl is-active --quiet caravana-node.timer || die "caravana-node.timer isn't active"
  vm systemctl is-enabled --quiet caravana-node.timer || die "caravana-node.timer isn't enabled"
  grep -q '^51820/udp .*ALLOW' < <(vm sudo ufw status) || die "ufw should allow 51820/udp"
  grep -q 'on caravana-mesh .*ALLOW' < <(vm sudo ufw status) || die "ufw should allow everything in on caravana-mesh"
  [ "$(vm sudo stat -c '%a %U' /etc/caravana-node/node.env)" = "600 root" ] || die "node.env should be root 0600"
  vm sudo grep -qx 'CARAVANA_URL=http://127.0.0.1:7070' /etc/caravana-node/node.env || die "node.env should name the console on loopback"
  vm sudo grep -Eqx 'CARAVANA_NODE_TOKEN=cvnd_[A-Za-z0-9_-]{43}' /etc/caravana-node/node.env || die "node.env should hold a node token"
}

# check_mesh_unit_rewritten VERSION: a rerun puts back the mesh unit as the release has it and reloads
# systemd. The unit is made the one from before task c6wd first (default dependencies, which closed an
# ordering cycle with cloud-init).
check_mesh_unit_rewritten() {
  local unit=/etc/systemd/system/caravana-mesh.service out
  vm sudo sed -i '/^DefaultDependencies=no$/d' "$unit"
  vm sudo systemctl daemon-reload
  [ "$(vm systemctl show -p DefaultDependencies --value caravana-mesh)" = yes ] || die "couldn't put back the old mesh unit"
  out="$(install "$1")"
  grep -q '^changed: .*caravana-mesh.service' <<<"$out" || die "the rerun should rewrite caravana-mesh.service: $(grep '^changed:' <<<"$out")"
  vm cmp -s "$unit" "/opt/caravana/$1/caravana-mesh.service" || die "the rerun didn't write the release's caravana-mesh.service"
  [ "$(vm systemctl show -p NeedDaemonReload --value caravana-mesh)" = no ] || die "the rerun didn't reload systemd after rewriting the mesh unit"
  [ "$(vm systemctl show -p DefaultDependencies --value caravana-mesh)" = no ] || die "the mesh unit should have no default dependencies"
}

# check_reboot_host: a reboot brings the host back by itself (task c6wd): ssh answers (limactl start
# waits for it), no ordering cycle in the boot's journal (caravana-mesh.service once closed one with
# cloud-init, and systemd broke it by dropping a job, ssh.socket on some boots), and the private
# network, Nomad, the console and whoami come back.
check_reboot_host() {
  local cycles
  limactl stop "$NAME" >/dev/null 2>&1 || die "couldn't stop the VM"
  limactl start --timeout 5m "$NAME" >/dev/null 2>&1 || die "the VM didn't answer ssh within 5 minutes of its reboot"
  cycles="$(vm sudo journalctl -b -o cat | grep -c 'ordering cycle' || true)"
  [ "$cycles" = 0 ] || die "the boot's journal has $cycles ordering cycle lines:\n$(vm sudo journalctl -b -o cat | grep 'ordering cycle')"
  vm sudo systemd-analyze verify caravana-mesh.service nomad.service || die "systemd-analyze verify finds a problem in the units"
  local end=$((SECONDS + 180))
  until app_answers; do
    [ "$SECONDS" -lt "$end" ] || die "whoami didn't answer within 3 minutes of the reboot"
    sleep 3
  done
  vm_curl -fsS -o /dev/null "https://$DOMAIN/v1/health" || die "the console doesn't answer after the reboot"
  check_mesh_host
}

# check_servers_api: the first server is registered with Caravana and listed as the one ready server.
check_servers_api() {
  local out
  out="$(api -fsS "https://$DOMAIN/v1/servers")" || die "GET /v1/servers failed"
  [ "$(jsonq 'len(d["servers"])' <<<"$out")" = 1 ] || die "GET /v1/servers should list one server:\n$out"
  [ "$(jsonq 'd["servers"][0]["state"]' <<<"$out")" = ready ] || die "the first server should be ready:\n$out"
  [ "$(jsonq 'd["servers"][0]["first"]' <<<"$out")" = True ] || die "the server should be the first:\n$out"
  [ "$(jsonq 'd["servers"][0]["nomadServer"]' <<<"$out")" = True ] || die "the first server should be a Nomad server:\n$out"
  [ "$(jsonq 'd["servers"][0]["index"]' <<<"$out")" = 1 ] || die "the first server's index should be 1:\n$out"
  [ "$(jsonq 'd["servers"][0]["privateAddress"]' <<<"$out")" = 10.98.0.1 ] || die "the first server's private address should be 10.98.0.1:\n$out"
  [ "$(jsonq 'd["cluster"]["survivesLoss"]' <<<"$out")" = False ] || die "one server can't survive a loss:\n$out"
  ! grep -q 'cvnd_' <<<"$out" || die "the servers list holds a node token"
}

# check_host_io: feature 055. The agent reads /proc's network and disk counters every 30 seconds and the console
# turns two reports into rates: within four minutes GET /v1/host?server=<the first server> has no reason, the
# network's and the disk's rates as numbers (never null), the default-route interface and at least one device.
# Needs TOKEN.
check_host_io() {
  local name out end reason
  name="$(api -fsS "https://$DOMAIN/v1/servers" | jsonq 'd["servers"][0]["name"]')" || die "GET /v1/servers failed"
  end=$((SECONDS + 240))
  while :; do
    out="$(api -fsS "https://$DOMAIN/v1/host?server=$name")" || die "GET /v1/host?server=$name failed"
    reason="$(jsonq 'd["io"]["reason"]' <<<"$out")"
    [ "$reason" = None ] && break
    [ "$SECONDS" -lt "$end" ] || die "the first server's network and disk rates are still unknown after 4 minutes (reason $reason):\n$(jsonq 'd["io"]' <<<"$out")"
    sleep 10
  done
  for f in 'd["io"]["network"]["rxBytesPerSec"]' 'd["io"]["network"]["txBytesPerSec"]' 'd["io"]["disk"]["readBytesPerSec"]' \
    'd["io"]["disk"]["writeBytesPerSec"]' 'd["io"]["disk"]["busyPercent"]'; do
    [ "$(jsonq "$f is not None" <<<"$out")" = True ] || die "$f is null although the I/O is known:\n$(jsonq 'd["io"]' <<<"$out")"
  done
  [ "$(jsonq 'any(i["kind"] == "default" for i in d["io"]["network"]["interfaces"])' <<<"$out")" = True ] ||
    die "the I/O has no default-route interface:\n$(jsonq 'd["io"]' <<<"$out")"
  [ "$(jsonq 'len(d["io"]["disk"]["devices"]) >= 1' <<<"$out")" = True ] ||
    die "the I/O has no disk device:\n$(jsonq 'd["io"]' <<<"$out")"
  [ "$(jsonq '0 <= d["io"]["disk"]["busyPercent"] <= 100' <<<"$out")" = True ] || die "the disk's busy share isn't 0 to 100:\n$(jsonq 'd["io"]' <<<"$out")"
}

# check_security: feature 069. The agent reads sshd's settings, Fail2ban, the sockets on a public address, ufw and the
# SSH logins every 5 minutes and sends them in its sync. The check makes two failed logins to the VM's own address
# (a user that doesn't exist, no key), removes the agent's last reading and starts it at once, then waits for
# GET /v1/servers/<the first server>/security to have facts (no reason) and checks what the VM really has: sshd
# known, port 22 as SSH with the firewall letting it in, Traefik on 80 and 443, WireGuard's UDP port, ufw active,
# Fail2ban not installed (the images don't have it) and at least one failed login. It prints the ports and sshd's
# lines for the log, and only a count of the logins: never an address. Needs TOKEN and ADDR.
check_security() {
  local name out end
  name="$(api -fsS "https://$DOMAIN/v1/servers" | jsonq 'd["servers"][0]["name"]')" || die "GET /v1/servers failed"
  # Two failed attempts: sshd logs "Invalid user" for each, with no password and no key tried (BatchMode).
  for _ in 1 2; do
    vm ssh -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 \
      "baduser@$ADDR" true >/dev/null 2>&1 || true
  done
  sleep 2
  # The agent reads when its last reading is missing: remove it and run the unit (a oneshot the timer starts every 30 s).
  vm sudo rm -f /etc/caravana-node/security.json
  vm sudo systemctl start caravana-node.service
  end=$((SECONDS + 180))
  while :; do
    out="$(api -fsS "https://$DOMAIN/v1/servers/$name/security")" || die "GET /v1/servers/$name/security failed"
    [ "$(jsonq 'd["reason"]' <<<"$out")" = "" ] && break
    [ "$SECONDS" -lt "$end" ] || die "the first server's security is still unknown after 3 minutes (reason $(jsonq 'd["reason"]' <<<"$out"))"
    sleep 5
  done
  say "ports (kind port/protocol firewall):"
  jsonq '"\n".join("  %s %d/%s %s" % (p["kind"], p["port"], p["protocol"], p["firewall"]) for p in d["ports"])' <<<"$out"
  say "sshd:"
  jsonq '"\n".join("  %s=%s" % (k, d["ssh"][k]) for k in ("known", "passwordLogin", "rootLogin", "maxAuthTries", "keyLogin", "ports"))' <<<"$out"
  say "firewall, Fail2ban and logins:"
  jsonq '"  firewall=%s fail2ban=%s failed logins=%d accepted logins=%d" % (d["firewall"]["state"], d["fail2ban"]["state"], d["logins"]["failed"], len(d["logins"]["accepted"]))' <<<"$out"
  [ "$(jsonq 'd["managed"]' <<<"$out")" = True ] || die "the first server should be managed:\n$out"
  [ "$(jsonq 'd["ssh"]["known"]' <<<"$out")" = True ] || die "sshd's settings should be known:\n$(jsonq 'd["ssh"]' <<<"$out")"
  [ "$(jsonq 'any(p["port"] == 22 and p["protocol"] == "tcp" and p["kind"] == "ssh" and p["firewall"] == "allowed" for p in d["ports"])' <<<"$out")" = True ] ||
    die "port 22/tcp should be SSH, with the firewall letting it in:\n$(jsonq 'd["ports"]' <<<"$out")"
  for port in 80 443; do
    [ "$(jsonq "any(p['port'] == $port and p['protocol'] == 'tcp' and p['kind'] == 'traefik' for p in d['ports'])" <<<"$out")" = True ] ||
      die "port $port/tcp should be Caravana's web traffic:\n$(jsonq 'd["ports"]' <<<"$out")"
  done
  [ "$(jsonq 'any(p["port"] == 51820 and p["protocol"] == "udp" and p["kind"] == "wireguard" for p in d["ports"])' <<<"$out")" = True ] ||
    die "port 51820/udp should be the mesh's WireGuard:\n$(jsonq 'd["ports"]' <<<"$out")"
  [ "$(jsonq 'd["firewall"]["state"]' <<<"$out")" = active ] || die "ufw should be active:\n$(jsonq 'd["firewall"]' <<<"$out")"
  [ "$(jsonq 'd["fail2ban"]["state"]' <<<"$out")" = not_installed ] || die "Fail2ban isn't on the image, so it should be not_installed:\n$(jsonq 'd["fail2ban"]' <<<"$out")"
  [ "$(jsonq 'd["logins"]["failed"] >= 1' <<<"$out")" = True ] || die "the two failed logins should be counted:\n$(jsonq 'd["logins"]["failed"]' <<<"$out")"
}

# check_map_count: feature 060. The installer leaves a floor of 262144 memory maps (OpenSearch's need): the file
# is there, the running value is at least that, and within four minutes the first server's agent has reported it
# (GET /v1/servers has vmMaxMapCount, a number and not below 262144). Needs TOKEN.
check_map_count() {
  local v end got
  vm sudo test -f /etc/sysctl.d/05-caravana-map-count.conf || die "/etc/sysctl.d/05-caravana-map-count.conf is missing"
  v="$(vm sudo sysctl -n vm.max_map_count | tr -d '[:space:]')"
  [ "${v:-0}" -ge 262144 ] || die "vm.max_map_count is $v, not at least 262144"
  end=$((SECONDS + 240))
  while :; do
    got="$(api -fsS "https://$DOMAIN/v1/servers" | jsonq 'd["servers"][0].get("vmMaxMapCount")')" || die "GET /v1/servers failed"
    [ "$got" != None ] && break
    [ "$SECONDS" -lt "$end" ] || die "the first server's vm.max_map_count is still unreported after 4 minutes"
    sleep 10
  done
  [ "$got" -ge 262144 ] || die "the agent reports vm.max_map_count $got, not at least 262144"
}

# identity_claims EXPR: EXPR over the claims of the workload identity token of idapp's copy, read
# inside its container. The token never leaves this function's pipe and is never printed.
identity_claims() {
  # shellcheck disable=SC2016 # $(...) runs inside the VM
  vm sudo sh -c 'docker exec "$(docker ps -q --filter name=worker- | head -1)" cat /secrets/nomad_bella.jwt' |
    python3 -c 'import base64,json,sys
p = sys.stdin.read().strip().split(".")[1]
d = json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))
print(eval(sys.argv[1]))' "$1"
}

# idapp_secret: the secret idapp's copy has in its environment (rendered from its Nomad Variable
# with the task's default identity).
# shellcheck disable=SC2016 # $(...) runs inside the VM
idapp_secret() { vm sudo sh -c 'docker exec "$(docker ps -q --filter name=worker- | head -1)" printenv GREETING' 2>/dev/null; }

# check_issuer_host: feature 038. The first server's Nomad has the console's address as its issuer,
# Caravana serves the discovery documents on the console domain, and an identity token, read inside
# its container, carries that issuer and its audience. Then the issuer is taken away as on a host
# from before the feature: the agent's next sync puts it back with one Nomad restart, whoami answers
# throughout, and a copy restarted afterwards still renders its secret with its default identity.
check_issuer_host() {
  local out end flag="$WORK/watching-issuer" fails
  vm sudo grep -qx "  oidc_issuer = \"https://$DOMAIN\"" /etc/nomad.d/nomad.hcl ||
    die "nomad.hcl should set oidc_issuer to https://$DOMAIN"
  out="$(vm_curl "https://$DOMAIN/.well-known/openid-configuration")"
  [ "$(jsonq 'd["issuer"]' <<<"$out")" = "https://$DOMAIN" ] || die "the discovery document should name https://$DOMAIN:\n$out"
  [ "$(jsonq 'd["jwks_uri"]' <<<"$out")" = "https://$DOMAIN/.well-known/jwks.json" ] ||
    die "the discovery document's keys should be on the console domain:\n$out"
  out="$(vm_curl "https://$DOMAIN/.well-known/jwks.json")"
  [ "$(jsonq 'len(d["keys"])' <<<"$out")" -ge 1 ] || die "the console domain should serve Nomad's keys:\n$out"

  api -fsS -o /dev/null -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/idapp/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "worker", "image": "busybox:1.37", "command": "sh", "args": ["-c", "exec sleep 1d"],
      "secrets": [{"name": "GREETING", "value": "hello-038"}],
      "resources": {"memoryMB": 16, "memoryMaxMB": 32},
      "identities": [{"name": "bella", "audience": ["bella-spiffe/install-test"], "ttlSeconds": 600}]}]}' ||
    die "deploying idapp failed"
  end=$((SECONDS + 180))
  until [ "$(idapp_secret)" = hello-038 ]; do
    [ "$SECONDS" -lt "$end" ] || die "idapp's copy didn't run with its secret within 3 minutes"
    sleep 3
  done
  [ "$(identity_claims 'd["iss"]')" = "https://$DOMAIN" ] || die "idapp's token should carry the issuer https://$DOMAIN"
  [ "$(identity_claims 'd["aud"]')" = bella-spiffe/install-test ] || die "idapp's token should be for bella-spiffe/install-test"
  [ "$(identity_claims 'd["exp"] - d["iat"]')" = 600 ] || die "idapp's token should last 600 s"

  say "a host from before feature 038 takes the issuer from the agent's next sync, with whoami answering"
  touch "$flag"
  watch_app "$flag" >"$WORK/fails-issuer" &
  vm sudo python3 -c 'import json; p="/etc/caravana-node/state.json"; s=json.load(open(p)); s.pop("issuer", None); json.dump(s, open(p, "w"))'
  vm sudo sed -i '/oidc_issuer = /d' /etc/nomad.d/nomad.hcl
  vm sudo systemctl restart nomad
  end=$((SECONDS + 180))
  until vm sudo grep -q 'oidc_issuer = ' /etc/nomad.d/nomad.hcl &&
    [ "$(vm_curl "https://$DOMAIN/.well-known/openid-configuration" | jsonq 'd.get("issuer")' 2>/dev/null)" = "https://$DOMAIN" ]; do
    [ "$SECONDS" -lt "$end" ] || die "the agent didn't put the issuer back within 3 minutes"
    sleep 5
  done
  rm -f "$flag"
  wait
  fails="$(cat "$WORK/fails-issuer")"
  [ "$fails" = 0 ] || die "whoami failed $fails times while Nomad took the issuer"
  [ "$(vm sudo cat /etc/caravana-node/state.json | jsonq 'd.get("issuer")')" = "https://$DOMAIN" ] ||
    die "the agent's state should keep the issuer"
  # The copy's default identity, issued before, still reads its variable after a restart of the copy.
  # shellcheck disable=SC2016 # $(...) runs inside the VM
  vm sudo sh -c 'caravana-nomad alloc restart "$(caravana-nomad job allocs -t "{{range .}}{{if eq .ClientStatus \"running\"}}{{.ID}}{{end}}{{end}}" idapp)"' >/dev/null ||
    die "couldn't restart idapp's copy"
  end=$((SECONDS + 120))
  until [ "$(idapp_secret)" = hello-038 ]; do
    [ "$SECONDS" -lt "$end" ] || die "idapp's copy lost its secret after the issuer changed (research R2)"
    sleep 3
  done
  [ "$(identity_claims 'd["iss"]')" = "https://$DOMAIN" ] || die "idapp's token after the restart should carry https://$DOMAIN"
  api -fsS -o /dev/null -X DELETE "https://$DOMAIN/v1/apps/idapp" || die "deleting idapp failed"
}

# pub_answer ADDRESS PORT: what a container on the host's Docker bridge gets from ADDRESS:PORT over
# TCP, with a 3 second limit. Its traffic is forwarded through the host's firewall as external
# traffic is (Nomad's port mapping is a DNAT rule), so this is the path from the internet that
# deploy/vm/host.sh prove can only walk on a real host.
pub_answer() {
  vm sudo docker run --rm --network bridge busybox:1.37 sh -c "echo | nc -w 3 $1 $2" 2>/dev/null || true
}

# check_published_host: feature 041. The first server's Nomad declares the host network "public" on
# the interface of its default route, the agent's state says which, a service with a published port
# answers on that interface's address, and the port is closed again when the app is deleted.
check_published_host() {
  local iface addr end port=34567
  vm sudo grep -q 'host_network "public"' /etc/nomad.d/nomad.hcl || die "nomad.hcl should declare the host network public"
  iface="$(vm sudo cat /etc/caravana-node/state.json | jsonq 'd.get("publicInterface")')"
  [ -n "$iface" ] && [ "$iface" != None ] || die "the agent's state should name the public interface"
  vm sudo grep -q "interface = \"$iface\"" /etc/nomad.d/nomad.hcl || die "nomad.hcl should put the public network on $iface"
  [ "$(vm sudo caravana-nomad node status -self -json | jsonq 'd["HostNetworks"]["public"]["Interface"]')" = "$iface" ] ||
    die "Nomad's node should list the host network public on $iface"
  addr="$(vm ip -4 -o addr show dev "$iface" | awk '{print $4}' | cut -d/ -f1 | head -1)"
  [ -n "$addr" ] || die "no IPv4 address on $iface"

  api -fsS -o /dev/null -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/pubapp/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "echo", "image": "busybox:1.37", "command": "sh",
      "args": ["-c", "while true; do echo pong | nc -l -p 4000; done"],
      "ports": [{"name": "echo", "containerPort": 4000, "protocol": "tcp+udp", "published": '"$port"'}],
      "health": {"interval": "5s", "timeout": "2s"},
      "resources": {"memoryMB": 16, "memoryMaxMB": 32}}]}' ||
    die "deploying pubapp failed"
  end=$((SECONDS + 180))
  until [ "$(pub_answer "$addr" "$port")" = pong ]; do
    [ "$SECONDS" -lt "$end" ] || die "pubapp didn't answer on $addr:$port within 3 minutes"
    sleep 3
  done

  # The refusals name their field; none of them changes anything.
  [ "$(api -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/pubapp2/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "echo", "image": "busybox:1.37", "ports": [{"name": "echo", "containerPort": 4000, "published": '"$port"'}],
      "health": {}}]}')" = 409 ] || die "another app publishing $port should be refused with 409 port_taken"
  [ "$(api -s -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/pubapp2/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "echo", "image": "busybox:1.37", "ports": [{"name": "echo", "containerPort": 4000, "published": 22}],
      "health": {}}]}')" = 400 ] || die "publishing 22 should be refused with 400"

  api -fsS -o /dev/null -X DELETE "https://$DOMAIN/v1/apps/pubapp" || die "deleting pubapp failed"
  end=$((SECONDS + 60))
  until [ -z "$(pub_answer "$addr" "$port")" ]; do
    [ "$SECONDS" -lt "$end" ] || die "$addr:$port still answers a minute after the app was deleted"
    sleep 3
  done
}

# space_deploy TAG: deploy spaceapp with alpine:TAG (a sleep, no port, 16 MB) and wait until the deployment is
# healthy. Leaves the deployment's ID in SPACE_DEP and the digest its image is pinned to (sha256:...) in SPACE_DIGEST.
SPACE_DEP="" SPACE_DIGEST=""
space_deploy() {
  local out end=$((SECONDS + 240)) status="" digests
  out="$(api -fsS -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/spaceapp/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "sleeper", "image": "alpine:'"$1"'", "command": "sleep", "args": ["1d"],
      "resources": {"memoryMB": 16, "memoryMaxMB": 32}}]}')" || die "deploying spaceapp with alpine:$1 failed"
  SPACE_DEP="$(jsonq 'd["id"]' <<<"$out")"
  until [ "$status" = healthy ]; do
    [ "$SECONDS" -lt "$end" ] || die "spaceapp's deployment of alpine:$1 should be healthy within 4 minutes, it is $status"
    sleep 3
    out="$(api -fsS "https://$DOMAIN/v1/apps/spaceapp/deployments/$SPACE_DEP")" || continue
    status="$(jsonq 'd["status"]' <<<"$out")"
    case "$status" in failed | reverted | superseded) die "spaceapp's deployment of alpine:$1 ended $status:\n$out" ;; esac
  done
  digests="$(jsonq 'd["digests"]["sleeper"]' <<<"$out")"
  SPACE_DIGEST="sha256:${digests##*sha256:}"
  [[ "$SPACE_DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]] || die "spaceapp's deployment has no pinned digest: $digests"
}

# docker_digests: the digests of every image the VM's Docker holds, one per line.
docker_digests() { vm sudo docker image ls --digests --no-trunc --format '{{.Digest}}' | sort -u; }

# wait_space SERVER EXPRESSION SECONDS: wait until the python EXPRESSION over GET /v1/servers/SERVER/space is
# true (d is the answer; images is null until the agent has reported), and leave the answer in SPACE_READ.
SPACE_READ=""
wait_space() {
  local server="$1" expr="$2" end=$((SECONDS + $3))
  until SPACE_READ="$(api -fsS "https://$DOMAIN/v1/servers/$server/space")" && [ "$(jsonq "$expr" <<<"$SPACE_READ")" = True ]; do
    [ "$SECONDS" -lt "$end" ] || die "GET /v1/servers/$server/space should satisfy $expr within $3 s:\n$SPACE_READ"
    sleep 5
  done
}

# check_space_host: feature 045, what a clean-up does on a host with the agent. Four versions of an app are
# deployed one after the other (four different images), Nomad is restarted (which makes it forget the images
# it pulled, so its own image clean-up never removes them: the leak this feature exists for), and all four are
# on Docker. The agent reports them, the first one is unused by the keep rule (the digests of the app's three
# newest healthy deployments), a clean-up removes it and leaves the three kept ones and Traefik's image, and
# redeploying the second version needs no pull. The daily setting round-trips and the feed says what was done.
check_space_host() {
  local server out end id cleanup_id d1 d2 d3 d4 dep2 before after removed
  server="$(api -fsS "https://$DOMAIN/v1/servers" | jsonq 'd["servers"][0]["name"]')"
  [ -n "$server" ] || die "GET /v1/servers has no server name"
  [ "$(jsonq 'd["automatic"]' < <(api -fsS "https://$DOMAIN/v1/cleanup/settings"))" = True ] ||
    die "the daily clean-up should be on by default"
  [ "$(jsonq 'd["keepDeployments"]' < <(api -fsS "https://$DOMAIN/v1/cleanup/settings"))" = 3 ] ||
    die "the default should keep the last 3 deployments"

  space_deploy 3.19; d1="$SPACE_DIGEST"
  space_deploy 3.20; d2="$SPACE_DIGEST"; dep2="$SPACE_DEP"
  space_deploy 3.21; d3="$SPACE_DIGEST"
  space_deploy 3.22; d4="$SPACE_DIGEST"
  [ "$(printf '%s\n' "$d1" "$d2" "$d3" "$d4" | sort -u | wc -l | tr -d ' ')" = 4 ] || die "the four versions should be four different images"

  say "Nomad restarts, and the app still runs"
  vm sudo systemctl restart nomad
  end=$((SECONDS + 120))
  until [ "$(vm sudo caravana-nomad node status -self -json 2>/dev/null | jsonq 'd["Status"]' 2>/dev/null)" = ready ]; do
    [ "$SECONDS" -lt "$end" ] || die "Nomad isn't ready two minutes after its restart"
    sleep 3
  done
  docker_digests >"$WORK/space-digests-all"
  for id in "$d1" "$d2" "$d3" "$d4"; do
    grep -qx "$id" "$WORK/space-digests-all" || die "Docker should hold the image $id of an alpine version:\n$(cat "$WORK/space-digests-all")"
  done

  say "the agent reports its images: the first version's is unused, the others are kept"
  wait_space "$server" 'd["images"] is not None and d["images"]["unusedCount"] >= 1' 180
  [ "$(jsonq 'd["managed"]' <<<"$SPACE_READ")" = True ] || die "the server should be managed:\n$SPACE_READ"
  [ "$(jsonq 'd["images"]["unusedBytes"] > 0' <<<"$SPACE_READ")" = True ] || die "the unused images should have a size:\n$SPACE_READ"
  [ "$(jsonq 'd["reclaimableBytes"] > 0' <<<"$SPACE_READ")" = True ] || die "something should be reclaimable:\n$SPACE_READ"

  say "Clean up now: done within 3 minutes, the first version's image goes, the kept ones and Traefik's stay"
  out="$(api -fsS -X POST -H 'Content-Type: application/json' -w '\n%{http_code}' "https://$DOMAIN/v1/servers/$server/cleanups" -d '{}')" ||
    die "POST /v1/servers/$server/cleanups failed"
  [ "${out##*$'\n'}" = 202 ] || die "Clean up now should answer 202:\n$out"
  cleanup_id="$(jsonq 'd["id"]' <<<"${out%$'\n'*}")"
  end=$((SECONDS + 180))
  until out="$(api -fsS "https://$DOMAIN/v1/servers/$server/cleanups/$cleanup_id")" && [ "$(jsonq 'd["status"]' <<<"$out")" = "done" ]; do
    [ "$(jsonq 'd["status"]' <<<"$out")" != failed ] || die "the clean-up failed:\n$out"
    [ "$SECONDS" -lt "$end" ] || die "the clean-up should be done within 3 minutes (is caravana-node.timer running?):\n$out"
    sleep 5
  done
  removed="$(jsonq 'd["imagesRemoved"]' <<<"$out")"
  [ "$removed" -ge 1 ] || die "the clean-up should remove at least the first version's image:\n$out"
  [ "$(jsonq 'd["bytesFreed"] > 0' <<<"$out")" = True ] || die "the clean-up should free some bytes:\n$out"
  docker_digests >"$WORK/space-digests-after"
  ! grep -qx "$d1" "$WORK/space-digests-after" || die "the first version's image $d1 is still on Docker after the clean-up"
  for id in "$d2" "$d3" "$d4"; do
    grep -qx "$id" "$WORK/space-digests-after" || die "the kept image $id was removed by the clean-up"
  done
  vm sudo docker image ls --format '{{.Repository}}' >"$WORK/space-repos"
  grep -qx traefik "$WORK/space-repos" || die "Traefik's image was removed by the clean-up"
  grep -qx traefik/whoami "$WORK/space-repos" || die "whoami's image was removed by the clean-up"
  wait_space "$server" 'd["images"] is not None and d["images"]["unusedCount"] == 0' 120 # the next report has the new inventory
  [ "$(jsonq 'd["lastCleanup"]["id"]' <<<"$SPACE_READ")" = "$cleanup_id" ] || die "the space read should name the clean-up as the last:\n$SPACE_READ"

  say "redeploying the second version needs no pull"
  before="$(vm sudo docker image ls --no-trunc --format '{{.ID}}' | sort)"
  out="$(api -fsS -X POST "https://$DOMAIN/v1/apps/spaceapp/deployments/$dep2/redeploy")" || die "redeploying the second version failed"
  SPACE_DEP="$(jsonq 'd["id"]' <<<"$out")"
  end=$((SECONDS + 90))
  until [ "$(jsonq 'd["status"]' < <(api -fsS "https://$DOMAIN/v1/apps/spaceapp/deployments/$SPACE_DEP"))" = healthy ]; do
    [ "$SECONDS" -lt "$end" ] || die "the redeploy of the second version should be healthy within 90 s"
    sleep 3
  done
  after="$(vm sudo docker image ls --no-trunc --format '{{.ID}}' | sort)"
  [ "$before" = "$after" ] || die "the redeploy changed Docker's images (a pull?):\n--- before\n$before\n--- after\n$after"

  say "the feed says what was done, and the setting round-trips"
  out="$(api -fsS "https://$DOMAIN/v1/activity?limit=50")"
  grep -q 'Cleaned up server ' <<<"$out" || die "GET /v1/activity should have 'Cleaned up server …':\n$out"
  api -fsS -o /dev/null -X PUT -H 'Content-Type: application/json' "https://$DOMAIN/v1/cleanup/settings" -d '{"automatic":false,"keepDeployments":5}' ||
    die "PUT /v1/cleanup/settings failed"
  out="$(api -fsS "https://$DOMAIN/v1/cleanup/settings")"
  [ "$(jsonq 'str(d["automatic"]) + str(d["keepDeployments"])' <<<"$out")" = False5 ] || die "the setting wasn't saved: $out"
  api -fsS -o /dev/null -X PUT -H 'Content-Type: application/json' "https://$DOMAIN/v1/cleanup/settings" -d '{"automatic":true,"keepDeployments":3}' ||
    die "putting the setting back failed"
  api -fsS -o /dev/null -X DELETE "https://$DOMAIN/v1/apps/spaceapp" || die "deleting spaceapp failed"
}

# api_at HOST CURL_ARGS...: curl inside the VM through Traefik's HTTPS port with HOST resolved to the VM itself,
# as the API token. The URL is in CURL_ARGS.
api_at() {
  local host="$1"
  shift
  vm curl -ksS --max-time 5 --resolve "$host:443:127.0.0.1" -H "Authorization: Bearer $TOKEN" "$@"
}

# ca_call HOST METHOD PATH [BODY]: one call to the API at HOST. Leaves the status in CA_CODE and the answer in CA_BODY.
CA_CODE="" CA_BODY=""
ca_call() {
  local host="$1" method="$2" path="$3" resp
  if [ $# -ge 4 ]; then
    resp="$(api_at "$host" -X "$method" -H 'Content-Type: application/json' -w '\n%{http_code}' "https://$host$path" -d "$4")" || resp=$'\n000'
  else
    resp="$(api_at "$host" -X "$method" -w '\n%{http_code}' "https://$host$path")" || resp=$'\n000'
  fi
  CA_CODE="${resp##*$'\n'}"
  CA_BODY="${resp%$'\n'*}"
}

# traefik_alloc: the ID of Traefik's running allocation, to see that nothing restarted it.
traefik_alloc() {
  vm sudo caravana-nomad job allocs -t '{{range .}}{{if eq .ClientStatus "running"}}{{.ID}} {{end}}{{end}}' traefik | awk '{print $1}'
}

# traefik_started: when the task of Traefik's running allocation last started. A restart through Nomad is in
# place (the allocation stays) and moves this. The answer is read into a variable before it is parsed: under
# pipefail, a reader that leaves early can fail the pipeline through SIGPIPE.
traefik_started() {
  local json
  json="$(vm sudo caravana-nomad alloc status -json "$(traefik_alloc)")" || return 1
  jsonq 'd["TaskStates"]["traefik"]["StartedAt"]' <<<"$json"
}

# wait_certificate_drop ID SECONDS: wait until the drop is done and leave its answer in DROP_BODY. A drop that
# fails or is lost, or isn't done in time, fails the check. Traefik restarts during a drop, and the API is
# reached through it, so a call that gets no answer is tried again.
DROP_BODY=""
wait_certificate_drop() {
  local id="$1" end=$((SECONDS + $2)) status=""
  until [ "$status" = "done" ]; do
    case "$status" in failed | lost) die "the drop should be done, it is $status:\n$DROP_BODY" ;; esac
    [ "$SECONDS" -lt "$end" ] || die "the drop should be done within $2 s; last seen: ${status:-nothing}\n$DROP_BODY"
    sleep 3
    DROP_BODY="$(api -sS "https://$DOMAIN/v1/certificates/drops/$id" 2>/dev/null || true)"
    status="$(jsonq 'd["status"]' <<<"$DROP_BODY" 2>/dev/null || true)"
  done
}

# console_change_status HOST ID: the status of a change of the console's address, or nothing while Caravana
# doesn't answer.
console_change_status() {
  api_at "$1" -fsS "https://$1/v1/console-address/changes/$2" 2>/dev/null | jsonq 'd["status"]' 2>/dev/null || true
}

# wait_console_change HOST ID STATUS SECONDS: wait until the change has STATUS; any other end state fails the check.
wait_console_change() {
  local host="$1" id="$2" want="$3" end=$((SECONDS + $4)) got=""
  until [ "$got" = "$want" ]; do
    case "$got" in check_failed | failed | refused | lost | cancelled)
      die "the change should be $want, it is $got:\n$(api_at "$host" -sS "https://$host/v1/console-address/changes/$id")"
      ;;
    esac
    [ "$SECONDS" -lt "$end" ] || die "the change should be $want within $4 s; last seen: ${got:-nothing}\n$(api_at "$host" -sS "https://$host/v1/console-address/changes/$id" 2>&1 | head -c 1500)"
    sleep 5
    got="$(console_change_status "$host" "$id")"
  done
}

# check_console_address_host VERSION: feature 051, changing the console's address from the console, on the
# installed first server (--domain caravana.test --acme none, so Traefik presents its own certificate and
# Caravana's check accepts it). /etc/hosts gives caravana.test and console2.caravana.test this server's address
# (the public resolvers say NXDOMAIN for .test, which Caravana reads as DNS that hasn't caught up). A domain
# that resolves nowhere is refused and changes nothing; a crafted file on disk runs nothing (the agent takes
# a request only from the sync answer, whose crafted cases are tests in internal/nodeagent/consoleaddress_test.go);
# the change to console2 is checked, routed beside the old domain without a Traefik restart, switched by the
# agent, and the old domain redirects. VERSION is the release that is installed: the check ends with a rerun of it.
# It leaves the VM with the new domain, so it runs after every check that names $DOMAIN as the console.
check_console_address_host() {
  local ver="$1" new=console2.caravana.test nowhere=nowhere.caravana.test
  local out id end alloc0 alloc1 hosts hdr
  alloc0="$(traefik_alloc)"
  [ -n "$alloc0" ] || die "Traefik has no running allocation"
  vm sudo sh -c "echo '$ADDR $DOMAIN $new' >>/etc/hosts"

  say "the console says it can change its address and has heard from the agent that runs it"
  end=$((SECONDS + 90))
  until out="$(api_at "$DOMAIN" -fsS "https://$DOMAIN/v1/console-address" 2>/dev/null)" &&
    [ "$(jsonq 'str(d["agent"])' <<<"$out" 2>/dev/null)" = True ]; do
    [ "$SECONDS" -lt "$end" ] || die "GET /v1/console-address should say agent true within 90 s (does the agent report runsConsole?):\n$out"
    sleep 5
  done
  [ "$(jsonq 'd["domain"]' <<<"$out")" = "$DOMAIN" ] || die "the console's domain should be $DOMAIN:\n$out"
  [ "$(jsonq 'str(d["canChange"])' <<<"$out")" = True ] || die "canChange should be true:\n$out"
  [ "$(jsonq 'str(d["change"])' <<<"$out")" = None ] || die "no change should exist yet:\n$out"

  say "a domain that resolves nowhere is refused, and nothing changes"
  ca_call "$DOMAIN" POST /v1/console-address/changes '{"domain":"'"$nowhere"'","redirectDays":30}'
  [ "$CA_CODE" = 422 ] || die "a domain with no DNS should be 422, got $CA_CODE: $CA_BODY"
  [ "$(jsonq 'd["error"]["code"] + " " + d["error"]["field"]' <<<"$CA_BODY")" = "domain_not_here domain" ] ||
    die "the refusal should be domain_not_here on domain: $CA_BODY"
  vm sudo grep -qx "CARAVANA_PUBLIC_URL=https://$DOMAIN" /etc/caravana/caravana.env || die "a refused change touched caravana.env"
  ! vm sudo caravana-nomad var get -item hosts nomad/jobs/traefik/traefik >/dev/null 2>&1 ||
    die "a refused change wrote Traefik's route variable"
  out="$(api_at "$DOMAIN" -fsS "https://$DOMAIN/v1/console-address")"
  [ "$(jsonq 'str(d["change"])' <<<"$out")" = None ] || die "a refused change was recorded:\n$out"

  say "a crafted file on disk runs nothing"
  # shellcheck disable=SC2016 # the $( ) is the point: it must stay text
  printf 'ID=%s\nDOMAIN=%s\n' "$(printf '%032x' "$(date +%s)")" 'x.test; $(touch /tmp/pwned-051)' >"$WORK/domain-request"
  vm sudo install -m 0600 -o caravana -g caravana "$WORK/domain-request" /var/lib/caravana/domain-request
  sleep 65 # two runs of the agent
  vm sudo grep -qx "CARAVANA_PUBLIC_URL=https://$DOMAIN" /etc/caravana/caravana.env || die "a crafted file changed caravana.env"
  vm test ! -e /tmp/pwned-051 || die "a crafted file ran something"
  vm sudo rm -f /var/lib/caravana/domain-request

  say "a change to $new: checked, routed beside $DOMAIN, with Traefik left running"
  ca_call "$DOMAIN" POST /v1/console-address/changes '{"domain":"'"$new"'","redirectDays":30}'
  [ "$CA_CODE" = 202 ] || die "the change to $new should be 202, got $CA_CODE: $CA_BODY"
  id="$(jsonq 'd["id"]' <<<"$CA_BODY")"
  [ "${#id}" = 32 ] || die "the change's id should be 32 characters: $CA_BODY"
  wait_console_change "$DOMAIN" "$id" ready 360
  hosts="$(vm sudo caravana-nomad var get -item hosts nomad/jobs/traefik/traefik)"
  grep -qw "$DOMAIN" <<<"$hosts" || die "Traefik's route should carry $DOMAIN, it has: $hosts"
  grep -qw "$new" <<<"$hosts" || die "Traefik's route should carry $new, it has: $hosts"
  alloc1="$(traefik_alloc)"
  [ "$alloc1" = "$alloc0" ] || die "Traefik's allocation changed ($alloc0 -> $alloc1): the route should reload without a restart"
  vm sudo grep -qx "CARAVANA_PUBLIC_URL=https://$DOMAIN" /etc/caravana/caravana.env || die "a ready change touched caravana.env before the switch"
  [ "$(vm_curl -o /dev/null -w '%{http_code}' "https://$DOMAIN/v1/health")" = 200 ] || die "the old domain should still answer"
  app_answers || die "whoami stopped answering while the route took $new"

  say "the switch: the agent changes the address, Caravana restarts, the old domain redirects"
  ca_call "$DOMAIN" POST "/v1/console-address/changes/$id/switch"
  [ "$CA_CODE" = 202 ] || die "the switch should be 202, got $CA_CODE: $CA_BODY"
  [ "$(jsonq 'd["status"]' <<<"$CA_BODY")" = switching ] || die "the change should be switching: $CA_BODY"
  end=$((SECONDS + 180))
  until out="$(api_at "$new" -fsS "https://$new/v1/console-address" 2>/dev/null)" &&
    [ "$(jsonq 'd["domain"] + " " + d["change"]["status"]' <<<"$out" 2>/dev/null)" = "$new applied" ]; do
    [ "$SECONDS" -lt "$end" ] || die "https://$new should answer as the console with the change applied within 3 minutes:\n$out"
    sleep 5
  done
  [ "$(jsonq 'str(d["change"]["redirectUntil"] is not None) + " " + d["oldDomains"][0]["domain"]' <<<"$out")" = "True $DOMAIN" ] ||
    die "the applied change should keep $DOMAIN as an old domain until a date:\n$out"
  vm sudo grep -qx "CARAVANA_PUBLIC_URL=https://$new" /etc/caravana/caravana.env || die "caravana.env should name https://$new"
  vm sudo grep -qx "CARAVANA_DOMAIN=$new" /var/lib/caravana-host/install.env || die "install.env should name $new"
  hdr="$(vm_curl -D - -o /dev/null "https://$DOMAIN/apps" | tr -d '\r')"
  [ "$(sed -n '1s/^[^ ]* \([0-9]*\).*/\1/p' <<<"$hdr")" = 308 ] || die "the old domain's /apps should answer 308:\n$hdr"
  grep -qix "location: https://$new/apps" <<<"$hdr" || die "the old domain should send /apps to https://$new/apps:\n$hdr"
  [ "$(vm_curl -o /dev/null -w '%{http_code}' "https://$DOMAIN/v1/health")" = 200 ] || die "the old domain's /v1/health should still answer 200"
  # 038: the issuer reaches Nomad through the agent's next sync, then one Nomad restart.
  end=$((SECONDS + 180))
  until [ "$(api_at "$new" -fsS "https://$new/.well-known/openid-configuration" 2>/dev/null | jsonq 'd.get("issuer")' 2>/dev/null)" = "https://$new" ]; do
    [ "$SECONDS" -lt "$end" ] || die "the discovery document should name https://$new within 3 minutes (the agent's sync, then Nomad's restart)"
    sleep 5
  done
  vm sudo grep -qx "  oidc_issuer = \"https://$new\"" /etc/nomad.d/nomad.hcl || die "nomad.hcl should set oidc_issuer to https://$new"
  end=$((SECONDS + 60))
  until app_answers; do
    [ "$SECONDS" -lt "$end" ] || die "whoami should answer after the switch"
    sleep 3
  done
  [ "$(traefik_alloc)" = "$alloc0" ] || die "Traefik's allocation changed during the switch: nothing should have restarted it"

  say "password sign-in works at $new"
  hdr="$(vm curl -ksS --max-time 10 --resolve "$new:443:127.0.0.1" -D - -o /dev/null --data-urlencode "email=$EMAIL" --data-urlencode "password=$PASSWORD" "https://$new/login")"
  grep -qi '^location: /apps' <<<"$hdr" || die "signing in at $new didn't redirect to /apps:\n$hdr"
  grep -qi '^set-cookie: __Host-caravana_session=.*Secure' <<<"$hdr" || die "signing in at $new should set the __Host- session cookie:\n$hdr"

  say "a rerun of the installer keeps $new"
  out="$(install "$ver")" || { echo "$out"; die "the rerun failed"; }
  vm sudo grep -qx "CARAVANA_PUBLIC_URL=https://$new" /etc/caravana/caravana.env || die "the rerun put the old domain back in caravana.env"
  vm sudo grep -qx "CARAVANA_DOMAIN=$new" /var/lib/caravana-host/install.env || die "the rerun put the old domain back in install.env"
  end=$((SECONDS + 90))
  until [ "$(vm_curl -o /dev/null -w '%{http_code}' --resolve "$new:443:127.0.0.1" "https://$new/v1/health")" = 200 ]; do
    [ "$SECONDS" -lt "$end" ] || die "https://$new/v1/health should answer 200 after the rerun"
    sleep 3
  done
  hdr="$(vm_curl -D - -o /dev/null "https://$DOMAIN/apps" | tr -d '\r')"
  [ "$(sed -n '1s/^[^ ]* \([0-9]*\).*/\1/p' <<<"$hdr")" = 308 ] || die "after the rerun the old domain's /apps should still answer 308:\n$hdr"
  api_at "$new" -fsS "https://$new/v1/tokens" >/dev/null || die "the API token should still work at $new"
}

# refuses LABEL EXPECTED ARGS...: the installer exits 2 and says EXPECTED.
refuses() {
  local label="$1" expected="$2" out code
  shift 2
  set +e
  out="$(vm sudo bash "$WORK/$V1/install.sh" --from "$WORK/$V1" "$@" 2>&1)"
  code=$?
  set -e
  [ "$code" = 2 ] || die "$label: install.sh should exit 2, got $code:\n$out"
  grep -qF -- "$expected" <<<"$out" || die "$label: the refusal should say '$expected':\n$out"
}

cleanup() {
  if [ "${KEEP:-0}" = 1 ]; then
    echo "kept the VM: limactl shell $NAME"
  else
    limactl delete --force "$NAME" >/dev/null 2>&1 || true
  fi
}

# release VERSION: build a release into $WORK/VERSION.
release() { "$ROOT/tools/release.sh" build "$1" "$WORK/$1" >/dev/null; }

# broken VERSION DONOR: a release that doesn't come up: its installer and its agent work (feature 031
# runs the release's own binary as the agent before Caravana starts, so a binary that can't run at all
# would stop the install before anything was replaced), but its Caravana is the binary of DONOR, which
# answers its health check with DONOR's version, never VERSION's. Checksums made to match, and signed.
broken() {
  local v="$1" donor="$2" arch dir
  release "$v"
  for arch in amd64 arm64; do
    dir="$(mktemp -d)"
    tar -xzf "$WORK/$v/caravana_${v}_linux_${arch}.tar.gz" -C "$dir"
    mkdir "$dir/donor"
    tar -xzf "$WORK/$donor/caravana_${donor}_linux_${arch}.tar.gz" -C "$dir/donor"
    cp "$dir/donor/caravana_${donor}_linux_${arch}/caravana" "$dir/caravana_${v}_linux_${arch}/caravana"
    COPYFILE_DISABLE=1 tar --no-xattrs --no-mac-metadata -C "$dir" -czf "$WORK/$v/caravana_${v}_linux_${arch}.tar.gz" "caravana_${v}_linux_${arch}"
    rm -rf "$dir"
  done
  (cd "$WORK/$v" && shasum -a 256 install.sh "caravana_${v}_linux_amd64.tar.gz" "caravana_${v}_linux_arm64.tar.gz" >SHA256SUMS)
  "$ROOT/tools/release.sh" sign "$WORK/$v"
}

# unsigned VERSION DIR: a copy of VERSION's release in DIR whose SHA256SUMS the release key didn't sign:
# one more line, and the signature of the original.
unsigned() {
  rm -rf "$2" && cp -R "$WORK/$1" "$2"
  echo "0000000000000000000000000000000000000000000000000000000000000000  extra" >>"$2/SHA256SUMS"
}

# install VERSION [ARGS]: run that release's installer in the VM; prints its output.
install() {
  local v="$1"
  shift
  vm sudo bash "$WORK/$v/install.sh" --from "$WORK/$v" "$@"
}

# app_answers: whoami answers through Traefik.
app_answers() { grep -q '^200$' < <(vm_curl -o /dev/null -w '%{http_code}' "https://$APP/"); }

# watch_app FILE: count whoami's failed answers, one try every half second, until FILE is gone.
watch_app() {
  local flag="$1" fails=0
  while [ -e "$flag" ]; do
    app_answers || fails=$((fails + 1))
    sleep 0.5
  done
  echo "$fails"
}

api() { vm_curl -H "Authorization: Bearer $TOKEN" "$@"; }

# ---- feature 030: updating from the API, through the root updater -----------------------------

# A real release version for each of the three releases the update steps use. Caravana calls a
# 0.0.0-dev.* build a development build and refuses to update it, so these are plain 0.0.N.
SERVE_PORT=8099
# The last release whose updater checks no signature (before task 48w3): the first update of every server
# that runs it is made by that updater.
EARLIER_UPDATER=v0.25.2
RELEASE_URL="http://127.0.0.1:$SERVE_PORT/repos/x/releases/latest"

# serve_release VERSION: lay a release's files out as GitHub serves them: download/v<version>/<file>.
serve_release() {
  local v="$1" dir="$WORK/served/download/v$1"
  mkdir -p "$dir"
  cp "$WORK/$v/install.sh" "$WORK/$v/SHA256SUMS" "$WORK/$v/SHA256SUMS.sig" "$WORK/$v/caravana_${v}_linux_amd64.tar.gz" \
    "$WORK/$v/caravana_${v}_linux_arm64.tar.gz" "$dir/"
}

# crafted_request VERSION: write a request for VERSION as Caravana would, with no run behind it, and
# print its ID.
crafted_request() {
  local id
  id="$(printf '%032x' "$(( $(date +%s) * 1000 + RANDOM % 1000 ))")"
  printf 'ID=%s\nVERSION=%s\n' "$id" "$1" >"$WORK/request"
  vm sudo install -m 0600 -o caravana -g caravana "$WORK/request" /var/lib/caravana/update-request
  printf '%s' "$id"
}

# serve_latest VERSION: make the fake "latest release" answer name VERSION.
serve_latest() {
  mkdir -p "$WORK/served/repos/x/releases"
  printf '{"tag_name":"v%s","html_url":"https://github.com/Cosmic-Chimps/caravana/releases/tag/v%s","body":"A release for the installer test.","published_at":"2026-11-06T12:00:00Z","draft":false,"prerelease":false}\n' \
    "$1" "$1" >"$WORK/served/repos/x/releases/latest"
}

# start_server: serve $WORK/served inside the VM on loopback, so the updater and Caravana's release
# check have a "GitHub" to ask. Extensionless files (the fake latest release) are sent as JSON.
start_server() {
  cat >"$WORK/serve.py" <<'PY'
import functools
import http.server
import sys

handler = http.server.SimpleHTTPRequestHandler
handler.extensions_map = {**handler.extensions_map, "": "application/json"}
http.server.ThreadingHTTPServer(
    ("127.0.0.1", int(sys.argv[2])), functools.partial(handler, directory=sys.argv[1])
).serve_forever()
PY
  vm sh -c "setsid python3 '$WORK/serve.py' '$WORK/served' $SERVE_PORT >/dev/null 2>&1 </dev/null &"
  local end=$((SECONDS + 15))
  until vm curl -fsS --max-time 2 -o /dev/null "$RELEASE_URL"; do
    [ "$SECONDS" -lt "$end" ] || die "the test release server doesn't answer on $RELEASE_URL"
    sleep 1
  done
}

# point_at_server: Caravana asks the test server for the latest release (a systemd drop-in, so the
# unit is the one the installer wrote), and the updater downloads from it (its root-owned test file).
point_at_server() {
  printf '[Service]\nEnvironment=CARAVANA_RELEASE_URL=%s\n' "$RELEASE_URL" >"$WORK/test.conf"
  printf 'CARAVANA_UPDATE_RELEASES=http://127.0.0.1:%s/download\n' "$SERVE_PORT" >"$WORK/update.env"
  vm sudo install -D -m 0644 -o root -g root "$WORK/test.conf" /etc/systemd/system/caravana.service.d/test.conf
  vm sudo install -D -m 0644 -o root -g root "$WORK/update.env" /etc/caravana/update.env
  vm sudo systemctl daemon-reload
}

# run_field FIELD: one string field of "run" in GET /v1/updates, or nothing (Caravana may be down).
run_field() {
  api -fsS "https://$DOMAIN/v1/updates" 2>/dev/null | grep -o '"run":{[^}]*}' | grep -o "\"$1\":\"[^\"]*\"" | head -1 | cut -d'"' -f4 || true
}

# wait_run STATE SECONDS: wait until the run in GET /v1/updates is in STATE.
wait_run() {
  local want="$1" end=$((SECONDS + $2)) got=""
  until [ "$got" = "$want" ]; do
    [ "$SECONDS" -lt "$end" ] || die "the update run should be $want within $2 s; last seen: ${got:-nothing}\n$(api -sS "https://$DOMAIN/v1/updates" 2>&1 | head -c 1500)"
    sleep 5
    got="$(run_field state)"
  done
}

# wait_health VERSION SECONDS: wait until Caravana's health check answers VERSION.
wait_health() {
  local end=$((SECONDS + $2))
  until grep -q "\"version\":\"$1\"" < <(vm_curl "https://$DOMAIN/v1/health" 2>/dev/null); do
    [ "$SECONDS" -lt "$end" ] || die "Caravana should answer $1 within $2 s"
    sleep 3
  done
}

# wait_status ID STATE SECONDS: wait until the updater's status file is for ID and in STATE. It
# leaves the file in UPDATER_STATUS.
UPDATER_STATUS=""
wait_status() {
  local end=$((SECONDS + $3))
  until UPDATER_STATUS="$(vm sudo cat /var/lib/caravana-update/status 2>/dev/null)" &&
    grep -qx "ID=$1" <<<"$UPDATER_STATUS" && grep -qx "STATE=$2" <<<"$UPDATER_STATUS"; do
    [ "$SECONDS" -lt "$end" ] || die "the updater's status should be $2 for $1 within $3 s:\n$UPDATER_STATUS"
    sleep 3
  done
}

# post_run VERSION: POST /v1/updates/runs. Leaves the status in POST_CODE and the answer in POST_BODY.
POST_CODE="" POST_BODY=""
post_run() {
  local resp
  resp="$(api -X POST -H 'Content-Type: application/json' -w '\n%{http_code}' "https://$DOMAIN/v1/updates/runs" -d "{\"version\":\"$1\"}")" || resp=$'\n000'
  POST_CODE="${resp##*$'\n'}"
  POST_BODY="${resp%$'\n'*}"
}

# request_update VERSION: check for releases, then ask for the update until Caravana accepts it. The
# check runs on its own; until it has seen the release the answer is 409 update_not_offered.
request_update() {
  local end=$((SECONDS + 150))
  while :; do
    api -o /dev/null -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/updates/check" -d '{"what":"release"}' || true
    post_run "$1"
    [ "$POST_CODE" = 202 ] && return 0
    if [ "$POST_CODE" != 409 ] || ! grep -q '"code":"update_not_offered"' <<<"$POST_BODY" || [ "$SECONDS" -ge "$end" ]; then
      die "POST /v1/updates/runs for $1 answered $POST_CODE: $POST_BODY"
    fi
    sleep 10
  done
}

# check_console_update U1 U2 UBAD: the console's update path, end to end, on the VM that runs the
# earlier steps. U1 and U2 are good releases, UBAD one whose Caravana exits at once.
check_console_update() {
  local u1="$1" u2="$2" ubad="$3" out id i
  local flag="$WORK/watching-update" fails

  say "update: the test release server, and Caravana and the updater pointed at it"
  serve_release "$u1"
  serve_release "$u2"
  serve_latest "$u2"
  start_server
  point_at_server

  say "update: install $u1 by hand; it brings the updater and its timer"
  out="$(install "$u1")" || { echo "$out"; die "install $u1"; }
  wait_health "$u1" 60
  [ "$(vm sudo cat /var/lib/caravana-update/updater)" = 1 ] || die "/var/lib/caravana-update/updater should say 1"
  vm sudo test -x /usr/local/libexec/caravana-update || die "the updater script isn't installed and executable"
  [ "$(vm stat -c '%U %a' /usr/local/libexec/caravana-update)" = "root 755" ] || die "the updater script should be root 0755"
  [ "$(vm stat -c '%U %a' /var/lib/caravana-update)" = "root 755" ] || die "/var/lib/caravana-update should be root 0755"
  [ "$(vm sudo stat -c '%U %a' /var/lib/caravana-update/logs)" = "root 700" ] || die "/var/lib/caravana-update/logs should be root 0700"
  vm systemctl is-active --quiet caravana-update.timer || die "caravana-update.timer isn't active"
  vm systemctl is-enabled --quiet caravana-update.timer || die "caravana-update.timer isn't enabled"
  grep -q '"installed":true' < <(api -fsS "https://$DOMAIN/v1/updates") || die "GET /v1/updates should say the updater is installed"

  say "update: a crafted request runs nothing"
  id="$(printf '%032x' "$(date +%s)")"
  printf 'ID=%s\nVERSION=%s\n' "$id" '0.0.1;touch /tmp/pwned' >"$WORK/request"
  vm sudo install -m 0600 -o caravana -g caravana "$WORK/request" /var/lib/caravana/update-request
  wait_status "$id" refused 120
  grep -q '^REASON=The request.s version isn.t a release version\.$' <<<"$UPDATER_STATUS" ||
    die "a crafted version should be refused as not a release version:\n$UPDATER_STATUS"
  grep -q '^VERSION=$' <<<"$UPDATER_STATUS" || die "the status shouldn't repeat the request's version:\n$UPDATER_STATUS"
  [ "$(vm readlink /opt/caravana/current)" = "$u1" ] || die "a refused request changed what runs"
  vm test ! -e /tmp/pwned || die "the crafted version ran something"
  vm sudo rm -f /var/lib/caravana/update-request

  # A symlink to a file root can read: no new status, and the journal says it isn't a plain file.
  local before
  before="$(vm sudo cat /var/lib/caravana-update/status)"
  vm sudo ln -s /etc/shadow /var/lib/caravana/update-request
  local end=$((SECONDS + 120)) journal=""
  until journal="$(vm sudo journalctl -u caravana-update -o cat --since=-3min)" && grep -q "isn't a plain file" <<<"$journal"; do
    [ "$SECONDS" -lt "$end" ] || die "the updater should log that a symlinked request isn't a plain file:\n$journal"
    sleep 5
  done
  [ "$(vm sudo cat /var/lib/caravana-update/status)" = "$before" ] || die "a symlinked request changed the status"
  ! grep -q '^root:' <<<"$journal" || die "the updater printed a line of /etc/shadow"
  vm sudo rm -f /var/lib/caravana/update-request

  # The updater every server has before its first signed release downloads no signature: the first
  # update runs the new installer without one, and the installer must fetch it and check it.
  say "update: an updater from before signed releases ($EARLIER_UPDATER) updates to a signed $u2"
  git -C "$ROOT" show "$EARLIER_UPDATER:deploy/install/caravana-update.sh" >"$WORK/earlier-updater"
  ! grep -q RELEASE_KEY "$WORK/earlier-updater" || die "$EARLIER_UPDATER's updater already checks signatures: pick an earlier tag"
  vm sudo install -m 0755 -o root -g root "$WORK/earlier-updater" /usr/local/libexec/caravana-update

  say "update: from the API to $u2, with whoami answering throughout"
  touch "$flag"
  watch_app "$flag" >"$WORK/fails" &
  request_update "$u2"
  id="$(grep -o '"id":"[0-9a-f]\{32\}"' <<<"$POST_BODY" | head -1 | cut -d'"' -f4)"
  [ -n "$id" ] || die "the 202 answer has no run id: $POST_BODY"
  grep -q '"state":"requested"' <<<"$POST_BODY" || die "the new run should be requested: $POST_BODY"
  post_run "$u2"
  { [ "$POST_CODE" = 409 ] && grep -q '"code":"update_running"' <<<"$POST_BODY"; } ||
    die "a second request at once should be 409 update_running, got $POST_CODE: $POST_BODY"
  wait_health "$u2" 240
  wait_run updated 120
  rm -f "$flag"
  wait
  fails="$(cat "$WORK/fails")"
  [ "$fails" = 0 ] || die "whoami failed $fails times during the update"
  [ "$(vm readlink /opt/caravana/current)" = "$u2" ] || die "current should point at $u2"
  i=0
  until vm sudo test ! -e /var/lib/caravana/update-request; do
    i=$((i + 1))
    [ "$i" -lt 10 ] || die "Caravana didn't remove the update request once the run ended"
    sleep 3
  done
  out="$(vm sudo cat /var/lib/caravana-update/status)"
  if ! { grep -qx "ID=$id" <<<"$out" && grep -qx "STATE=updated" <<<"$out" && grep -qx "FROM=$u1" <<<"$out" && grep -qx "VERSION=$u2" <<<"$out"; }; then
    die "the updater's status should say $u1 updated to $u2 for run $id:\n$out"
  fi
  vm sudo test -s "/var/lib/caravana-update/logs/$id.log" || die "the installer's log of run $id is missing"
  [ "$(vm sudo stat -c '%a' "/var/lib/caravana-update/logs/$id.log")" = 600 ] || die "the log should be 0600"
  api -fsS -o /dev/null "https://$DOMAIN/v1/tokens" || die "the API token didn't survive the update"
  vm sudo grep -q '^RELEASE_KEY=MCowBQYDK2VwAyEA' /usr/local/libexec/caravana-update ||
    die "the update to $u2 should have put its own updater, which checks signatures, in place"

  say "update: a release whose SHA256SUMS the release key didn't sign is refused, and nothing changes"
  serve_release "$ubad"
  unsigned "$ubad" "$WORK/unsigned-$ubad"
  cp "$WORK/unsigned-$ubad/SHA256SUMS" "$WORK/served/download/v$ubad/SHA256SUMS"
  id="$(crafted_request "$ubad")"
  wait_status "$id" refused 120
  grep -q "^REASON=caravana $ubad's SHA256SUMS isn't signed by Caravana's release key; nothing was installed\.$" <<<"$UPDATER_STATUS" ||
    die "an unsigned release should be refused as not signed:\n$UPDATER_STATUS"
  [ "$(vm readlink /opt/caravana/current)" = "$u2" ] || die "a refused release changed what runs"
  vm sudo rm -f /var/lib/caravana/update-request

  say "update: a broken $ubad is rolled back to $u2, and the owner is told"
  serve_release "$ubad"
  serve_latest "$ubad"
  # Check now runs at most once per 10 minutes, which the first update's check may still hold.
  # Caravana's own first check comes a minute after it starts, whatever that limit says, so a
  # restart makes it see $ubad within request_update's wait.
  vm sudo systemctl restart caravana
  wait_health "$u2" 60
  request_update "$ubad"
  id="$(grep -o '"id":"[0-9a-f]\{32\}"' <<<"$POST_BODY" | head -1 | cut -d'"' -f4)"
  wait_status "$id" rolled_back 360
  grep -q "^REASON=.*$u2 runs again" <<<"$UPDATER_STATUS" || die "the rolled back status should say $u2 runs again:\n$UPDATER_STATUS"
  wait_health "$u2" 120
  wait_run rolled_back 120
  [ -n "$(run_field reason)" ] || die "the rolled back run should have a reason"
  api -fsS -o /dev/null "https://$DOMAIN/v1/tokens" || die "the data didn't come back with $u2"
  out="$(api -fsS "https://$DOMAIN/v1/attention")"
  grep -q '"kind":"caravana_update_failed"' <<<"$out" || die "GET /v1/attention should have a caravana_update_failed item:\n$out"
  vm sudo test ! -e /var/lib/caravana/update-request || die "the rolled back run's request is still there"

  say "update: --manual-updates: the API and the updater refuse, and --console-updates undoes it"
  out="$(install "$u2" --manual-updates)" || { echo "$out"; die "install $u2 --manual-updates"; }
  vm sudo grep -qx CARAVANA_UPDATES=manual /var/lib/caravana-host/install.env || die "install.env should say CARAVANA_UPDATES=manual"
  vm sudo grep -qx CARAVANA_UPDATES=manual /etc/caravana/caravana.env || die "caravana.env should say CARAVANA_UPDATES=manual"
  wait_health "$u2" 60
  grep -q '"manual":true' < <(api -fsS "https://$DOMAIN/v1/updates") || die "GET /v1/updates should say updates are manual"
  post_run "$ubad"
  { [ "$POST_CODE" = 409 ] && grep -q '"code":"update_unavailable"' <<<"$POST_BODY" && grep -q 'Updates are manual' <<<"$POST_BODY"; } ||
    die "under --manual-updates a request should be 409 update_unavailable saying updates are manual, got $POST_CODE: $POST_BODY"
  # Caravana could be made to write a request anyway: the updater refuses it on its own side.
  id="$(crafted_request "$ubad")"
  wait_status "$id" refused 120
  grep -q '^REASON=Updates are manual on this server' <<<"$UPDATER_STATUS" ||
    die "under --manual-updates the updater should refuse, saying updates are manual:\n$UPDATER_STATUS"
  [ "$(vm readlink /opt/caravana/current)" = "$u2" ] || die "a refused request changed what runs"
  vm sudo rm -f /var/lib/caravana/update-request
  out="$(install "$u2" --console-updates)" || { echo "$out"; die "install $u2 --console-updates"; }
  vm sudo grep -qx CARAVANA_UPDATES=console /var/lib/caravana-host/install.env || die "install.env should say CARAVANA_UPDATES=console"
  wait_health "$u2" 60
  grep -q '"manual":false' < <(api -fsS "https://$DOMAIN/v1/updates") || die "GET /v1/updates should say updates aren't manual any more"

  say "update: put the test wiring away"
  vm sudo rm -rf /etc/systemd/system/caravana.service.d /etc/caravana/update.env
  vm sudo systemctl daemon-reload
  vm sudo pkill -f '[s]erve\.py' || true
}

V1="" ADDR="" OS_ID=""

# start_vm: a fresh VM of $IMAGE. Sets OS_ID and ADDR.
start_vm() {
  say "a fresh $IMAGE VM"
  limactl delete --force "$NAME" >/dev/null 2>&1 || true
  limactl start --name "$NAME" --tty=false --cpus 2 --memory 2 --containerd none "template:$IMAGE" >/dev/null
  # What the VM says it is (ID of /etc/os-release): the Updates page must name the same.
  # shellcheck disable=SC2016 # $ID expands inside the VM
  OS_ID="$(vm sh -c '. /etc/os-release && echo "$ID"')"
  [ -n "$OS_ID" ] || die "can't read the VM's /etc/os-release"
  # The address other servers would reach this one at (--address), so the run needs no lookup of a public IP.
  ADDR="$(vm ip -4 -o route get 1.1.1.1 | sed -n 's/.* src \([0-9.]*\).*/\1/p')"
  [ -n "$ADDR" ] || die "can't find the VM's address"
}

# deploy_whoami: deploy whoami on $APP and wait until it answers through Traefik.
deploy_whoami() {
  api -o /dev/null -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/whoami/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "web", "image": "traefik/whoami:latest",
      "ports": [{"name": "http", "containerPort": 80}],
      "domains": [{"host": "'"$APP"'", "port": "http"}],
      "health": {"path": "/", "interval": "5s", "timeout": "2s"}}]}'
  local end=$((SECONDS + 180))
  until app_answers; do
    [ "$SECONDS" -lt "$end" ] || die "whoami didn't answer within 3 minutes"
    sleep 3
  done
}

# ---- feature 063: Caravana's own backup, and its restore on a new installation ----------------

RESTORE_S3_IMAGE="rclone/rclone@sha256:7cbeec24a44f206067597c0368be4de90ae19a64d5113c7d1938bd737a81e466" # nomadjob.DefaultBackupImage
RESTORE_ACCESS_KEY=RESTOREKEY
RESTORE_SECRET_KEY=restore-secret-key-sentinel
RESTORE_GREETING=hello-from-the-restore-sentinel

# restore_wait_status PATH EXPR WANT: wait until the API's answer at PATH has EXPR equal to WANT (three minutes).
restore_wait_status() {
  local path="$1" expr="$2" want="$3" end=$((SECONDS + 180)) got=""
  until [ "$got" = "$want" ]; do
    got="$(api -fsS "https://$DOMAIN$path" 2>/dev/null | jsonq "$expr" 2>/dev/null || true)"
    [ "$SECONDS" -lt "$end" ] || die "$path: $expr is '$got', not '$want', after 3 minutes"
    sleep 3
  done
}

# check_restore_host VERSION: whoami (with a secret) is deployed, Caravana backs itself up to a bucket on the VM
# with a new recovery key, the installation is uninstalled with its data purged and whoami's job, its secret and
# the destination's variable are deleted from Nomad, and the installer's --restore brings it back: the
# refusals first (a bad key, a host that already runs Caravana), then the restore with the secrets only in the
# command's environment. The same API token works afterwards (the database came back), whoami is deployed
# again by the restore with its secret rendered, and the destination's key is in Nomad again.
check_restore_host() {
  local v="$1" key out end log status att code renv
  say "a bucket for Caravana's backup: rclone's S3 server on the VM"
  vm sudo mkdir -p /var/lib/restore-s3/backups
  vm sudo docker rm -f restore-s3 >/dev/null 2>&1 || true
  vm sudo docker run -d --name restore-s3 --network host -v /var/lib/restore-s3:/data "$RESTORE_S3_IMAGE" \
    serve s3 /data --addr 127.0.0.1:9000 --auth-key "$RESTORE_ACCESS_KEY,$RESTORE_SECRET_KEY" >/dev/null
  end=$((SECONDS + 60))
  until vm curl -s -o /dev/null http://127.0.0.1:9000/; do
    [ "$SECONDS" -lt "$end" ] || die "the S3 server on the VM never answered"
    sleep 1
  done

  say "whoami with a secret, a destination, a recovery key and the backup it makes"
  local out dep
  out="$(api -fsS -X POST -H 'Content-Type: application/json' "https://$DOMAIN/v1/apps/whoami/deployments" -d '{
    "source": {"kind": "image"},
    "services": [{"name": "web", "image": "traefik/whoami:latest",
      "ports": [{"name": "http", "containerPort": 80}],
      "domains": [{"host": "'"$APP"'", "port": "http"}],
      "secrets": [{"name": "GREETING", "value": "'"$RESTORE_GREETING"'"}],
      "health": {"path": "/", "interval": "5s", "timeout": "2s"}}]}')" || die "deploying whoami failed"
  dep="$(jsonq 'd["id"]' <<<"$out")"
  # Copies answer before the deployment is recorded healthy (blue/green promotion). A backup taken in between
  # holds it as running, the restore fails it as interrupted, and an app with no healthy deployment is skipped:
  # so the backup waits for the record, as a real one would need to.
  restore_wait_status "/v1/apps/whoami/deployments/$dep" 'd["status"]' healthy
  app_answers || die "whoami's deployment is healthy but whoami doesn't answer"
  api -fsS -o /dev/null -X PUT -H 'Content-Type: application/json' "https://$DOMAIN/v1/backups/destinations/main" -d '{
    "endpoint": "http://127.0.0.1:9000", "region": "us-east-1", "bucket": "backups", "prefix": "caravana",
    "accessKeyId": "'"$RESTORE_ACCESS_KEY"'", "secretAccessKey": "'"$RESTORE_SECRET_KEY"'", "default": true}' ||
    die "saving the backup destination"
  key="$(api -fsS -X POST "https://$DOMAIN/v1/self-backups/recovery-key" | jsonq 'd["recoveryKey"]')"
  [[ "$key" =~ ^cvrk_[a-z2-7]{58}$ ]] || die "no recovery key came back"
  # The key made a backup at once; wait for it to be in the bucket.
  restore_wait_status /v1/self-backups 'd["last"]["status"] if d["last"] else ""' succeeded
  [ -n "$(vm sudo find /var/lib/restore-s3/backups -name '*.cvbackup')" ] || die "no .cvbackup in the bucket"
  # Nothing the backup holds is readable in it.
  [ -z "$(vm sudo grep -rl -e "$RESTORE_GREETING" /var/lib/restore-s3/backups || true)" ] || die "the backup holds a secret in the clear"

  say "the refusals: a host that already runs Caravana, a mistyped recovery key, a recovery key as an option"
  V1="$v"
  refuses "--restore on a host that runs Caravana" "already runs on this server" --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR" \
    --restore latest --restore-endpoint http://127.0.0.1:9000 --restore-bucket backups --restore-access-key-id "$RESTORE_ACCESS_KEY"
  refuses "a recovery key as an option" "never an option" --email "$EMAIL" --restore latest "$key"
  refuses "--restore-bucket without --restore" "go with --restore" --email "$EMAIL" --restore-bucket backups
  refuses "--restore with --join" "can't go with --join" --restore latest --join cvjn_x --url https://x.example.com

  say "Caravana's data is lost: uninstall with --purge, and delete whoami and the destination's key from Nomad"
  vm sudo bash "$WORK/$v/install.sh" --from "$WORK/$v" --uninstall --purge >/dev/null
  vm sudo caravana-nomad job stop -purge whoami >/dev/null
  vm sudo caravana-nomad var purge nomad/jobs/whoami/web >/dev/null
  vm sudo caravana-nomad var purge caravana/backup-destinations/main >/dev/null
  vm sudo test ! -e /var/lib/caravana/caravana.db || die "--purge left the database"
  ! app_answers || die "whoami still answers after its job was stopped"

  say "a mistyped recovery key is refused before anything changes"
  set +e
  out="$(vm sudo env CARAVANA_RESTORE_SECRET_KEY="$RESTORE_SECRET_KEY" CARAVANA_RECOVERY_KEY=cvrk_abc bash "$WORK/$v/install.sh" --from "$WORK/$v" \
    --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR" --restore latest --restore-endpoint http://127.0.0.1:9000 \
    --restore-bucket backups --restore-prefix caravana --restore-access-key-id "$RESTORE_ACCESS_KEY" 2>&1)"
  code=$?
  set -e
  if [ "$code" != 2 ] || ! grep -q "isn't a recovery key" <<<"$out"; then die "a mistyped key: exit $code:\n$out"; fi
  vm sudo test ! -e /var/lib/caravana/caravana.db || die "the refused restore left a database"

  say "--restore latest: the secrets in files only root reads, named by the _FILE variables"
  printf '%s\n' "$RESTORE_SECRET_KEY" | vm sudo sh -c 'umask 077; cat >/root/restore-secret-key'
  printf '%s\n' "$key" | vm sudo sh -c 'umask 077; cat >/root/recovery-key'
  out="$(vm sudo env CARAVANA_RESTORE_SECRET_KEY_FILE=/root/restore-secret-key CARAVANA_RECOVERY_KEY_FILE=/root/recovery-key bash "$WORK/$v/install.sh" --from "$WORK/$v" \
    --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR" --restore latest --restore-endpoint http://127.0.0.1:9000 \
    --restore-bucket backups --restore-prefix caravana --restore-access-key-id "$RESTORE_ACCESS_KEY" 2>&1)" || { echo "$out"; die "the restoring install"; }
  grep -q "Restored caravana/_caravana/" <<<"$out" || die "the install didn't say what it restored:\n$out"
  for secret in "$key" "${key#cvrk_}" "$RESTORE_SECRET_KEY" "$RESTORE_GREETING"; do
    ! grep -qF -- "$secret" <<<"$out" || die "the installer printed a secret"
  done
  log="$(vm sudo journalctl -u caravana --no-pager)"
  for secret in "$RESTORE_SECRET_KEY" "$RESTORE_GREETING" "${key#cvrk_}"; do
    ! grep -qF -- "$secret" <<<"$log" || die "Caravana's log holds a secret"
  done

  say "the restored database: the same API token works, the owner is there, and the restore ran"
  api -fsS -o /dev/null "https://$DOMAIN/v1/tokens" || die "the API token from before doesn't work: the database didn't come back"
  status="$(vm sudo caravana admin status </dev/null)"
  grep -qF -- "$EMAIL" <<<"$status" || die "the owner isn't in the restored database"
  restore_wait_status /v1/self-restores/latest 'd["status"]' "done"
  restore_wait_status /v1/self-restores/latest '[i["status"] for i in d["items"] if i["app"]=="whoami"][0]' "done"
  end=$((SECONDS + 180))
  until app_answers; do
    [ "$SECONDS" -lt "$end" ] || die "whoami wasn't deployed again by the restore"
    sleep 3
  done
  # traefik/whoami is built from scratch (no printenv, no shell), so the secret is read from the environment
  # Nomad gave the container: the template renders it as env when the task starts. It is read into a variable
  # first: under pipefail, a grep -q that leaves early can fail a pipeline through SIGPIPE.
  # shellcheck disable=SC2016 # $(...) runs inside the VM
  renv="$(vm sudo sh -c 'docker inspect --format "{{range .Config.Env}}{{println .}}{{end}}" $(docker ps -q --filter name=web-)' 2>/dev/null)" || renv=""
  grep -qxF -- "GREETING=$RESTORE_GREETING" <<<"$renv" || die "whoami's secret wasn't rendered after the restore"
  [ "$(vm sudo caravana-nomad var get -item secretAccessKey caravana/backup-destinations/main 2>/dev/null)" = "$RESTORE_SECRET_KEY" ] ||
    die "the destination's secret key wasn't written back to Nomad"
  att="$(api -fsS "https://$DOMAIN/v1/attention")"
  ! grep -q self_backup_failed <<<"$att" || die "a false 'backup failed' item after the restore"
  vm sudo caravana-nomad status >/dev/null || die "Nomad isn't answering"
}

# main_restore: ONLY=restore. A fresh VM, one install, the admin and check_restore_host. KEEP=1 keeps the VM.
main_restore() {
  command -v limactl >/dev/null || die "Lima isn't installed"
  trap cleanup EXIT
  rm -rf "$WORK" && mkdir -p "$WORK"
  local v1 out
  v1="0.0.0-dev.$(date +%s)"
  V1="$v1"
  say "building release $v1"
  release "$v1"
  start_vm
  say "install $v1"
  out="$(install "$v1" --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR")" || { echo "$out"; die "install"; }
  printf '%s\n' "$PASSWORD" | vm sudo caravana admin init --email "$EMAIL" >/dev/null
  TOKEN="$(vm sudo caravana admin create-token --name install-test </dev/null)"
  say "Caravana's own backup, and its restore on a new installation (feature 063)"
  check_restore_host "$v1"
  echo "INSTALL TEST PASSED (restore, $IMAGE)"
}

# main_console_address: ONLY=console-address. A fresh VM, one install, the admin, whoami and
# check_console_address_host: about ten minutes instead of the whole run. KEEP=1 keeps the VM.
main_console_address() {
  command -v limactl >/dev/null || die "Lima isn't installed"
  trap cleanup EXIT
  rm -rf "$WORK" && mkdir -p "$WORK"
  local v1 out
  v1="0.0.0-dev.$(date +%s)"
  V1="$v1"
  say "building release $v1"
  release "$v1"
  start_vm
  say "install $v1"
  out="$(install "$v1" --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR")" || { echo "$out"; die "install"; }
  printf '%s\n' "$PASSWORD" | vm sudo caravana admin init --email "$EMAIL" >/dev/null
  TOKEN="$(vm sudo caravana admin create-token --name install-test </dev/null)"
  say "deploy whoami"
  deploy_whoami
  say "changing the console's address (feature 051)"
  check_console_address_host "$v1"
  echo "INSTALL TEST PASSED (console-address, $IMAGE)"
}

# main_security: ONLY=security. A fresh VM, one install, the admin and check_security: about ten minutes instead of
# the whole run. KEEP=1 keeps the VM.
main_security() {
  command -v limactl >/dev/null || die "Lima isn't installed"
  trap cleanup EXIT
  rm -rf "$WORK" && mkdir -p "$WORK"
  local v1 out
  v1="0.0.0-dev.$(date +%s)"
  V1="$v1"
  say "building release $v1"
  release "$v1"
  start_vm
  say "install $v1"
  out="$(install "$v1" --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR")" || { echo "$out"; die "install"; }
  printf '%s\n' "$PASSWORD" | vm sudo caravana admin init --email "$EMAIL" >/dev/null
  TOKEN="$(vm sudo caravana admin create-token --name install-test </dev/null)"
  say "the server's security as its agent reads it (feature 069)"
  check_security
  echo "INSTALL TEST PASSED (security, $IMAGE)"
}

# main_certificates: ONLY=certificates. A fresh VM, one install and feature 034's host checks: the rendered
# static configuration (the 023, 025 and 047 checks read it), an older Traefik job replaced, and
# check_certificates_host. About ten minutes. KEEP=1 keeps the VM.
main_certificates() {
  command -v limactl >/dev/null || die "Lima isn't installed"
  trap cleanup EXIT
  rm -rf "$WORK" && mkdir -p "$WORK"
  local v1 out
  v1="0.0.0-dev.$(date +%s)"
  V1="$v1"
  say "building release $v1"
  release "$v1"
  start_vm
  say "install $v1"
  out="$(install "$v1" --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR")" || { echo "$out"; die "install"; }
  printf '%s\n' "$PASSWORD" | vm sudo caravana admin init --email "$EMAIL" >/dev/null
  TOKEN="$(vm sudo caravana admin create-token --name install-test </dev/null)"
  say "Traefik's rendered configuration (features 023 and 025)"
  check_domains_host
  check_monitoring_host
  say "a Traefik job from before feature 034 is restarted once for the certificates, and says so"
  check_old_traefik_host "$v1"
  check_domains_host
  say "deploy whoami"
  deploy_whoami
  say "the access log in the rendered configuration (feature 047)"
  check_requests_host
  say "Traefik's policy, an uploaded certificate served on 443, and a covered ACME certificate dropped by a rerun (feature 034)"
  check_certificates_host "$v1"
  echo "INSTALL TEST PASSED (certificates, $IMAGE)"
}

main() {
  command -v limactl >/dev/null || die "Lima isn't installed"
  trap cleanup EXIT
  rm -rf "$WORK" && mkdir -p "$WORK"
  local base v1 v2 bad old out u1 u2 ubad
  base="$(date +%s)"
  old="0.0.0-dev.$((base - 1))" v1="0.0.0-dev.$base" v2="0.0.0-dev.$((base + 1))" bad="0.0.0-dev.$((base + 2))"
  V1="$v1"
  # Release versions for the update steps (0.0.N is newer than every 0.0.0-dev.*).
  u1="0.0.$base" u2="0.0.$((base + 1))" ubad="0.0.$((base + 2))"
  say "building releases $old, $v1, $v2 and a broken $bad"
  release "$old"
  release "$v1"
  release "$v2"
  broken "$bad" "$old"
  say "building the releases for the update steps: $u1, $u2 and a broken $ubad"
  release "$u1"
  release "$u2"
  broken "$ubad" "$u1"

  start_vm
  # What check_mesh_host asks of Nomad's RPC: a TLS handshake with the cluster's CA and no plain RPC.
  cat >"$WORK/rpc-tls.py" <<'PY'
import socket, ssl, sys

ctx = ssl.create_default_context(cafile="/etc/nomad.d/tls/ca.pem")
ctx.load_cert_chain("/etc/nomad.d/tls/agent.pem", "/etc/nomad.d/tls/agent-key.pem")
s = socket.create_connection(("10.98.0.1", 4647), 5)
s.sendall(b"\x04")  # Nomad's RPC type byte for "TLS follows"
t = ctx.wrap_socket(s, server_hostname="server.global.nomad")
print(t.version(), t.getpeercert()["subjectAltName"][0][1])
t.close()

plain = socket.create_connection(("10.98.0.1", 4647), 5)
plain.settimeout(5)
plain.sendall(b"\x01" + b"\x82\xa6Method\xabStatus.Ping\xa3Seq\x01")  # Nomad's plain RPC type, then a request
try:
    if plain.recv(100):
        sys.exit("plain RPC was answered")
except ConnectionError:
    pass
PY

  say "the installer refuses a version it wasn't built with"
  set +e
  vm sudo bash "$ROOT/deploy/install/install.sh" --email "$EMAIL" >/dev/null 2>&1
  [ $? = 2 ] || die "an install.sh without a version should exit 2"
  set -e

  say "the installer refuses a domain or email that isn't plain, and changes nothing"
  local bad_arg path
  # shellcheck disable=SC2016 # the $( ) is the point: it must reach the installer as text
  for bad_arg in "--domain=bad domain.test" '--domain=a$(id).test' "--domain=-a.test" "--email=a b@example.com" '--email=a$(id)@example.com' "--acme-email=a;b@example.com"; do
    set +e
    out="$(vm sudo bash "$WORK/$v1/install.sh" --from "$WORK/$v1" --email "$EMAIL" --domain "$DOMAIN" --acme none "${bad_arg%%=*}" "${bad_arg#*=}" 2>&1)"
    [ $? = 2 ] || { set -e; die "install.sh should refuse (exit 2) with ${bad_arg%%=*} '${bad_arg#*=}':\n$out"; }
    set -e
    grep -q -- "${bad_arg%%=*} is not" <<<"$out" || die "the refusal should name ${bad_arg%%=*}:\n$out"
  done
  say "the installer refuses the options of the other role and values that aren't plain, and changes nothing (feature 031)"
  local good_token
  good_token="cvjn_$(printf 'x%.0s' $(seq 43))"
  refuses "--join without --url" "--url is required" --join "$good_token"
  refuses "--url without --join, on a first server" "--url and --insecure are for --join" --email "$EMAIL" --url https://caravana.test
  refuses "--insecure on a first server" "--url and --insecure are for --join" --email "$EMAIL" --insecure
  refuses "a short join token" "--join is not a join token" --join cvjn_short --url https://caravana.test
  refuses "a join token with a bad character" "--join is not a join token" --join "cvjn_$(printf 'x%.0s' $(seq 42))!" --url https://caravana.test
  refuses "an http console" "--url must be https://" --join "$good_token" --url http://caravana.test
  refuses "a console with a path" "--url must be https://" --join "$good_token" --url https://caravana.test/console
  # shellcheck disable=SC2016 # the $( ) is the point: it must reach the installer as text
  refuses "a console that isn't a host name" "--url must be https://" --join "$good_token" --url 'https://a$(id).test'
  refuses "an address that isn't one" "--address is not" --join "$good_token" --url https://caravana.test --address 999.1.1.1
  refuses "a loopback address" "--address is not" --email "$EMAIL" --address 127.0.0.1
  refuses "--first with --join" "--first and --join" --first --join "$good_token" --url https://caravana.test
  refuses "--first options with --join" "are for the first server" --join "$good_token" --url https://caravana.test --email "$EMAIL"
  refuses "--leave with --uninstall" "not both" --leave --uninstall
  refuses "--manual-updates on a joining server" "are for the first server, which runs the console and the updater" --join "$good_token" --url https://caravana.test --manual-updates
  refuses "both update options" "say opposite things" --email "$EMAIL" --manual-updates --console-updates
  refuses "a stray join token" "looks like a join token" "$good_token"
  say "the installer refuses a system it isn't tested on, naming the supported ones, and changes nothing"
  # /etc/os-release says Rocky 9 for one call (the real file is kept in /tmp and put back; cp writes
  # through the symlink most images have).
  vm sudo sh -c 'cp /etc/os-release /tmp/os-release.real && printf "NAME=\"Rocky Linux\"\nID=\"rocky\"\nVERSION_ID=\"9.4\"\n" >/etc/os-release'
  refuses "Rocky 9" "this is rocky 9.4; Caravana installs on Ubuntu 24.04 LTS, Ubuntu 26.04 LTS, Debian 12 and Debian 13 (amd64 or arm64)" --email "$EMAIL"
  vm sudo sh -c 'cp /tmp/os-release.real /etc/os-release && rm -f /tmp/os-release.real'
  # shellcheck disable=SC2016 # $ID expands inside the VM
  [ "$(vm sh -c '. /etc/os-release && echo "$ID"')" = "$OS_ID" ] || die "/etc/os-release wasn't put back"
  out="$(vm sudo bash "$WORK/$v1/install.sh" --from "$WORK/$v1" --leave)" || die "--leave on a host that never installed anything should exit 0"
  grep -q "nothing to leave" <<<"$out" || die "--leave on a fresh host should say there is nothing to leave:\n$out"
  ! grep -q "$good_token" <<<"$(vm sudo bash "$WORK/$v1/install.sh" --from "$WORK/$v1" --join "$good_token" --url https://caravana.test --email "$EMAIL" 2>&1 || true)" ||
    die "a refusal printed the join token"
  for path in /etc/caravana /var/lib/caravana-host /opt/caravana /etc/nomad.d /etc/caravana-node /usr/local/libexec/caravana-node; do
    vm test ! -e "$path" || die "a refused install changed the host: $path exists"
  done

  say "install $v1"
  out="$(install "$v1" --email "$EMAIL" --domain "$DOMAIN" --acme none --address "$ADDR")" || { echo "$out"; die "install"; }
  ! grep -q 'cvnd_' <<<"$out" || die "the installer printed a node token"
  grep -q "Create the admin: sudo caravana admin init --email $EMAIL" <<<"$out" ||
    die "without a terminal the installer should print the admin command:\n$out"
  grep -q "\"version\":\"$v1\"" < <(vm_curl "https://$DOMAIN/v1/health") || die "the console doesn't answer over HTTPS with $v1"

  say "the admin, and signing in through Traefik"
  printf '%s\n' "$PASSWORD" | vm sudo caravana admin init --email "$EMAIL" >/dev/null
  out="$(vm_curl -D - -o /dev/null --data-urlencode "email=$EMAIL" --data-urlencode "password=$PASSWORD" "https://$DOMAIN/login")"
  grep -qi '^location: /apps' <<<"$out" || die "sign-in didn't redirect to /apps:\n$out"
  grep -qi '^set-cookie: __Host-caravana_session=.*Secure' <<<"$out" ||
    die "behind Traefik the session cookie should be __Host- and Secure:\n$out"

  say "services may burst into spare memory"
  grep -Eq '^Memory Oversubscription +=+ +true' < <(vm sudo caravana-nomad operator scheduler get-config) ||
    die "the installer didn't turn on memory oversubscription"

  say "the certificate settings, the edge address and Team only's file provider (feature 023)"
  check_domains_host
  say "the Docker root, node:read and Traefik's request numbers (feature 025)"
  check_monitoring_host
  say "the private network, Nomad's certificates, the cluster's variables and the registered server (feature 031)"
  check_mesh_host
  say "a rerun changes nothing"
  out="$(install "$v1")"
  grep -q '^changed: $' <<<"$out" || die "a rerun with nothing new changed: $(grep '^changed:' <<<"$out")"
  ! grep -q 'Traefik is restarted once' <<<"$out" || die "a rerun said Traefik is restarted:\n$out"
  ! grep -q 'Nomad restarts twice' <<<"$out" || die "a rerun said Nomad restarts:\n$out"
  out="$(install "$v1" --first)"
  grep -q '^changed: $' <<<"$out" || die "a rerun with --first changed: $(grep '^changed:' <<<"$out")"
  check_domains_host
  check_monitoring_host
  check_mesh_host
  say "the other role's options are refused on a first server, and --uninstall's partner --leave too"
  refuses "--join on a first server" "this is the first server of its cluster" --join "$good_token" --url https://caravana.test
  refuses "--leave on a first server" "this is the first server" --leave

  say "a rerun rewrites a mesh unit from before task c6wd and reloads systemd"
  check_mesh_unit_rewritten "$v1"

  say "a Traefik job from before feature 034 is restarted once for the certificates, and says so"
  check_old_traefik_host "$v1"
  check_monitoring_host

  say "deploy whoami"
  TOKEN="$(vm sudo caravana admin create-token --name install-test </dev/null)"
  check_servers_api

  say "Updates reads the host's files (and apt or pro run) inside the unit's sandbox (feature 027)"
  check_updates_host packages
  deploy_whoami

  say "the requests Traefik served are read from its access log (feature 047)"
  check_requests_host

  say "network and disk rates from the agent's counters (feature 055)"
  check_host_io
  say "the server's security as its agent reads it (feature 069)"
  check_security
  say "vm.max_map_count is a floor of 262144 and the agent reports it (feature 060)"
  check_map_count
  say "Traefik's policy, an uploaded certificate served on 443, and a covered ACME certificate dropped by a rerun (feature 034)"
  check_certificates_host "$v1"

  say "the cluster's issuer, its discovery documents and an identity token (feature 038)"
  check_issuer_host

  say "a published port: the public host network, an answer through the firewall, and closed again (feature 041)"
  check_published_host

  say "a reboot: ssh, no ordering cycle, and the network, Nomad, the console and whoami come back (task c6wd)"
  check_reboot_host
  say "unused images, the agent's inventory and a clean-up (feature 045)"
  check_space_host

  say "a release whose SHA256SUMS the release key didn't sign is refused, and nothing changes"
  unsigned "$v2" "$WORK/unsigned-$v2"
  set +e
  out="$(vm sudo bash "$WORK/$v2/install.sh" --from "$WORK/unsigned-$v2" 2>&1)"
  local code=$?
  set -e
  [ "$code" = 1 ] || die "an unsigned release should exit 1, got $code:\n$out"
  grep -q "SHA256SUMS isn't signed by Caravana's release key" <<<"$out" || die "the installer should say the release isn't signed:\n$out"
  grep -q "\"version\":\"$v1\"" < <(vm_curl "https://$DOMAIN/v1/health") || die "$v1 should still answer after the refusal"
  vm test ! -e "/opt/caravana/$v2" || die "an unsigned release was unpacked"

  say "upgrade to $v2 with whoami answering throughout"
  local flag="$WORK/watching" fails
  # A host installed before the unit had a TimeoutStopSec: take the line out, as that host's unit has it.
  vm sudo sed -i '/^TimeoutStopSec=/d' /etc/systemd/system/caravana.service
  vm sudo systemctl daemon-reload
  [ "$(vm systemctl show -p TimeoutStopUSec --value caravana)" = 1min\ 30s ] || die "the unit without TimeoutStopSec should have systemd's default of 1min 30s"
  touch "$flag"
  watch_app "$flag" >"$WORK/fails" &
  install "$v2" >/dev/null || die "the upgrade to $v2 failed"
  rm -f "$flag"
  wait
  fails="$(cat "$WORK/fails")"
  [ "$fails" = 0 ] || die "whoami failed $fails times during the upgrade"
  [ "$(vm systemctl show -p TimeoutStopUSec --value caravana)" = 2min\ 30s ] || die "the upgrade should have rewritten the unit with TimeoutStopSec=150 (2min 30s), got $(vm systemctl show -p TimeoutStopUSec --value caravana)"
  grep -q "\"version\":\"$v2\"" < <(vm_curl "https://$DOMAIN/v1/health") || die "$v2 isn't the one answering"
  api -fsS -o /dev/null "https://$DOMAIN/v1/tokens" || die "the API token didn't survive the upgrade"
  check_updates_host reads
  check_servers_api
  check_mesh_host

  say "a broken $bad is rolled back to $v2"
  set +e
  out="$(install "$bad" 2>&1)"
  code=$?
  set -e
  [ "$code" = 1 ] || die "a failed upgrade should exit 1, got $code:\n$out"
  grep -q "$v2 runs again" <<<"$out" || die "the failed upgrade should say $v2 runs again:\n$out"
  grep -q "\"version\":\"$v2\"" < <(vm_curl "https://$DOMAIN/v1/health") || die "$v2 isn't answering after the rollback"
  api -fsS -o /dev/null "https://$DOMAIN/v1/tokens" || die "the data didn't come back with $v2"

  check_console_update "$u1" "$u2" "$ubad"

  say "an older $old is refused"
  set +e
  install "$old" >/dev/null 2>&1
  code=$?
  set -e
  [ "$code" = 2 ] || die "an older version should exit 2, got $code"

  say "changing the console's address: checks, route, switch, redirect and a rerun (feature 051)"
  check_console_address_host "$u2"

  say "uninstall: Caravana goes, whoami keeps answering throughout"
  touch "$flag"
  watch_app "$flag" >"$WORK/fails" &
  vm sudo bash "$WORK/$v2/install.sh" --uninstall >/dev/null
  rm -f "$flag"
  wait
  fails="$(cat "$WORK/fails")"
  [ "$fails" = 0 ] || die "whoami failed $fails times during the uninstall"
  ! vm systemctl is-active --quiet caravana || die "caravana still runs"
  say "the uninstall removed the updater, its timer and its directory"
  local gone
  for gone in /usr/local/libexec/caravana-update /etc/systemd/system/caravana-update.service \
    /etc/systemd/system/caravana-update.timer /var/lib/caravana-update; do
    vm sudo test ! -e "$gone" || die "the uninstall left $gone"
  done
  ! vm systemctl is-active --quiet caravana-update.timer || die "caravana-update.timer still runs"
  ! vm systemctl is-enabled --quiet caravana-update.timer || die "caravana-update.timer is still enabled"
  say "the uninstall stopped the agent's timer and removed node.env, and left the mesh, Nomad and the agent"
  vm sudo test ! -e /etc/caravana-node/node.env || die "the uninstall left node.env"
  ! vm systemctl is-active --quiet caravana-node.timer || die "caravana-node.timer still runs"
  ! vm systemctl is-enabled --quiet caravana-node.timer || die "caravana-node.timer is still enabled"
  grep -q ' 10.98.0.1/32 ' < <(vm ip -4 -o addr show dev caravana-mesh) || die "the uninstall took the mesh away"
  vm systemctl is-active --quiet nomad || die "the uninstall stopped Nomad"
  vm sudo test -x /usr/local/libexec/caravana-node || die "the uninstall removed the agent, which Nomad's unit needs"
  app_answers || die "whoami stopped answering after the uninstall"
  [ "$(vm_curl -o /dev/null -w '%{http_code}' "https://$DOMAIN/v1/health")" = 502 ] ||
    die "the console domain should answer 502 with Caravana gone"

  echo "INSTALL TEST PASSED ($IMAGE)"
}

case "${ONLY:-}" in
  "") main "$@" ;;
  console-address) main_console_address "$@" ;;
  certificates) main_certificates "$@" ;;
  restore) main_restore "$@" ;;
  security) main_security "$@" ;;
  *) echo "ONLY=$ONLY isn't a check: console-address, certificates, restore or security" >&2; exit 2 ;;
esac
