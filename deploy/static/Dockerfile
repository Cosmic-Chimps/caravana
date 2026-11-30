# Caravana's own image for static sites, ghcr.io/cosmic-chimps/caravana-static (feature 065, plan D3).
# Built and published by .github/workflows/static-image.yml; Caravana pins it by digest
# (nomadjob.DefaultStaticImage).
#
# Caddy is built at its release tag with every dependency of the build moved to its newest patch
# (go get -u=patch ./...). Upstream images are rebuilt when Caddy releases, not when a module ships
# a fix. Minor updates are not taken: they break the build (plan R1).
#
# The image is FROM scratch: the Caddy binary, the MIME types file and nothing else (plan R2), so no
# OS package can have a vulnerability. A site's copy therefore has no shell: Terminal and Run a
# command say so.

# Base images by tag, so a weekly build takes their newest patch; the provenance records the digests.
FROM golang:1.27-alpine AS build
ARG CADDY_VERSION=v2.11.9
WORKDIR /src
COPY main.go go.mod ./
RUN go get github.com/caddyserver/caddy/v2@${CADDY_VERSION} \
 && go get -u=patch ./... \
 && go get github.com/caddyserver/caddy/v2@${CADDY_VERSION} \
 && go mod tidy \
 && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/caddy . \
 && mkdir -p /out/config /out/data

# /etc/mime.types, as upstream's image has it (mailcap): Go's built-in table lacks font and media
# types a site serves. It is a data file; no package is installed in the image.
FROM alpine:3.24 AS mime
RUN apk add --no-cache mailcap

FROM scratch
COPY --from=mime /etc/mime.types /etc/mime.types
COPY --from=build /out/caddy /usr/bin/caddy
COPY --from=build /out/config /config
COPY --from=build /out/data /data
# As upstream's image: Caddy keeps its state under /config and /data, and runs as root to bind :80.
ENV XDG_CONFIG_HOME=/config XDG_DATA_HOME=/data
EXPOSE 80
WORKDIR /srv
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
