// Command ownimages prints what the workflows of feature 065 read from Caravana's code, so they never
// keep a list of their own:
//
//	go run ./tools/ownimages                          # nomadjob.OwnImages as JSON (own-images.yml)
//	go run ./tools/ownimages caddyfile [--single-page] # the Caddyfile a static site runs (static-image.yml)
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/site"
)

// image is one entry of the JSON list.
type image struct {
	Role    string   `json:"role"`
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Follows string   `json:"follows,omitempty"`
	Past    []string `json:"past,omitempty"`
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ownimages:", err)
		os.Exit(2)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 0:
		var out []image
		for _, o := range nomadjob.OwnImages() {
			out = append(out, image{Role: o.Role, Name: o.Name, Image: o.Image, Follows: o.Follows, Past: o.Past})
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(out)
	case args[0] == "caddyfile" && len(args) == 1:
		_, err := fmt.Print(site.Caddyfile(false))
		return err
	case args[0] == "caddyfile" && len(args) == 2 && args[1] == "--single-page":
		_, err := fmt.Print(site.Caddyfile(true))
		return err
	}
	return fmt.Errorf("usage: ownimages [caddyfile [--single-page]]")
}
