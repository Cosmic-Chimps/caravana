package deploy

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// sqliteSentinel is a secret key no test may find anywhere but on a standard
// input.
const sqliteSentinel = "sk-sentinel-029-do-not-leak"

func sqliteDest() BackupDestination {
	d := testDest
	d.SecretAccessKey = sqliteSentinel
	return d
}

// sqliteSvc is whoami's web service with a volume and a sqlite backup of
// /data/db/app.db.
func sqliteSvc() app.Service {
	a := withVolume("data")
	a.Services[0].Backup = &app.Backup{Engine: app.BackupSQLite, File: "/data/db/app.db", Keep: 4}
	return a.Services[0]
}

// onlyExec returns the one command the fake was asked to run.
func onlyExec(t *testing.T, nomad *deploytest.Nomad) deploytest.ExecRequest {
	t.Helper()
	execs := nomad.Execs()
	if len(execs) != 1 {
		t.Fatalf("execs = %d, want 1", len(execs))
	}
	return execs[0]
}

func TestSQLiteSteps(t *testing.T) {
	ctx := context.Background()
	svc := sqliteSvc()

	t.Run("copy", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=8192\n"}
		})
		out, err := d.SQLiteCopy(ctx, id, svc, "web-1791")
		if err != nil || out.Bytes != 8192 {
			t.Fatalf("SQLiteCopy = %+v, %v; want 8192 bytes", out, err)
		}
		got := onlyExec(t, nomad)
		want := nomadjob.SQLiteCommand(nomadjob.SQLiteCopyScript,
			"/caravana-volumes/data/db/app.db", "/data/db/app.db", "/alloc/data/caravana/sqlite/web-1791.db", "1800",
			"/alloc/data/caravana/sqlite/web-1791.copy.result", "1")
		// The seconds are the run's: no deadline, so the default. The last two
		// arguments are the result file and the try.
		if got.Task != "caravana-sqlite" || !slices.Equal(got.Command, want) || got.Stdin != "" || got.TTY {
			t.Errorf("exec = task %q, command %q, stdin %q; want caravana-sqlite and %q", got.Task, got.Command, got.Stdin, want)
		}
	})

	t.Run("the seconds are what the context has left", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=1\n"}
		})
		tctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		if _, err := d.SQLiteCopy(tctx, id, svc, "web-1"); err != nil {
			t.Fatal(err)
		}
		cmd := onlyExec(t, nomad).Command
		var secs int
		if _, err := fmt.Sscan(cmd[7], &secs); err != nil || secs < 85 || secs > 90 {
			t.Errorf("seconds = %q, want about 90", cmd[7])
		}
	})

	t.Run("upload: the credentials are on the standard input only", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-backup key=backups/caravana/whoami/web/1791.sqlite.gz bytes=900\ncaravana-expired 1700.sqlite.gz\ncaravana-warning slow\ncaravana-upload-done\n"}
		})
		out, err := d.SQLiteUpload(ctx, id, "web-1791", "whoami", svc, sqliteDest(), "1791", 4, []string{"1700", "1750"})
		if err != nil {
			t.Fatal(err)
		}
		if out.Object != "backups/caravana/whoami/web/1791.sqlite.gz" || out.Bytes != 900 || !slices.Equal(out.Expired, []string{"1700"}) || out.Warning != "slow" {
			t.Errorf("output = %+v", out)
		}
		got := onlyExec(t, nomad)
		if got.Task != "caravana-upload" {
			t.Errorf("task = %q, want caravana-upload", got.Task)
		}
		wantArgs := []string{"/alloc/data/caravana/sqlite/web-1791.db", "backups/caravana/whoami/web", "1791", "4"}
		if script := got.Command[2]; script != nomadjob.SQLiteUploadScript || !slices.Equal(got.Command[4:8], wantArgs) {
			t.Errorf("command = %q, want the upload script and %q", got.Command[:8], wantArgs)
		}
		// The pin list comes after the seconds the run may take, then the result
		// file and the try.
		if n := len(got.Command); n != 12 || got.Command[9] != "1700 1750" ||
			got.Command[10] != "/alloc/data/caravana/sqlite/web-1791.upload.result" || got.Command[11] != "1" {
			t.Errorf("command = %q, want the pinned timestamps as the sixth argument, then the result file and the try", got.Command)
		}
		wantStdin := "RCLONE_CONFIG_DEST_ACCESS_KEY_ID=AK\n" +
			"RCLONE_CONFIG_DEST_ENDPOINT=http://10.0.0.5:9000\n" +
			"RCLONE_CONFIG_DEST_FORCE_PATH_STYLE=true\n" +
			"RCLONE_CONFIG_DEST_NO_CHECK_BUCKET=true\n" +
			"RCLONE_CONFIG_DEST_PROVIDER=Other\n" +
			"RCLONE_CONFIG_DEST_REGION=us-east-1\n" +
			"RCLONE_CONFIG_DEST_SECRET_ACCESS_KEY=" + sqliteSentinel + "\n" +
			"RCLONE_CONFIG_DEST_TYPE=s3\n" +
			nomadjob.StepInputEnd + "\n"
		if got.Stdin != wantStdin {
			t.Errorf("stdin =\n%s\nwant\n%s", got.Stdin, wantStdin)
		}
		// The secret is on the standard input and in no argument.
		for _, arg := range got.Command {
			if strings.Contains(arg, sqliteSentinel) {
				t.Errorf("the secret key is in an argument: %q", arg)
			}
		}
		if strings.Contains(got.Task, sqliteSentinel) {
			t.Error("the secret key is in the task name")
		}
	})

	t.Run("upload without a keep passes none", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-backup key=b/x.sqlite.gz bytes=1\ncaravana-upload-done\n"}
		})
		if _, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1", 0, nil); err != nil {
			t.Fatal(err)
		}
		if got := onlyExec(t, nomad).Command[7]; got != "" {
			t.Errorf("keep = %q, want empty", got)
		}
	})

	t.Run("download", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-download bytes=12288\n"}
		})
		out, err := d.SQLiteDownload(ctx, id, "web-2", "backups/caravana/whoami/web/1791.sqlite.gz", sqliteDest())
		if err != nil || out.Bytes != 12288 {
			t.Fatalf("SQLiteDownload = %+v, %v", out, err)
		}
		got := onlyExec(t, nomad)
		if got.Task != "caravana-upload" || got.Command[2] != nomadjob.SQLiteDownloadScript ||
			!slices.Equal(got.Command[4:6], []string{"backups/caravana/whoami/web/1791.sqlite.gz", "/alloc/data/caravana/sqlite/web-2.db"}) ||
			got.Command[len(got.Command)-2] != "/alloc/data/caravana/sqlite/web-2.download.result" || got.Command[len(got.Command)-1] != "1" {
			t.Errorf("exec = task %q, command %q", got.Task, got.Command)
		}
		if !strings.Contains(got.Stdin, "RCLONE_CONFIG_DEST_SECRET_ACCESS_KEY="+sqliteSentinel+"\n") || !strings.HasSuffix(got.Stdin, "\n"+nomadjob.StepInputEnd+"\n") {
			t.Errorf("stdin lacks the credentials or the end line: %q", got.Stdin)
		}
		for _, arg := range got.Command {
			if strings.Contains(arg, sqliteSentinel) {
				t.Errorf("the secret key is in an argument")
			}
		}
	})

	t.Run("stage", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-stage\n"}
		})
		if err := d.SQLiteStage(ctx, id, svc, "web-2"); err != nil {
			t.Fatal(err)
		}
		got := onlyExec(t, nomad)
		if got.Task != "caravana-sqlite" || got.Command[2] != nomadjob.SQLiteStageScript ||
			!slices.Equal(got.Command[4:7], []string{"/alloc/data/caravana/sqlite/web-2.db", "/caravana-volumes/data", "web-2"}) ||
			!slices.Equal(got.Command[8:], []string{"/alloc/data/caravana/sqlite/web-2.stage.result", "1"}) {
			t.Errorf("exec = task %q, command %q", got.Task, got.Command[:7])
		}
		if got.Stdin != "" {
			t.Errorf("stage got a standard input: %q", got.Stdin)
		}
	})
}

func TestSQLiteStepErrors(t *testing.T) {
	ctx := context.Background()
	svc := sqliteSvc()

	// A script that exits non-zero: its last line of stderr is the reason.
	failing := func(stderr string, code int) func(deploytest.ExecRequest) deploytest.ExecReply {
		return func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stderr: stderr, ExitCode: code}
		}
	}
	tests := []struct {
		name    string
		reply   func(deploytest.ExecRequest) deploytest.ExecReply
		call    func(d *Deployer, id string) error
		wantMsg string
	}{
		{"copy: the script's reason", failing("noise\ncopy: there is no database file at /data/db/app.db\n", 1),
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"copy: there is no database file at /data/db/app.db"},
		{"check: a damaged copy", failing("check: the copy is damaged: row 7 missing\n", 1),
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"check: the copy is damaged: row 7 missing"},
		{"a script that said nothing", failing("", 3),
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"copy: failed (exit status 3)"},
		{"a line without the step gets it", failing("Segmentation fault\n", 139),
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"copy: Segmentation fault"},
		{"control characters are dropped", failing("copy: bad \x1b[31mred\x07 text\r\n", 1),
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"copy: bad [31mred text"},
		{"a very long line is cut", failing("copy: "+strings.Repeat("x", 1000)+"\n", 1),
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"copy: " + strings.Repeat("x", 294) + "…"},
		{"upload: the secret key in the reason is removed", failing("upload: the key "+sqliteSentinel+" was refused\n", 1),
			func(d *Deployer, id string) error {
				_, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1", 4, nil)
				return err
			},
			"upload: the key *** was refused"},
		{"download: the reason", failing("download: the backup is not a SQLite database\n", 1),
			func(d *Deployer, id string) error {
				_, err := d.SQLiteDownload(ctx, id, "web-2", "b/x.sqlite.gz", sqliteDest())
				return err
			},
			"download: the backup is not a SQLite database"},
		{"stage: the reason", failing("stage: data has files left in .caravana-restore/old by an earlier restore\n", 1),
			func(d *Deployer, id string) error { return d.SQLiteStage(ctx, id, svc, "web-2") },
			"stage: data has files left in .caravana-restore/old by an earlier restore"},
		{"a successful copy with another marker but no size", func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-warning slow\n"}
		},
			func(d *Deployer, id string) error { _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); return err },
			"copy: the size of the copy is unreadable"},
		{"a successful upload with another marker but no object", func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=5\n"}
		},
			func(d *Deployer, id string) error {
				_, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1", 4, nil)
				return err
			},
			"upload: the object of the backup is unreadable"},
		{"a successful download with another marker but no size", func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-warning slow\n"}
		},
			func(d *Deployer, id string) error {
				_, err := d.SQLiteDownload(ctx, id, "web-2", "b/x.sqlite.gz", sqliteDest())
				return err
			},
			"download: the size of the file is unreadable"},
		{"a successful stage with another marker but not its own", func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=5\n"}
		},
			func(d *Deployer, id string) error { return d.SQLiteStage(ctx, id, svc, "web-2") },
			"stage: the command gave no sign that it ran"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(tt.reply)
			err := tt.call(d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || err.Error() != tt.wantMsg {
				t.Fatalf("err = %v (%T), want a *SQLiteError with %q", err, err, tt.wantMsg)
			}
			if strings.Contains(err.Error(), sqliteSentinel) {
				t.Error("the error holds the secret key")
			}
		})
	}

	t.Run("a script that runs out of the context's time", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{Hold: true} })
		tctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		_, err := d.SQLiteCopy(tctx, id, svc, "web-1")
		var se *SQLiteError
		if !errors.As(err, &se) || err.Error() != "copy: timed out" {
			t.Errorf("err = %v, want copy: timed out", err)
		}
	})

	t.Run("a copy that isn't running or isn't there is Exec's error", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "pending")
		if _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); !errors.Is(err, ErrCopyNotRunning) {
			t.Errorf("err = %v, want ErrCopyNotRunning", err)
		}
		if _, err := d.SQLiteCopy(ctx, "nope", svc, "web-1"); !errors.Is(err, ErrCopyNotFound) {
			t.Errorf("err = %v, want ErrCopyNotFound", err)
		}
		if _, err := d.SQLiteUpload(ctx, "nope", "web-1", "whoami", svc, sqliteDest(), "1", 4, nil); !errors.Is(err, ErrCopyNotFound) {
			t.Errorf("err = %v, want ErrCopyNotFound", err)
		}
		if err := d.SQLiteStage(ctx, "nope", svc, "web-1"); !errors.Is(err, ErrCopyNotFound) {
			t.Errorf("err = %v, want ErrCopyNotFound", err)
		}
	})

	t.Run("Nomad refusing the exec says which capability", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.FailExec(403)
		_, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1", 4, nil)
		if !errors.Is(err, ErrNomadUnavailable) || !strings.Contains(err.Error(), "alloc-exec") {
			t.Errorf("err = %v, want a refusal naming alloc-exec", err)
		}
	})

	t.Run("a task Nomad can't start the command in", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Fail: "task caravana-sqlite not running"}
		})
		if _, err := d.SQLiteCopy(ctx, id, svc, "web-1"); !errors.Is(err, ErrExecFailed) {
			t.Errorf("err = %v, want ErrExecFailed", err)
		}
	})

	t.Run("a service with no sqlite file", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		plain := withVolume("data").Services[0]
		if _, err := d.SQLiteCopy(ctx, id, plain, "web-1"); err == nil {
			t.Error("SQLiteCopy of a service with no sqlite backup = nil")
		}
		if err := d.SQLiteStage(ctx, id, plain, "web-1"); err == nil {
			t.Error("SQLiteStage of a service with no sqlite backup = nil")
		}
		if len(nomad.Execs()) != 0 {
			t.Error("a command ran")
		}
	})
}

// TestSQLiteStepsReadTheResultFile: Nomad's exec stream can report a script's
// exit before its output arrives (lab, 2026-11-13). A step that exited 0 then
// reads the markers from the result file the script wrote, and an answer with
// no exit status is a failed call, never a success.
func TestSQLiteStepsReadTheResultFile(t *testing.T) {
	ctx := context.Background()
	svc := sqliteSvc()
	exitedFirst := func(stdout string) func(deploytest.ExecRequest) deploytest.ExecReply {
		return func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: stdout, ExitFirst: true}
		}
	}

	t.Run("copy: the exit came before the output", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(exitedFirst("caravana-sqlite-copy bytes=8192\n"))
		nomad.WriteAllocFile(id, nomadjob.SQLiteResultFile("web-1", "copy"), "caravana-sqlite-copy bytes=8192\n")
		out, err := d.SQLiteCopy(ctx, id, svc, "web-1")
		if err != nil || out.Bytes != 8192 {
			t.Fatalf("SQLiteCopy = %+v, %v; want 8192 bytes from the result file", out, err)
		}
	})

	t.Run("upload: exit 0 and no output", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.WriteAllocFile(id, "alloc/data/caravana/sqlite/web-1.upload.result",
			"caravana-backup key=b/x/1791.sqlite.gz bytes=900\ncaravana-expired 1700.sqlite.gz\ncaravana-warning slow\ncaravana-upload-done\n")
		out, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		if err != nil || out.Object != "b/x/1791.sqlite.gz" || out.Bytes != 900 ||
			!slices.Equal(out.Expired, []string{"1700"}) || out.Warning != "slow" {
			t.Fatalf("SQLiteUpload = %+v, %v; want everything the result file says", out, err)
		}
	})

	t.Run("upload: the file wins over output cut short", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-backup key=b/x/1791.sqlite.gz bytes=900\n"}
		})
		nomad.WriteAllocFile(id, nomadjob.SQLiteResultFile("web-1", "upload"),
			"caravana-backup key=b/x/1791.sqlite.gz bytes=900\ncaravana-expired 1700.sqlite.gz\ncaravana-upload-done\n")
		out, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		if err != nil || !slices.Equal(out.Expired, []string{"1700"}) {
			t.Fatalf("SQLiteUpload = %+v, %v; want the expired backup the output lost", out, err)
		}
	})

	t.Run("upload: the result file is written in two stages, retention comes last", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		file := nomadjob.SQLiteResultFile("web-1", "upload")
		nomad.WriteAllocFile(id, file, "caravana-started 1\ncaravana-backup key=b/x/1791.sqlite.gz bytes=900\n")
		time.AfterFunc(60*time.Millisecond, func() {
			nomad.WriteAllocFile(id, file, "caravana-started 1\ncaravana-backup key=b/x/1791.sqlite.gz bytes=900\n"+
				"caravana-expired 1700.sqlite.gz\ncaravana-expired 1701.sqlite.gz\ncaravana-warning slow\ncaravana-upload-done\n")
		})
		out, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		if err != nil || out.Object != "b/x/1791.sqlite.gz" || !slices.Equal(out.Expired, []string{"1700", "1701"}) || out.Warning != "slow" || !out.Uploaded {
			t.Fatalf("SQLiteUpload = %+v, %v; want the expired list and the warning of retention, which ended after the object line", out, err)
		}
		if len(nomad.Execs()) != 1 {
			t.Errorf("%d execs, want 1", len(nomad.Execs()))
		}
	})

	t.Run("upload: an exit 0 whose output has the object but no done line is refused", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-backup key=b/x/1791.sqlite.gz bytes=900\ncaravana-expired 1700.sqlite.gz\n"}
		})
		out, err := d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "upload: the command gave no sign that it ended" {
			t.Fatalf("SQLiteUpload = %+v, %v; want a refusal: no done line is no finished upload", out, err)
		}
	})

	t.Run("download: exit 0 and no output", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.WriteAllocFile(id, nomadjob.SQLiteResultFile("web-2", "download"), "caravana-sqlite-download bytes=12288\n")
		out, err := d.SQLiteDownload(ctx, id, "web-2", "b/x/1791.sqlite.gz", sqliteDest())
		if err != nil || out.Bytes != 12288 {
			t.Fatalf("SQLiteDownload = %+v, %v; want 12288 bytes from the result file", out, err)
		}
	})

	t.Run("output and a file that says nothing: stdout counts", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=7\n"}
		})
		nomad.WriteAllocFile(id, nomadjob.SQLiteResultFile("web-1", "copy"), "")
		if out, err := d.SQLiteCopy(ctx, id, svc, "web-1"); err != nil || out.Bytes != 7 {
			t.Fatalf("SQLiteCopy = %+v, %v; want 7 bytes from stdout", out, err)
		}
	})

	t.Run("a file Nomad won't let Caravana read, with output: stdout counts", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=7\n"}
		})
		nomad.FailFS(403)
		if out, err := d.SQLiteCopy(ctx, id, svc, "web-1"); err != nil || out.Bytes != 7 {
			t.Fatalf("SQLiteCopy = %+v, %v; want 7 bytes from stdout", out, err)
		}
	})

	t.Run("no output and a file Nomad won't let Caravana read: the refusal", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.FailFS(403)
		_, err := d.SQLiteCopy(ctx, id, svc, "web-1")
		if !errors.Is(err, ErrNomadUnavailable) || !strings.Contains(err.Error(), "read-fs") {
			t.Fatalf("err = %v, want a refusal naming read-fs", err)
		}
	})

	t.Run("no output and no file: no answer, after the tries", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(exitedFirst("caravana-sqlite-copy bytes=8192\n"))
		_, err := d.SQLiteCopy(ctx, id, svc, "web-1")
		var se *SQLiteError
		if want := noAnswerError("copy", len(d.Timing.UnansweredWaits)+1); !errors.As(err, &se) || err.Error() != want.Error() {
			t.Fatalf("err = %v, want %v", err, want)
		}
	})

	t.Run("a stream with no exit status is a failed call", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-copy bytes=8192\n", NoExit: true}
		})
		// Even a result file doesn't make it a success: the script may not
		// have ended.
		nomad.WriteAllocFile(id, nomadjob.SQLiteResultFile("web-1", "copy"), "caravana-sqlite-copy bytes=8192\n")
		if out, err := d.SQLiteCopy(ctx, id, svc, "web-1"); !errors.Is(err, ErrExecFailed) {
			t.Fatalf("SQLiteCopy = %+v, %v; want ErrExecFailed", out, err)
		}
	})
}

func TestRedactError(t *testing.T) {
	dest := sqliteDest()
	plain := errors.New("copy not found")
	if got := redactError(plain, &dest); got != plain {
		t.Errorf("an error without the key was changed: %v", got)
	}
	if got := redactError(fmt.Errorf("x: %w", errors.New("key "+sqliteSentinel)), &dest); strings.Contains(got.Error(), sqliteSentinel) || !strings.Contains(got.Error(), "***") {
		t.Errorf("redacted = %v", got)
	}
	if got := redactError(plain, nil); got != plain {
		t.Errorf("with no destination: %v", got)
	}
}

func TestDestinationLines(t *testing.T) {
	got, err := destinationLines(sqliteDest())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 8 || !slices.IsSorted(lines) {
		t.Errorf("lines = %q, want the eight RCLONE_CONFIG_DEST settings in order", lines)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "RCLONE_CONFIG_DEST_") {
			t.Errorf("line %q isn't a destination setting", l)
		}
	}
	if strings.Contains(got, "BACKUP_PATH") || strings.Contains(got, "KEEP") {
		t.Errorf("the lines hold more than the destination's credentials: %s", got)
	}

	// A value with a line break would start a line of its own: refused, and
	// the error never says the value.
	for field, mut := range map[string]func(*BackupDestination){
		"endpoint":          func(d *BackupDestination) { d.Endpoint = "http://x\nRCLONE_CONFIG_DEST_TYPE=evil" },
		"secret_access_key": func(d *BackupDestination) { d.SecretAccessKey = sqliteSentinel + "\r\nX=1" },
		"access_key_id":     func(d *BackupDestination) { d.AccessKeyID = "AK\n" },
	} {
		d := sqliteDest()
		mut(&d)
		_, err := destinationLines(d)
		if err == nil || !strings.Contains(err.Error(), field) || strings.Contains(err.Error(), sqliteSentinel) || strings.Contains(err.Error(), "evil") {
			t.Errorf("%s with a line break: err = %v, want a refusal naming the setting and not its value", field, err)
		}
	}
}

func TestSQLiteRequestIsCarriedAsFILE(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	a := withVolume("data")
	a.Services[0].Backup = &app.Backup{Engine: app.BackupSQLite, File: "/data/db/app.db", Keep: 4}
	req := &VolumeRequest{ID: "web-18", Action: VolumeRestoreSQLite, File: "data/db/app.db", NotAfter: time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)}
	if err := d.WriteVolumeVariable(ctx, a, a.Services[0], nil, 0, req); err != nil {
		t.Fatal(err)
	}
	got := nomad.Variable(volumeVar)
	if got["ACTION"] != "restore-sqlite" || got["FILE"] != "data/db/app.db" || got["REQUEST"] != "web-18" {
		t.Errorf("variable = %v", got)
	}
	for k := range got {
		if isDestinationKey(k) {
			t.Errorf("a sqlite restore's variable holds %s: the destination never goes there", k)
		}
	}
	if err := d.ClearVolumeRequest(ctx, "whoami", "web"); err != nil {
		t.Fatal(err)
	}
	cleared := nomad.Variable(volumeVar)
	if _, ok := cleared["FILE"]; ok || cleared["REQUEST"] != "" || cleared["ACTION"] != "" {
		t.Errorf("request left after clearing: %v", cleared)
	}
}

// TestRegisterKeepsTheDestinationOutOfASQLiteVariable: a sqlite service's
// caravana-volumes variable never holds the destination, even one an earlier
// engine left there, and no KEEP (the upload script has its own).
func TestRegisterKeepsTheDestinationOutOfASQLiteVariable(t *testing.T) {
	ctx := context.Background()
	d, _, nomad := newTestDeployer(t)
	a := withVolume("data")
	a.Services[0].Backup = &app.Backup{Engine: app.BackupSQLite, File: "/data/app.db", Keep: 4}
	nomad.SetVariable(volumeVar, map[string]string{"REQUEST": "", "LIMIT": "60", "KEEP": "9", "BACKUP_PATH": "b/x", "RCLONE_CONFIG_DEST_SECRET_ACCESS_KEY": "SK"})
	if _, err := d.Register(ctx, a, deployment("d1"), ownsIDs(), nil, nil); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if got := nomad.Variable(volumeVar); len(got) != 2 || got["REQUEST"] != "" || got["LIMIT"] != "60" {
		t.Errorf("variable = %v, want only REQUEST and LIMIT", got)
	}
	// The job names the two sidecars.
	job := nomad.Job("whoami")
	var names []string
	for _, tk := range job.TaskGroups[0].Tasks {
		names = append(names, tk.Name)
	}
	if !slices.Contains(names, "caravana-sqlite") || !slices.Contains(names, "caravana-upload") {
		t.Errorf("tasks = %v, want the two sidecars", names)
	}
}

// sqliteStepCase is one of the four sqlite steps that keep a result file, for the
// tests of what a step does with an exec Nomad answered before it ran.
type sqliteStepCase struct {
	name    string
	file    string // the result file
	done    string // what a script that finished wrote after its start
	partial string // what the file holds while the script still runs, when that is more than its start line
	secret  string // a value a failure line may hold that the error must not (empty: none is passed in)
	reads   bool   // the step sends its input, which ends with the end line
	run     func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error)
	want    func(out nomadjob.SQLiteOutput) bool
}

func sqliteStepCases() []sqliteStepCase {
	svc := sqliteSvc()
	const object = "backups/caravana/whoami/web/1791.sqlite.gz"
	return []sqliteStepCase{
		{name: "copy", file: nomadjob.SQLiteResultFile("web-1", "copy"), done: "caravana-sqlite-copy bytes=8192\n",
			run: func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.SQLiteCopy(ctx, id, svc, "web-1")
			},
			want: func(out nomadjob.SQLiteOutput) bool { return out.Bytes == 8192 }},
		{name: "upload", file: nomadjob.SQLiteResultFile("web-1", "upload"), secret: sqliteSentinel, reads: true,
			done: "caravana-backup key=" + object + " bytes=900\ncaravana-expired 1700.sqlite.gz\ncaravana-warning slow\ncaravana-upload-done\n",
			// The object line comes before retention: a file that holds only that is not the end.
			partial: "caravana-started 1\ncaravana-backup key=" + object + " bytes=900\n",
			run: func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.SQLiteUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
			},
			want: func(out nomadjob.SQLiteOutput) bool {
				return out.Object == object && out.Bytes == 900 && slices.Equal(out.Expired, []string{"1700"}) && out.Warning == "slow"
			}},
		{name: "download", file: nomadjob.SQLiteResultFile("web-2", "download"), done: "caravana-sqlite-download bytes=12288\n", secret: sqliteSentinel, reads: true,
			run: func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.SQLiteDownload(ctx, id, "web-2", object, sqliteDest())
			},
			want: func(out nomadjob.SQLiteOutput) bool { return out.Bytes == 12288 }},
		{name: "stage", file: nomadjob.SQLiteResultFile("web-2", "stage"), done: "caravana-sqlite-stage\n",
			run: func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return nomadjob.SQLiteOutput{}, d.SQLiteStage(ctx, id, svc, "web-2")
			},
			want: func(nomadjob.SQLiteOutput) bool { return true }},
	}
}

// TestSQLiteStepsFollowTheResultFile walks the four steps that mark their start in a result file (copy,
// upload, download, stage). When Nomad answers their exec with an exit 0 and no output, the script goes on
// running with its output lost: the step follows the file, and is run again only when the script never
// started or never got its input. An exit 0 with no sign anywhere is never a success.
func TestSQLiteStepsFollowTheResultFile(t *testing.T) {
	ctx := context.Background()
	for _, st := range sqliteStepCases() {
		t.Run(st.name+": the script finished before the answer", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\n"+st.done)
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || len(nomad.Execs()) != 1 {
				t.Errorf("out = %+v, err = %v after %d execs; want the file's output after 1", out, err, len(nomad.Execs()))
			}
		})

		t.Run(st.name+": still running, it finishes while the step watches", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\n")
			time.AfterFunc(30*time.Millisecond, func() { nomad.WriteAllocFile(id, st.file, "caravana-started 1\n"+st.done) })
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || len(nomad.Execs()) != 1 {
				t.Errorf("out = %+v, err = %v after %d execs; want the file's output after 1", out, err, len(nomad.Execs()))
			}
		})

		t.Run(st.name+": the file holds the start first and the whole output later", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			first := cmp.Or(st.partial, "caravana-started 1\n")
			nomad.WriteAllocFile(id, st.file, first)
			time.AfterFunc(60*time.Millisecond, func() { nomad.WriteAllocFile(id, st.file, "caravana-started 1\n"+st.done) })
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || len(nomad.Execs()) != 1 {
				t.Errorf("out = %+v, err = %v after %d execs; want the whole output, read after 1", out, err, len(nomad.Execs()))
			}
		})

		t.Run(st.name+": the script failed, its reason is read from the file and redacted", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			// The sentinel stands for any value the failure line may hold; a step that is given
			// no secret has none to hide, so it is sent the line without it.
			line := st.name + ": boom"
			want := line
			if st.secret != "" {
				line += " " + st.secret + " \x1b[31mred"
				want = st.name + ": boom *** [31mred"
			}
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-failed "+line+"\n")
			_, err := st.run(ctx, d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != want || len(nomad.Execs()) != 1 {
				t.Fatalf("err = %v after %d execs; want %q after 1", err, len(nomad.Execs()), want)
			}
			if strings.Contains(err.Error(), sqliteSentinel) {
				t.Error("the secret key is in the error")
			}
		})

		t.Run(st.name+": a failure line that names no step gets the step", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-failed no reason of the script's\n")
			_, err := st.run(ctx, d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != st.name+": no reason of the script's" {
				t.Errorf("err = %v; want the step named before the line", err)
			}
		})

		// An exit 0 with no output and no file: the script never ran, or its output and its
		// file are lost. That is never a success.
		t.Run(st.name+": a script that never started", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			_, err := st.run(ctx, d, id)
			tries := len(d.Timing.UnansweredWaits) + 1
			want := noAnswerError(st.name, tries)
			if err == nil || err.Error() != want.Error() || len(nomad.Execs()) != tries {
				t.Errorf("err = %v after %d execs; want %v after %d", err, len(nomad.Execs()), want, tries)
			}
		})

		t.Run(st.name+": run again after a try that never started, then it follows the second", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			calls := 0
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				if calls++; calls == 2 {
					nomad.WriteAllocFile(id, st.file, "caravana-started 2\n"+st.done)
				}
				return deploytest.ExecReply{}
			})
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || calls != 2 {
				t.Errorf("out = %+v, err = %v after %d execs; want success after 2", out, err, calls)
			}
		})

		t.Run(st.name+": started and never finished, until the context's deadline", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\n")
			tctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			defer cancel()
			_, err := st.run(tctx, d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != st.name+": timed out" || len(nomad.Execs()) != 1 {
				t.Errorf("err = %v after %d execs; want %q after 1", err, len(nomad.Execs()), st.name+": timed out")
			}
		})

		t.Run(st.name+": a failed script is not asked again", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				return deploytest.ExecReply{ExitCode: 1, Stderr: st.name + ": boom\n"}
			})
			_, err := st.run(ctx, d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != st.name+": boom" || len(nomad.Execs()) != 1 {
				t.Errorf("err = %v after %d execs; want %q after 1", err, len(nomad.Execs()), st.name+": boom")
			}
		})

		if !st.reads {
			continue
		}

		// The script ran without its standard input and stopped, having changed nothing (the end line never came).
		t.Run(st.name+": an input that never arrived is run again, answered early", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			calls := 0
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				if calls++; calls == 1 {
					nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-no-input 1\n")
					return deploytest.ExecReply{}
				}
				return deploytest.ExecReply{Stdout: st.done}
			})
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || calls != 2 {
				t.Errorf("out = %+v, err = %v after %d execs; want success after 2", out, err, calls)
			}
			for _, e := range nomad.Execs() {
				if !strings.HasSuffix(e.Stdin, "\n"+nomadjob.StepInputEnd+"\n") || !strings.Contains(e.Stdin, st.secret) {
					t.Errorf("stdin = %q, want the settings and then the end line", e.Stdin)
				}
			}
		})

		t.Run(st.name+": an input that never arrived is run again, answered with its reason", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			calls := 0
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				if calls++; calls == 1 {
					return deploytest.ExecReply{ExitCode: 1, Stderr: st.name + ": " + nomadjob.StepNoInputReason + "\n"}
				}
				return deploytest.ExecReply{Stdout: st.done}
			})
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || calls != 2 {
				t.Errorf("out = %+v, err = %v after %d execs; want success after 2", out, err, calls)
			}
		})

		t.Run(st.name+": an input that never arrives fails after five tries, without a secret", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				if len(nomad.Execs())%2 == 0 { // alternately: the reason, and an early answer with the file
					try := execTry(req)
					nomad.WriteAllocFile(id, st.file, fmt.Sprintf("caravana-started %s\ncaravana-no-input %s\n", try, try))
					return deploytest.ExecReply{}
				}
				return deploytest.ExecReply{ExitCode: 1, Stderr: st.name + ": " + nomadjob.StepNoInputReason + "\n"}
			})
			_, err := st.run(ctx, d, id)
			want := noAnswerError(st.name, len(d.Timing.UnansweredWaits)+1)
			if err == nil || err.Error() != want.Error() || len(nomad.Execs()) != len(d.Timing.UnansweredWaits)+1 {
				t.Fatalf("err = %v after %d execs; want %v", err, len(nomad.Execs()), want)
			}
			if strings.Contains(err.Error(), sqliteSentinel) {
				t.Error("the secret key is in the error")
			}
		})

		// Try 1 ran without its input and left its marks in the file. Try 2 is answered early and its script
		// starts a moment later: the marks of try 1 must not be read as try 2's answer, or try 3 would run
		// beside try 2.
		t.Run(st.name+": the no-input marks of an earlier try are not the current try's answer", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			d.Timing.PollGap = 10 * time.Millisecond
			d.Timing.UnansweredWaits = []time.Duration{time.Second, time.Second} // the window must outlast try 2's start
			id := execCopy(nomad, "running")
			calls := 0
			nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				switch calls++; calls {
				case 1:
					nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-no-input 1\n")
				case 2:
					time.AfterFunc(50*time.Millisecond, func() {
						nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-no-input 1\ncaravana-started 2\n")
						time.AfterFunc(50*time.Millisecond, func() {
							nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-no-input 1\ncaravana-started 2\n"+st.done)
						})
					})
				default:
					t.Errorf("exec %d: a third try ran beside the second", calls)
				}
				return deploytest.ExecReply{}
			})
			out, err := st.run(ctx, d, id)
			if err != nil || !st.want(out) || len(nomad.Execs()) != 2 {
				t.Errorf("out = %+v, err = %v after %d execs; want success after 2", out, err, len(nomad.Execs()))
			}
		})
	}
}

// TestSQLiteStageNeedsItsMarker: stage reports nothing but whether it ran, so an exit 0 is a success only
// with its marker, on the standard output or in the result file.
func TestSQLiteStageNeedsItsMarker(t *testing.T) {
	ctx := context.Background()
	svc := sqliteSvc()

	t.Run("the marker on stdout", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-sqlite-stage\n"}
		})
		if err := d.SQLiteStage(ctx, id, svc, "web-2"); err != nil || len(nomad.Execs()) != 1 {
			t.Errorf("err = %v after %d execs", err, len(nomad.Execs()))
		}
	})

	t.Run("exit 0, no marker anywhere", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		err := d.SQLiteStage(ctx, id, svc, "web-2")
		var se *SQLiteError
		if !errors.As(err, &se) || !strings.Contains(err.Error(), "no answer from the container") {
			t.Errorf("err = %v, want no answer from the container", err)
		}
	})

	t.Run("a file that is only started is not a success", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.WriteAllocFile(id, nomadjob.SQLiteResultFile("web-2", "stage"), "caravana-started 1\n")
		tctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
		defer cancel()
		err := d.SQLiteStage(tctx, id, svc, "web-2")
		if err == nil || err.Error() != "stage: timed out" {
			t.Errorf("err = %v, want stage: timed out", err)
		}
	})
}

// TestSQLiteTriesAreNumbered keeps the try number as the last argument of the four steps that keep a result file,
// counting from 1.
func TestSQLiteTriesAreNumbered(t *testing.T) {
	ctx := context.Background()
	for _, st := range sqliteStepCases() {
		t.Run(st.name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			if _, err := st.run(ctx, d, id); err == nil {
				t.Fatal("a step nobody answered succeeded")
			}
			execs := nomad.Execs()
			if len(execs) != 5 {
				t.Fatalf("execs = %d, want 5", len(execs))
			}
			for i, e := range execs {
				if got, want := execTry(e), fmt.Sprint(i+1); got != want {
					t.Errorf("exec %d: last argument %q, want the try %q", i+1, got, want)
				}
				// The argument before the try is the result file.
				if got := e.Command[len(e.Command)-2]; !strings.HasSuffix(got, ".result") {
					t.Errorf("exec %d: the argument before the try is %q, want the result file", i+1, got)
				}
			}
			// Every try sent the same standard input, the end line last when the step reads one.
			stdins := map[string]bool{}
			for _, e := range execs {
				stdins[e.Stdin] = true
				if st.reads && !strings.HasSuffix(e.Stdin, "\n"+nomadjob.StepInputEnd+"\n") {
					t.Errorf("stdin = %q, want it to end with the end line", e.Stdin)
				}
				if !st.reads && e.Stdin != "" {
					t.Errorf("a step that reads no input got %q", e.Stdin)
				}
			}
			if len(stdins) != 1 {
				t.Errorf("the tries sent %d different standard inputs", len(stdins))
			}
		})
	}
}
