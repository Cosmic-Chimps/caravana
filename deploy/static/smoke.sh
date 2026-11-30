#!/bin/sh
# Smoke test of a static site image (feature 065, plan D3): runs <image> the way Caravana's site
# service does (the Caddyfile Caravana writes, a site unpacked at /alloc/data/site) and checks
# what a site needs from it. The static-image workflow runs it before anything is published.
#
#   deploy/static/smoke.sh <image> <Caddyfile> <single-page Caddyfile>
#
# The Caddyfiles come from `go run ./tools/ownimages caddyfile` and `... caddyfile --single-page`,
# so the test serves exactly what site.Caddyfile writes. It needs Docker and curl.
set -eu

image=$1
plain=$2
spa=$3

work=$(mktemp -d)
name=caravana-static-smoke-$$
cleanup() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "smoke: $1" >&2
  docker logs "$name" >&2 2>&1 || true
  exit 1
}

# A small site: an index, a nested page, and one file of each type whose content type matters.
mkdir -p "$work/site/docs" "$work/site/assets"
printf '<!doctype html><title>smoke</title><p>index-ok</p>\n' >"$work/site/index.html"
printf '<!doctype html><p>nested-ok</p>\n' >"$work/site/docs/index.html"
printf 'body{color:red}\n' >"$work/site/assets/a.css"
printf 'console.log(1)\n' >"$work/site/assets/a.js"
printf '<svg xmlns="http://www.w3.org/2000/svg"/>\n' >"$work/site/assets/a.svg"
printf 'wOF2' >"$work/site/assets/a.woff2"
printf '\000asm\001\000\000\000' >"$work/site/assets/a.wasm"
chmod -R a+rX "$work/site"

# start <Caddyfile>: runs the image with the file at /etc/caddy/Caddyfile and the site at
# /alloc/data/site, read-only, as Caravana mounts them, and waits for the health path.
start() {
  docker rm -f "$name" >/dev/null 2>&1 || true
  docker run -d --name "$name" -p 127.0.0.1::80 \
    -v "$1:/etc/caddy/Caddyfile:ro" -v "$work/site:/alloc/data/site:ro" "$image" >/dev/null
  port=$(docker port "$name" 80/tcp | head -n 1 | sed 's/.*://')
  base="http://127.0.0.1:$port"
  i=0
  until curl -fsS -o /dev/null "$base/.well-known/caravana-health"; do
    i=$((i + 1))
    [ "$i" -lt 50 ] || fail "the health path never answered"
    sleep 0.2
  done
}

# status <path> <want>
status() {
  got=$(curl -s -o /dev/null -w '%{http_code}' "$base$1")
  [ "$got" = "$2" ] || fail "$1 answered $got, want $2"
}

# body <path> <text>
body() {
  curl -fsS "$base$1" | grep -q "$2" || fail "$1 doesn't hold $2"
}

# ctype <path> <content type prefix>
ctype() {
  got=$(curl -fsS -o /dev/null -w '%{content_type}' "$base$1")
  case "$got" in
  "$2"*) ;;
  *) fail "$1 has content type $got, want $2" ;;
  esac
}

start "$plain"
body / index-ok
body /docs/ nested-ok
status /.well-known/caravana-health 200
status /missing 404
ctype / text/html
ctype /assets/a.css text/css
ctype /assets/a.js text/javascript
ctype /assets/a.svg image/svg+xml
ctype /assets/a.woff2 font/woff2
ctype /assets/a.wasm application/wasm

start "$spa"
body /some/route index-ok
body /docs/ nested-ok

echo "smoke: $image serves a site"
