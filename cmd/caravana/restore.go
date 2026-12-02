package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/s3"
	"github.com/cosmic-chimps/caravana/internal/selfbackup"
	"github.com/cosmic-chimps/caravana/internal/service"
)

const restoreUsage = `usage: caravana admin restore --endpoint URL --bucket NAME --access-key-id ID [flags] (--list | --latest | --object KEY)

Restores Caravana's own backup (feature 063) on this host, before Caravana starts: its database goes into
the data folder and its variables into Nomad, which this command reaches with NOMAD_ADDR and NOMAD_TOKEN
(the installer's /etc/caravana/caravana.env has both). Run it as root. When Caravana starts it redeploys the
apps; Operator › Caravana backup then shows the restore.

where the backups are (the default backup destination of the server that made them):
  --endpoint URL         the S3 endpoint, https://s3.example.com
  --region NAME          its region (default us-east-1)
  --bucket NAME          the bucket
  --prefix PATH          the destination's prefix, if it has one
  --access-key-id ID     the access key's ID

what to do:
  --list                 list the backups in the bucket (time, size, version, recovery key, object)
  --latest               restore the newest backup
  --object KEY           restore this backup (a key --list printed)
  --replace              overwrite a data folder that already holds apps or people (the old database
                         is kept beside it as caravana.db.replaced-<time>)

secrets, never flags: the destination's secret access key and the recovery key (--latest and
--object) are read from CARAVANA_RESTORE_SECRET_KEY and CARAVANA_RECOVERY_KEY, else from the file
CARAVANA_RESTORE_SECRET_KEY_FILE and CARAVANA_RECOVERY_KEY_FILE name, else asked on the terminal
without echoing. Never write either on a command line: it would be in the shell's history and in ps.

-data-dir (CARAVANA_DATA_DIR), default "data"; CARAVANA_LISTEN (default 127.0.0.1:7070) is where the
command checks that no Caravana answers.
`

// probeListen says whether something answers on addr. It is a variable so tests need no server.
var probeListen = func(addr string) bool {
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// readSecretFromTTY asks for a secret on the terminal without echoing it. It is a variable for tests.
var readSecretFromTTY = func(prompt string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", errors.New("there is no terminal to ask on: set the variable instead")
	}
	defer tty.Close()
	fmt.Fprint(tty, prompt)
	b, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(tty)
	if err != nil {
		return "", fmt.Errorf("read the secret: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// runAdminRestore is `caravana admin restore`. It opens no store before the restore has checked the folder,
// and prints no secret: the keys, the variables' items and the downloaded bytes never reach stdout or stderr.
func runAdminRestore(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("caravana admin restore", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dataDir := fs.String("data-dir", envOr(getenv, "CARAVANA_DATA_DIR", "data"), "")
	endpoint := fs.String("endpoint", "", "")
	region := fs.String("region", "", "")
	bucket := fs.String("bucket", "", "")
	prefix := fs.String("prefix", "", "")
	accessKeyID := fs.String("access-key-id", "", "")
	list := fs.Bool("list", false, "")
	latest := fs.Bool("latest", false, "")
	object := fs.String("object", "", "")
	replace := fs.Bool("replace", false, "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, restoreUsage)
			return exitOK
		}
		fmt.Fprintf(stderr, "caravana admin restore: %v\n", err)
		return exitUsage
	}
	usage := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "caravana admin restore: "+format+"\n", a...)
		return exitUsage
	}
	if fs.NArg() > 0 {
		return usage("unexpected argument %q", fs.Arg(0))
	}
	for _, f := range []struct{ flag, value string }{{"--endpoint", *endpoint}, {"--bucket", *bucket}, {"--access-key-id", *accessKeyID}} {
		if f.value == "" {
			return usage("%s is required", f.flag)
		}
	}
	chosen := 0
	for _, on := range []bool{*list, *latest, *object != ""} {
		if on {
			chosen++
		}
	}
	if chosen != 1 {
		return usage("give exactly one of --list, --latest and --object")
	}
	if *replace && *list {
		return usage("--replace goes with --latest or --object")
	}

	secretKey, err := restoreSecret(getenv, "CARAVANA_RESTORE_SECRET_KEY", "Backup destination's secret access key: ")
	if err != nil {
		return usage("the destination's secret access key is needed: %v", err)
	}
	client := s3.New(s3.Config{Endpoint: *endpoint, Region: *region, Bucket: *bucket,
		Credentials: s3.Credentials{AccessKeyID: *accessKeyID, SecretAccessKey: secretKey}}, nil)

	if *list {
		return restoreList(ctx, client, *prefix, stdout, stderr)
	}

	keyText, err := restoreSecret(getenv, "CARAVANA_RECOVERY_KEY", "Recovery key (cvrk_…): ")
	if err != nil {
		return usage("the recovery key is needed: %v", err)
	}
	key, err := selfbackup.ParseKey(keyText)
	if err != nil {
		return usage("%v", err)
	}
	nomadAddr, nomadToken := getenv("NOMAD_ADDR"), getenv("NOMAD_TOKEN")
	if nomadAddr == "" || nomadToken == "" {
		return usage("NOMAD_ADDR and NOMAD_TOKEN are needed: the variables are written to Nomad (the installer's /etc/caravana/caravana.env has both)")
	}
	if listen := envOr(getenv, "CARAVANA_LISTEN", "127.0.0.1:7070"); probeListen(listen) {
		fmt.Fprintf(stderr, "caravana admin restore: something answers on %s: stop Caravana first\n", listen)
		return exitState
	}
	nomad, err := deploy.NewNomadClient(nomadAddr, nomadToken)
	if err != nil {
		fmt.Fprintf(stderr, "caravana admin restore: Nomad: %v\n", err)
		return exitFailed
	}

	res, err := service.RestoreFromBackup(ctx, service.HostRestore{
		DataDir: *dataDir, Client: client, Prefix: *prefix, Key: key, Object: *object, Replace: *replace,
		Variables: deploy.New(nomad, nil, nomadjob.Settings{}),
	})
	if err != nil {
		return reportRestoreError(stderr, err)
	}
	fmt.Fprintf(stdout, "Restored %s\n", res.Object)
	fmt.Fprintf(stdout, "  made %s by Caravana %s (database schema %d)\n", res.Meta.CreatedAt.UTC().Format(time.RFC3339), versionWords(res.Meta.Version), res.Meta.Schema)
	fmt.Fprintf(stdout, "  %d apps and %d people in the database, %d variables written to Nomad\n", res.Apps, res.People, res.Variables)
	if res.FailedDeployments > 0 {
		fmt.Fprintf(stdout, "  %d deployments that were unfinished when the backup was made are marked failed\n", res.FailedDeployments)
	}
	if res.MovedAside != "" {
		fmt.Fprintf(stdout, "  the database that was here is kept as %s\n", res.MovedAside)
	}
	fmt.Fprintln(stdout, "Start Caravana: it redeploys the apps, one at a time, and Operator › Caravana backup shows how that goes.")
	fmt.Fprintln(stdout, "Volumes come up empty and databases fresh: restore each service's data from its Backups tab, or in one step from that page.")
	return exitOK
}

// maxSecretFile bounds a secret read from a file: a key is a few dozen bytes.
const maxSecretFile = 64 << 10

// restoreSecret reads one secret of the restore: from the variable name, else from the file the variable
// name_FILE names (its last line break dropped), else from the terminal without echo. A secret never comes
// from a flag: a command line is in the shell's history and in every user's ps.
func restoreSecret(getenv func(string) string, name, prompt string) (string, error) {
	if v := getenv(name); v != "" {
		return v, nil
	}
	if path := getenv(name + "_FILE"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("%s_FILE: %w", name, err)
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, maxSecretFile+1))
		if err != nil {
			return "", fmt.Errorf("%s_FILE: %w", name, err)
		}
		if len(b) > maxSecretFile {
			return "", fmt.Errorf("%s_FILE names a file over %d bytes: a key is much shorter", name, maxSecretFile)
		}
		v := strings.TrimRight(string(b), "\r\n")
		if v == "" {
			return "", fmt.Errorf("%s_FILE names an empty file", name)
		}
		return v, nil
	}
	v, err := readSecretFromTTY(prompt)
	if err == nil && v == "" {
		err = errors.New("nothing was typed")
	}
	if err != nil {
		return "", fmt.Errorf("set %s, or %s_FILE to a file that holds it, or run it on a terminal (%v)", name, name, err)
	}
	return v, nil
}

func versionWords(v string) string {
	if v == "" {
		return "(a development build)"
	}
	return v
}

func restoreList(ctx context.Context, client *s3.Client, prefix string, stdout, stderr io.Writer) int {
	backups, err := service.ListSelfBackupObjects(ctx, client, prefix)
	if err != nil {
		return reportRestoreError(stderr, err)
	}
	if len(backups) == 0 {
		fmt.Fprintln(stderr, "caravana admin restore: there is no backup of Caravana at that destination (check --prefix: backups are under <prefix>/_caravana/)")
		return exitState
	}
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "MADE (UTC)\tSIZE\tVERSION\tSCHEMA\tRECOVERY KEY\tOBJECT")
	for _, b := range backups {
		if b.Unreadable {
			fmt.Fprintf(tw, "?\t%s\t?\t?\t?\t%s\n", humanSize(b.Size), b.Object)
			continue
		}
		version := b.Meta.Version
		if version == "" {
			version = "dev"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\t%s\n", b.Meta.CreatedAt.UTC().Format("2006-01-02 15:04:05"), humanSize(b.Size), version, b.Meta.Schema, b.Meta.KeyFingerprint, b.Object)
	}
	if err := tw.Flush(); err != nil {
		fmt.Fprintf(stderr, "caravana admin restore: %v\n", err)
		return exitFailed
	}
	return exitOK
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// reportRestoreError prints err and picks the exit code: a state the restore refuses is 3, anything else 1.
// None of the errors it can hold has a key, a variable's item or a URL in it.
func reportRestoreError(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "caravana admin restore: %v\n", err)
	switch {
	case errors.Is(err, service.ErrRestoreTargetInUse), errors.Is(err, service.ErrRestoreTargetNotEmpty),
		errors.Is(err, service.ErrNoSelfBackups), errors.Is(err, service.ErrRestoreStoreTooNew):
		return exitState
	}
	return exitFailed
}
