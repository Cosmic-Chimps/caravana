// Package mcpserver is the Model Context Protocol server behind `caravana mcp`
// (feature 026.5). It runs where the agent is, on the owner's machine, and
// turns each tool call into a call of Caravana's public API with the owner's
// token. It is an API client like any other (internal/apiclient is the client
// it shares with the remote commands): it must not import the service, store,
// deploy or Nomad packages (a test checks that).
package mcpserver

import (
	"errors"
	"flag"
	"io"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

// Config is what `caravana mcp` needs to start.
type Config struct {
	// URL is the console's address, checked and without a trailing "/".
	URL string
	// Token is the API token. It is never logged, never put in a URL and never
	// shown in an answer.
	Token string
	// AllowActions also offers the tools that change things.
	AllowActions bool
	// Version is the binary's version, sent as the User-Agent and as the
	// server's version.
	Version string
}

// ConfigFromEnv reads the settings from the environment (getenv) and the
// command line (args, after "mcp"). readFile reads CARAVANA_TOKEN_FILE. The
// token has no flag on purpose: a process list would show it. Every mistake
// the owner can fix is a *apiclient.UsageError; flag.ErrHelp is returned for -h.
func ConfigFromEnv(getenv func(string) string, readFile func(string) ([]byte, error), args []string) (Config, error) {
	fs := flag.NewFlagSet("caravana mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard) // the caller prints the usage, once
	allow := fs.Bool("allow-actions", false, "also offer the tools that change things")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Config{}, err
		}
		return Config{}, apiclient.Usagef("%v", err)
	}
	if fs.NArg() > 0 {
		return Config{}, apiclient.Usagef("unexpected argument %q", fs.Arg(0))
	}

	base, err := apiclient.ConfigFromEnv(getenv, readFile)
	if err != nil {
		return Config{}, err
	}
	return Config{URL: base.URL, Token: base.Token, AllowActions: *allow}, nil
}
