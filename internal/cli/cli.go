// Package cli is the remote commands of `caravana` (task jpb5): apps, app,
// deploy, redeploy, wait, logs, promote and status. They run on the owner's
// machine or in a CI job, and call only Caravana's public API with an API token
// (internal/apiclient, the client `caravana mcp` shares). Like that client they
// must not import the service, store, deploy or Nomad packages (a test checks
// that); the one Caravana package they use besides it is internal/app, for the
// origin of a deploy.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/apiclient"
)

// Exit codes: the command worked; the API refused or something failed; the
// command line or the settings are wrong.
const (
	ExitOK     = 0
	ExitFailed = 1
	ExitUsage  = 2
)

// PollInterval is how often a wait reads the deployment. Tests shorten it.
var PollInterval = 5 * time.Second

// Env is what a command needs from its surroundings; main fills it from the
// process and tests from fakes.
type Env struct {
	// Version is the binary's version, sent in the User-Agent ("dev" if empty).
	Version string
	// Getenv reads the settings (CARAVANA_URL and the token) and the CI variables
	// the origin of a deploy comes from.
	Getenv func(string) string
	// ReadFile reads CARAVANA_TOKEN_FILE and the files a command is given.
	ReadFile func(string) ([]byte, error)
	// Stat and DirFS let `deploy --site` tell a file from a folder and read a folder's files. Both nil means
	// every --site is a file.
	Stat   func(string) (fs.FileInfo, error)
	DirFS  func(string) fs.FS
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer
	// HTTP is the client for the API (nil for a default one; redirects are
	// switched off either way).
	HTTP *http.Client
}

// command is one remote command.
type command struct {
	name  string
	usage string
	run   func(ctx context.Context, x *invocation, args []string) int
}

// commands lists the remote commands, in the order help shows them.
var commands = []command{
	{"apps", appsUsage, runApps},
	{"app", appUsage, runApp},
	{"deploy", deployUsage, runDeploy},
	{"redeploy", redeployUsage, runRedeploy},
	{"wait", waitUsage, runWait},
	{"logs", logsUsage, runLogs},
	{"promote", promoteUsage, runPromote},
	{"status", statusUsage, runStatus},
}

// Commands are the names of the remote commands, for main's dispatch and help.
func Commands() []string {
	names := make([]string, len(commands))
	for i, c := range commands {
		names[i] = c.name
	}
	return names
}

// IsCommand says whether name is a remote command.
func IsCommand(name string) bool { return slices.Contains(Commands(), name) }

// Run runs the remote command args[0] with the arguments after it and returns
// the process exit code: 0 when it worked, 1 when the API refused or anything
// failed (a deployment that did not become healthy included), 2 for a mistake
// in the command line or the settings. Output goes to env.Stdout (with --json,
// the API's answer exactly as it came), progress and errors to env.Stderr. The
// token is never printed.
func Run(ctx context.Context, args []string, env Env) int {
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if len(args) == 0 || !IsCommand(args[0]) {
		name := ""
		if len(args) > 0 {
			name = args[0]
		}
		fmt.Fprintf(env.Stderr, "caravana: unknown command %q\n", name)
		return ExitUsage
	}
	for _, c := range commands {
		if c.name == args[0] {
			return c.run(ctx, &invocation{Env: env, cmd: c}, args[1:])
		}
	}
	return ExitUsage
}

// invocation is one run of one command.
type invocation struct {
	Env
	cmd    command
	client *apiclient.Client
}

// errorf prints an error line on stderr. It may hold text the server sent, so
// the token is replaced in it.
func (x *invocation) errorf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if x.client != nil {
		msg = x.client.Redact(msg)
	}
	fmt.Fprintf(x.Stderr, "caravana %s: %s\n", x.cmd.name, msg)
}

// usageError prints a mistake of the command line, with the usage, and returns
// the exit code for it.
func (x *invocation) usageError(format string, args ...any) int {
	x.errorf(format, args...)
	fmt.Fprintf(x.Stderr, "\n%s", x.cmd.usage)
	return ExitUsage
}

// fail prints an error that ended the command and returns its exit code: 2 for
// an input a caller got wrong before any call, 1 for everything else.
func (x *invocation) fail(err error) int {
	var e *apiclient.Error
	switch {
	case errors.Is(err, context.Canceled):
		x.errorf("interrupted")
		return ExitFailed
	case errors.As(err, &e) && e.Code == "invalid_input":
		x.errorf("%s", e.Text)
		return ExitUsage
	}
	x.errorf("%s", err.Error())
	return ExitFailed
}

// stringList is a flag that may be given several times.
type stringList []string

func (s *stringList) String() string     { return strings.Join(*s, ",") }
func (s *stringList) Set(v string) error { *s = append(*s, v); return nil }

// newFlags makes a flag set that prints nothing: the command prints the usage.
func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("caravana "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parse reads args with fs, allowing flags before, between and after the
// positional arguments (the standard library stops at the first one), and
// checks how many positional arguments there are. ok is false when the command
// must end with code: for -h, the usage on stdout and 0; for a mistake, the
// usage on stderr and 2.
func (x *invocation) parse(fs *flag.FlagSet, args []string, minPos, maxPos int) (pos []string, code int, ok bool) {
	var tail []string
	if i := slices.Index(args, "--"); i >= 0 {
		args, tail = args[:i], args[i+1:]
	}
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(x.Stdout, x.cmd.usage)
				return nil, ExitOK, false
			}
			return nil, x.usageError("%v", err), false
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		pos = append(pos, rest[0])
		args = rest[1:]
	}
	pos = append(pos, tail...)
	switch {
	case len(pos) < minPos:
		return nil, x.usageError("missing argument"), false
	case len(pos) > maxPos:
		return nil, x.usageError("unexpected argument %q", pos[maxPos]), false
	}
	return pos, ExitOK, true
}

// connect reads the settings and makes the client. A wrong setting is a usage
// error (2); the values are never echoed.
func (x *invocation) connect() (code int, ok bool) {
	cfg, err := apiclient.ConfigFromEnv(x.Getenv, x.ReadFile)
	if err != nil {
		var ue *apiclient.UsageError
		if errors.As(err, &ue) {
			return x.usageError("%v", err), false
		}
		return x.fail(err), false
	}
	cfg.Version = x.Version
	cfg.Agent = "caravana-cli"
	x.client = apiclient.New(cfg, x.HTTP)
	return ExitOK, true
}

// The alphabets of the inputs that go in a URL path or a query, as the API has
// them: an app ID is a lowercase DNS label, or the three parts of one joined by
// "--"; a deployment ID is what Caravana generates.
var (
	appIDRE = regexp.MustCompile(`^[a-z0-9-]{1,127}$`)
	refRE   = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
	nameRE  = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	imageRE = regexp.MustCompile(`^[^\s]{1,512}$`)
)

func checkApp(s string) error {
	if !appIDRE.MatchString(s) {
		return apiclient.InvalidInputf("%q is not an app ID: lowercase letters, digits and '-'", s)
	}
	return nil
}

func checkRef(what, s string) error {
	if !refRE.MatchString(s) {
		return apiclient.InvalidInputf("%q is not a %s: letters, digits and '-'", s, what)
	}
	return nil
}

func checkName(what, s string) error {
	if len(s) > 63 || !nameRE.MatchString(s) {
		return apiclient.InvalidInputf("%q is not a %s: a lowercase name of letters a-z, digits and single dashes", s, what)
	}
	return nil
}
