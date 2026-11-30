// Command caddy is Caddy with its standard modules, the server of Caravana's static image
// (ghcr.io/cosmic-chimps/caravana-static). It is what xcaddy writes for a build with no plugins.
// It is its own Go module, outside Caravana's: the image's build (deploy/static/Dockerfile) moves
// its dependencies forward without touching Caravana's go.mod.
package main

import (
	caddycmd "github.com/caddyserver/caddy/v2/cmd"

	_ "github.com/caddyserver/caddy/v2/modules/standard"
)

func main() {
	caddycmd.Main()
}
