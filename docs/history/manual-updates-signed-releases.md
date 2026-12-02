# Manual-only updates and signed releases (branch `alta/genial-guava-z3km`)

Manual-only updates and signed releases (CodeAlta task `48w3`, GitHub #50, worktree branch `alta/genial-guava-z3km`).

**Manual only.** The installer's `--manual-updates` (undone by `--console-updates`; a joining server refuses both) records
`CARAVANA_UPDATES=manual` in its own `/var/lib/caravana-host/install.env` and writes it to `/etc/caravana/caravana.env`
(`config.ManualUpdates`, `CARAVANA_UPDATES` is `console` or `manual`, anything else stops Caravana at start). Caravana then refuses
`RequestUpdate` with `update_unavailable` and a sentence that gives the installer's command, the automatic patch updates never come
due, and Operator › Updates shows the command instead of the button (`updater.manual` in `GET /v1/updates`, API 0.83.0). The root
updater refuses on its own side, reading `install.env`, not `caravana.env`: the installer chowns `caravana.env` to `caravana`, so a
compromised Caravana could rewrite that one, never root's file.

**Signing.** Each release's `SHA256SUMS` is signed with an Ed25519 release key (`SHA256SUMS.sig`, 64 raw bytes). Weighed against
minisign (a binary to ship), cosign (a binary) and `gh attestation verify` (needs gh and a GitHub token on the host), `openssl
pkeyutl -verify -rawin` won: OpenSSL 3 is on every supported system (ca-certificates depends on it), so the installer and the updater
need nothing new. `tools/releasekey` (Go, `crypto/ed25519`) makes keys and signs, so a Mac build doesn't depend on its openssl.
The public half is `deploy/install/release-key.pub`; `tools/release.sh build` writes it into `install.sh` and the tarballs'
`caravana-update.sh` as the one-line `RELEASE_KEY=` (like `CARAVANA_VERSION=`), so a source checkout's scripts carry `dev` and
refuse to install. The private half (made on 2026-12-02) is the repository secret `CARAVANA_RELEASE_KEY` and the maintainer's offline copy. The release workflow checks the secret against the committed public key before it commits or
tags, verifies the signature with openssl after the build, and attests every file with `actions/attest-build-provenance` (provenance
for `gh attestation verify`, not what the scripts check). A build without `CARAVANA_RELEASE_KEY_FILE` is signed with a per-computer
test key (`~/.cache/caravana/release-test.key`), so a host installed from a dev build trusts only that key and moves to a release by
running the release's installer once. `tools/release.sh sign DIR` re-signs a release a test changed. Key rotation isn't built: the
updater trusts the key of the version installed, so a new key must ship in a release signed with the old one.

The installer test (`deploy/dev/install-test.sh`, passed 2026-12-02 on ubuntu-24.04 and debian-12, the oldest OpenSSL 3 of the
supported systems, then on ubuntu-24.04 again with the earlier-updater step) proves the installer and the updater refuse an unsigned `SHA256SUMS`, and that
under `--manual-updates` the API answers 409 and the updater refuses a request Caravana didn't make. An updater from before this
change downloads no signature and runs the new installer with `--from`: `fetch_release` then downloads `SHA256SUMS.sig`
from where that updater downloads (GitHub, or root's `/etc/caravana/update.env` in the test) and checks it as always
(review finding: without that fallback every console update to this release failed). The test runs `v0.25.2`'s updater
(`EARLIER_UPDATER`) to a signed release and expects the update and the new updater in place.
