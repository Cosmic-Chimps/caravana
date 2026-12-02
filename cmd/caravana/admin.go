package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Exit codes of `caravana admin`.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2 // unknown command or flag, missing required flag
	exitState  = 3 // the current state doesn't allow it
)

const adminUsage = `usage: caravana admin <command> [flags]

commands:
  init --email <email>                       create the first owner (refused once anyone exists)
  status                                     list the people and how each signs in
  reset-password [--email <email>]           set a new password, and turn password sign-in on
  passkeys list [--email <email>]            list the passkeys (everyone's, or one person's)
  passkeys remove --id <id> [--email <email>]
                                             remove a passkey (see "list" for the ID)
  create-token --name <name> [--email <email>] [--expires-in <duration>]
                                             create an API token for a person (printed on standard output)
  revoke-token --name <name> [--email <email>]
                                             revoke the person's active token with that name
  restore --endpoint URL --bucket NAME --access-key-id ID (--list | --latest | --object KEY)
                                             restore Caravana's own backup on this host, before it
                                             starts (caravana admin restore -h)

--email names an active person; without it, the first owner. Every command takes
-data-dir (CARAVANA_DATA_DIR), default "data"
`

// runAdmin is `caravana admin <command>`, run on the host by the owner. args
// are the arguments after "admin". It works whether the server is running or
// not, and returns the process exit code.
func runAdmin(ctx context.Context, args []string, getenv func(string) string,
	stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, adminUsage)
		return exitUsage
	}
	command, args := args[0], args[1:]
	if command == "-h" || command == "-help" || command == "--help" || command == "help" {
		fmt.Fprint(stdout, adminUsage)
		return exitOK
	}

	// restore runs before Caravana exists on this host: it opens no store of its own.
	if command == "restore" {
		return runAdminRestore(ctx, args, getenv, stdout, stderr)
	}

	// passkeys has a second word: list or remove.
	var sub string
	if command == "passkeys" {
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(stderr, "caravana admin passkeys: list or remove\n\n%s", adminUsage)
			return exitUsage
		}
		sub, args = args[0], args[1:]
		if sub != "list" && sub != "remove" {
			fmt.Fprintf(stderr, "caravana admin passkeys: unknown command %q\n\n%s", sub, adminUsage)
			return exitUsage
		}
		command += " " + sub
	}

	// Every command has its own flags, plus -data-dir.
	fs := flag.NewFlagSet("caravana admin "+command, flag.ContinueOnError)
	fs.SetOutput(io.Discard) // errors are printed below, once
	dataDir := fs.String("data-dir", envOr(getenv, "CARAVANA_DATA_DIR", "data"), "directory of the SQLite store")
	var email, name, expiresIn, passkeyID *string
	switch command {
	case "passkeys list":
		email = fs.String("email", "", "only this person's passkeys; default: everyone's")
	case "passkeys remove":
		passkeyID = fs.String("id", "", "the passkey's ID, from passkeys list")
		email = fs.String("email", "", "the passkey must be this person's")
	case "init":
		email = fs.String("email", "", "the first owner's email")
	case "status":
	case "reset-password":
		email = fs.String("email", "", "the person; default: the first owner")
	case "create-token":
		name = fs.String("name", "", "a label for the token")
		email = fs.String("email", "", "the person the token acts as; default: the first owner")
		expiresIn = fs.String("expires-in", "", "how long the token lasts, e.g. 720h; default: never")
	case "revoke-token":
		name = fs.String("name", "", "the name of the token to revoke")
		email = fs.String("email", "", "the person whose token it is; default: the first owner")
	default:
		fmt.Fprintf(stderr, "caravana admin: unknown command %q\n\n%s", command, adminUsage)
		return exitUsage
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, adminUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "caravana admin %s: %v\n", command, err)
		return exitUsage
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "caravana admin %s: unexpected argument %q\n", command, fs.Arg(0))
		return exitUsage
	}
	if email == nil {
		email = new(string) // status takes none
	}
	if command == "init" && strings.TrimSpace(*email) == "" {
		fmt.Fprintln(stderr, "caravana admin init: --email is required")
		return exitUsage
	}
	if command == "passkeys remove" && *passkeyID == "" {
		fmt.Fprintln(stderr, "caravana admin passkeys remove: --id is required")
		return exitUsage
	}
	if (command == "create-token" || command == "revoke-token") && *name == "" {
		fmt.Fprintf(stderr, "caravana admin %s: --name is required\n", command)
		return exitUsage
	}
	var lifetime time.Duration
	if expiresIn != nil && *expiresIn != "" {
		d, err := time.ParseDuration(*expiresIn)
		if err != nil || d <= 0 {
			fmt.Fprintf(stderr, "caravana admin create-token: --expires-in %q must be a positive duration such as 720h\n", *expiresIn)
			return exitUsage
		}
		lifetime = d
	}

	st, err := openAdminStore(ctx, *dataDir)
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin %s: %v\n", command, err)
		return exitFailed
	}
	defer st.Close()
	// The CLI prints its own results; the security events go to the server's log.
	auth := service.NewAuth(st, slog.New(slog.DiscardHandler), service.AuthOptions{})

	switch command {
	case "init":
		return adminInit(ctx, auth, *email, stdin, stdout, stderr)
	case "status":
		return adminStatus(ctx, auth, stdout, stderr)
	case "reset-password":
		return adminResetPassword(ctx, auth, *email, stdin, stdout, stderr)
	case "passkeys list":
		return adminPasskeysList(ctx, auth, *email, stdout, stderr)
	case "passkeys remove":
		return adminPasskeysRemove(ctx, auth, *email, *passkeyID, stdout, stderr)
	case "create-token":
		return adminCreateToken(ctx, auth, *email, *name, lifetime, stdout, stderr)
	default: // revoke-token
		return adminRevokeToken(ctx, auth, *email, *name, stdout, stderr)
	}
}

func envOr(getenv func(string) string, key, def string) string {
	if v := getenv(key); v != "" {
		return v
	}
	return def
}

// openAdminStore opens the data directory the way the server does. If a
// running server holds its lock, it opens the database beside the server
// instead (research R4): SQLite lets both write safely.
func openAdminStore(ctx context.Context, dataDir string) (*store.Store, error) {
	st, err := store.Open(ctx, dataDir)
	if errors.Is(err, store.ErrLocked) {
		return store.OpenShared(ctx, dataDir)
	}
	return st, err
}

func adminInit(ctx context.Context, auth *service.Auth, email string, stdin io.Reader, stdout, stderr io.Writer) int {
	// Refuse before asking for a password the owner would type for nothing.
	if _, err := auth.FirstOwnerEmail(ctx); err == nil {
		fmt.Fprintf(stderr, "caravana admin init: %v\n", service.ErrAdminExists)
		return exitState
	} else if !errors.Is(err, service.ErrNoAdmin) {
		fmt.Fprintf(stderr, "caravana admin init: %v\n", err)
		return exitFailed
	}
	password, err := readPassword(stdin, stderr, "Password (12+ characters): ", "Password again: ")
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin init: %v\n", err)
		return exitFailed
	}
	if err := auth.InitAdmin(ctx, email, password); err != nil {
		return reportAdminError(stderr, "init", err)
	}
	shown, _ := auth.FirstOwnerEmail(ctx)
	fmt.Fprintf(stdout, "caravana has its first owner: %s. Sign in at /login.\n", shown)
	return exitOK
}

// adminStatus lists everyone: email, role, state, how they sign in and, for a guest, when their
// access ends.
func adminStatus(ctx context.Context, auth *service.Auth, stdout, stderr io.Writer) int {
	people, err := auth.ListPeople(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin status: %v\n", err)
		return exitFailed
	}
	if len(people) == 0 {
		fmt.Fprintln(stdout, "no admin yet: run caravana admin init --email <email>")
		return exitState
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "EMAIL\tROLE\tSTATE\tSIGN-IN\tENDS")
	for _, p := range people {
		ends := ""
		if p.EndsAt != nil {
			ends = p.EndsAt.UTC().Format("2006-01-02")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", p.Email, p.OrgRole, p.State,
			signInLine(service.SignInSettings{PasswordSignIn: p.PasswordSignIn, Passkeys: p.Passkeys}), ends)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "caravana admin status: %v\n", err)
		return exitFailed
	}
	return exitOK
}

// signInLine says how a person may sign in: "password on, 2 passkeys".
func signInLine(s service.SignInSettings) string {
	password := "password on"
	if !s.PasswordSignIn {
		password = "password off (passkeys only)"
	}
	noun := "passkeys"
	if s.Passkeys == 1 {
		noun = "passkey"
	}
	return fmt.Sprintf("%s, %d %s", password, s.Passkeys, noun)
}

func adminResetPassword(ctx context.Context, auth *service.Auth, email string, stdin io.Reader, stdout, stderr io.Writer) int {
	who, err := auth.ResolvePerson(ctx, email)
	if err != nil {
		return reportAdminError(stderr, "reset-password", err)
	}
	password, err := readPassword(stdin, stderr, "New password (12+ characters): ", "New password again: ")
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin reset-password: %v\n", err)
		return exitFailed
	}
	// A reset is the way back in when every passkey is lost: it turns password sign-in on.
	before, err := auth.SignInSettings(ctx, who.ID)
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin reset-password: %v\n", err)
		return exitFailed
	}
	if err := auth.ResetPassword(ctx, who.Email, password); err != nil {
		return reportAdminError(stderr, "reset-password", err)
	}
	fmt.Fprintf(stdout, "Password of %s changed. Every browser of theirs was signed out; API tokens still work.\n", who.Email)
	if !before.PasswordSignIn {
		fmt.Fprintln(stdout, "Password sign-in is on again.")
	}
	return exitOK
}

// adminPasskeysList prints one row per passkey: its ID (for remove), its person, name, the domain
// it was made at, when it was added and when it was last used. With an email, only that person's.
func adminPasskeysList(ctx context.Context, auth *service.Auth, email string, stdout, stderr io.Writer) int {
	list, emails, err := passkeysWithEmails(ctx, auth)
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin passkeys list: %v\n", err)
		return exitFailed
	}
	if strings.TrimSpace(email) != "" {
		who, err := auth.ResolvePerson(ctx, email)
		if err != nil {
			return reportAdminError(stderr, "passkeys list", err)
		}
		list = slices.DeleteFunc(list, func(p service.Passkey) bool { return p.PersonID != who.ID })
	}
	if len(list) == 0 {
		fmt.Fprintln(stdout, "No passkeys.")
		return exitOK
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tPERSON\tNAME\tDOMAIN\tADDED\tLAST USED")
	for _, p := range list {
		lastUsed := "never"
		if p.LastUsedAt != nil {
			lastUsed = p.LastUsedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", p.ID, emails[p.PersonID], p.Name, p.Domain, p.CreatedAt.UTC().Format(time.RFC3339), lastUsed)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "caravana admin passkeys list: %v\n", err)
		return exitFailed
	}
	return exitOK
}

// passkeysWithEmails is everyone's passkeys and the email of each person who has any.
func passkeysWithEmails(ctx context.Context, auth *service.Auth) ([]service.Passkey, map[string]string, error) {
	list, err := auth.ListAllPasskeys(ctx)
	if err != nil {
		return nil, nil, err
	}
	people, err := auth.ListPeople(ctx)
	if err != nil {
		return nil, nil, err
	}
	emails := make(map[string]string, len(people))
	for _, p := range people {
		emails[p.ID] = p.Email
	}
	return list, emails, nil
}

// adminPasskeysRemove removes a passkey without the console's last-passkey rule: root on the host
// is the owner, and reset-password is always there as the way back in. With an email, the passkey
// must be that person's.
func adminPasskeysRemove(ctx context.Context, auth *service.Auth, email, id string, stdout, stderr io.Writer) int {
	list, emails, err := passkeysWithEmails(ctx, auth)
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin passkeys remove: %v\n", err)
		return exitFailed
	}
	var onlyPerson string
	if strings.TrimSpace(email) != "" {
		who, err := auth.ResolvePerson(ctx, email)
		if err != nil {
			return reportAdminError(stderr, "passkeys remove", err)
		}
		onlyPerson = who.ID
	}
	idx := slices.IndexFunc(list, func(p service.Passkey) bool {
		return p.ID == id && (onlyPerson == "" || p.PersonID == onlyPerson)
	})
	if idx < 0 {
		fmt.Fprintf(stderr, "caravana admin passkeys remove: no passkey has the ID %q (caravana admin passkeys list shows them)\n", id)
		return exitFailed
	}
	found := list[idx]
	if err := auth.RemovePasskeyUnchecked(ctx, found.PersonID, id); errors.Is(err, service.ErrPasskeyNotFound) {
		fmt.Fprintf(stderr, "caravana admin passkeys remove: no passkey has the ID %q (caravana admin passkeys list shows them)\n", id)
		return exitFailed
	} else if err != nil {
		fmt.Fprintf(stderr, "caravana admin passkeys remove: %v\n", err)
		return exitFailed
	}
	fmt.Fprintf(stdout, "Passkey %s (%s, %s) removed.\n", id, found.Name, emails[found.PersonID])
	if settings, err := auth.SignInSettings(ctx, found.PersonID); err == nil && !settings.PasswordSignIn {
		fmt.Fprintln(stdout, "Password sign-in is still off. It works again at any domain that has no passkey left; "+
			"caravana admin reset-password turns it on everywhere.")
	}
	return exitOK
}

// adminCreateToken prints only the token on standard output, so a script can
// capture it; the notice goes to standard error.
func adminCreateToken(ctx context.Context, auth *service.Auth, email, name string, lifetime time.Duration, stdout, stderr io.Writer) int {
	who, err := auth.ResolvePerson(ctx, email)
	if err != nil {
		return reportAdminError(stderr, "create-token", err)
	}
	var expiresAt *time.Time
	if lifetime > 0 {
		expiresAt = new(time.Now().Add(lifetime))
	}
	created, err := auth.CreateAPIToken(ctx, who.ID, name, expiresAt)
	if err != nil {
		return reportAdminError(stderr, "create-token", err)
	}
	fmt.Fprintln(stdout, created.Token)
	if created.Info.ExpiresAt != nil {
		fmt.Fprintf(stderr, "Token %s created for %s; it expires %s. It is shown only now.\n",
			name, who.Email, created.Info.ExpiresAt.UTC().Format(time.RFC3339))
	} else {
		fmt.Fprintf(stderr, "Token %s created for %s; it never expires. It is shown only now.\n", name, who.Email)
	}
	return exitOK
}

func adminRevokeToken(ctx context.Context, auth *service.Auth, email, name string, stdout, stderr io.Writer) int {
	who, err := auth.ResolvePerson(ctx, email)
	if err != nil {
		return reportAdminError(stderr, "revoke-token", err)
	}
	if err := auth.RevokeAPITokenByName(ctx, who.ID, name); errors.Is(err, store.ErrNotFound) {
		fmt.Fprintf(stderr, "caravana admin revoke-token: %s has no active token named %q\n", who.Email, name)
		return exitFailed
	} else if err != nil {
		fmt.Fprintf(stderr, "caravana admin revoke-token: %v\n", err)
		return exitFailed
	}
	fmt.Fprintf(stdout, "Token %s revoked.\n", name)
	return exitOK
}

// reportAdminError prints err for the owner and picks the exit code: a state
// problem (nobody yet, already an owner, no such person, name taken) is 3, a bad flag value is 2,
// anything else 1.
func reportAdminError(stderr io.Writer, command string, err error) int {
	var fieldErr *app.FieldError
	switch {
	case errors.Is(err, service.ErrNoAdmin), errors.Is(err, service.ErrAdminExists), errors.Is(err, service.ErrNoSuchPerson),
		errors.Is(err, service.ErrTokenNameTaken):
		fmt.Fprintf(stderr, "caravana admin %s: %v\n", command, err)
		return exitState
	case errors.As(err, &fieldErr):
		fmt.Fprintf(stderr, "caravana admin %s: %s: %s\n", command, fieldErr.Field, fieldErr.Message)
		switch fieldErr.Field {
		case "email", "name", "expiresAt":
			return exitUsage // a flag's value
		}
		return exitFailed
	default:
		fmt.Fprintf(stderr, "caravana admin %s: %v\n", command, err)
		return exitFailed
	}
}

// readPassword reads a password from the owner. On a terminal it prompts
// twice without echo (x/term: C# Console.ReadKey(intercept: true) in a loop);
// otherwise it reads one line from stdin, for scripts. There is no password
// flag: flags show up in shell history and the process list.
func readPassword(stdin io.Reader, stderr io.Writer, prompt, again string) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(stderr, prompt)
		first, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		fmt.Fprint(stderr, again)
		second, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		if string(first) != string(second) {
			return "", errors.New("the two passwords differ")
		}
		return string(first), nil
	}

	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", errors.New("no password on standard input (pipe one line, or run this in a terminal)")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
