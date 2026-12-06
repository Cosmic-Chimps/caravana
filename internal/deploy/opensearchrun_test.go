package deploy

import (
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

// osPassword is a cluster password no test may find anywhere but on a standard input.
const osPassword = "pw-sentinel-061-do-not-leak"

// openSearchSvc is whoami's web service with a snapshot volume and an opensearch
// backup into /snapshots/os (a folder inside the volume).
func openSearchSvc() app.Service {
	a := withVolume("snapshots")
	a.Services[0].Backup = &app.Backup{Engine: app.BackupOpenSearch, Repository: "/snapshots/os", Keep: 4}
	return a.Services[0]
}

// cleanedReply is a clean step that ran: it printed its marker.
func cleanedReply(deploytest.ExecRequest) deploytest.ExecReply {
	return deploytest.ExecReply{Stdout: "caravana-opensearch-clean\n"}
}

// indicesReply is a snapshot or restore step that ran, with its marker.
func indicesReply(marker string, n int) func(deploytest.ExecRequest) deploytest.ExecReply {
	return func(deploytest.ExecRequest) deploytest.ExecReply {
		return deploytest.ExecReply{Stdout: fmt.Sprintf("%s indices=%d\n", marker, n)}
	}
}

func TestOpenSearchSteps(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	login := OpenSearchLogin{User: "admin", Password: osPassword}
	port := "80" // whoami's container port

	t.Run("prepare: in the service's own task, the owner read from its marker", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-opensearch-owner uid=1000 gid=0\n"}
		})
		owner, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
		if err != nil || owner != "1000:0" {
			t.Fatalf("OpenSearchPrepare = %q, %v; want 1000:0", owner, err)
		}
		got := onlyExec(t, nomad)
		want := nomadjob.OpenSearchCommand(nomadjob.OpenSearchPrepareScript, "/snapshots/os", nomadjob.OpenSearchStepResultPath("web-1", "prepare"), "1")
		if got.Task != "web" || !slices.Equal(got.Command, want) || got.Stdin != "" || got.TTY {
			t.Errorf("exec = task %q, command %q, stdin %q; want the service's task and %q", got.Task, got.Command, got.Stdin, want)
		}
	})

	t.Run("prepare that never names the user fails with the no-answer message, after five tries", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		calls := 0
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			calls++
			return deploytest.ExecReply{Stdout: "caravana-opensearch-owner uid=root gid=0\n"}
		})
		_, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "prepare: no answer from the container after 5 tries ("+execNoAnswer+")" || calls != 5 {
			t.Errorf("err = %v after %d calls", err, calls)
		}
	})

	t.Run("prepare's failure is the script's last line", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{ExitCode: 1, Stderr: "prepare: could not make the repository folder /snapshots/os\n"}
		})
		_, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "prepare: could not make the repository folder /snapshots/os" {
			t.Errorf("err = %v", err)
		}
		if got := len(nomad.Execs()); got != 1 {
			t.Errorf("execs = %d, want 1: a failed script isn't asked again", got)
		}
	})

	t.Run("an owner that isn't two numbers never reaches a command", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		if err := d.OpenSearchClean(ctx, id, svc, "web-1", "1000:$(id)", true); err == nil {
			t.Error("clean took a bad owner")
		}
		if _, err := d.OpenSearchDownload(ctx, id, "web-2", "b/x.opensearch.tar.gz", svc, sqliteDest(), ""); err == nil {
			t.Error("download took no owner")
		}
		if len(nomad.Execs()) != 0 {
			t.Errorf("execs = %d, want none", len(nomad.Execs()))
		}
	})

	t.Run("clean", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(cleanedReply)
		if err := d.OpenSearchClean(ctx, id, svc, "web-1", "1000:0", true); err != nil {
			t.Fatal(err)
		}
		got := onlyExec(t, nomad)
		want := nomadjob.OpenSearchCommand(nomadjob.OpenSearchCleanScript, "/caravana-volumes/snapshots/os", "/alloc/data/caravana/opensearch", "fresh", "1000:0",
			nomadjob.OpenSearchStepResultPath("web-1", "clean-fresh"), "1")
		if got.Task != "caravana-upload" || !slices.Equal(got.Command, want) || got.Stdin != "" {
			t.Errorf("exec = task %q, command %q, stdin %q; want caravana-upload and %q", got.Task, got.Command, got.Stdin, want)
		}
		d, _, nomad = newTestDeployer(t)
		id = execCopy(nomad, "running")
		nomad.OnExec(cleanedReply)
		if err := d.OpenSearchClean(ctx, id, svc, "web-1", "1000:0", false); err != nil {
			t.Fatal(err)
		}
		// The arguments after the script end with the mode, owner, result file and try.
		if cmd := onlyExec(t, nomad).Command; cmd[len(cmd)-4] != "keep" || cmd[len(cmd)-3] != "1000:0" ||
			cmd[len(cmd)-2] != nomadjob.OpenSearchStepResultPath("web-1", "clean-keep") {
			t.Errorf("mode, owner and result file = %q, want keep 1000:0 and the keep clean's file", cmd[len(cmd)-4:len(cmd)-1])
		}
	})

	t.Run("snapshot: in the service's own task, the login on standard input only", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-opensearch-snapshot indices=3\n"}
		})
		out, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1791", "1791", login)
		if err != nil || out.Indices != 3 {
			t.Fatalf("OpenSearchSnapshot = %+v, %v; want 3 indices", out, err)
		}
		got := onlyExec(t, nomad)
		want := nomadjob.OpenSearchCommand(nomadjob.OpenSearchSnapshotScript, "/snapshots/os", "web-1791", "1791", port, "1800",
			"/alloc/data/caravana/opensearch/web-1791.snapshot.result", "1")
		if got.Task != "web" || !slices.Equal(got.Command, want) || got.TTY {
			t.Errorf("exec = task %q, command %q; want the service's task and %q", got.Task, got.Command, want)
		}
		if got.Stdin != "OPENSEARCH_USER=admin\nOPENSEARCH_PASSWORD="+osPassword+"\n"+nomadjob.StepInputEnd+"\n" {
			t.Errorf("stdin = %q", got.Stdin)
		}
		for _, arg := range got.Command {
			if strings.Contains(arg, osPassword) {
				t.Errorf("the password is in an argument: %q", arg)
			}
		}
	})

	t.Run("snapshot and restore without a login send the end line only", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
			if req.Command[2] == nomadjob.OpenSearchRestoreScript {
				return indicesReply("caravana-opensearch-restore", 1)(req)
			}
			return indicesReply("caravana-opensearch-snapshot", 1)(req)
		})
		if _, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{}); err != nil {
			t.Fatal(err)
		}
		if _, err := d.OpenSearchRestore(ctx, id, svc, "web-2", OpenSearchLogin{}); err != nil {
			t.Fatal(err)
		}
		for _, e := range nomad.Execs() {
			if e.Stdin != nomadjob.StepInputEnd+"\n" {
				t.Errorf("stdin = %q, want the end line only", e.Stdin)
			}
		}
	})

	t.Run("a login with a line break is refused before anything runs", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		_, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{User: "admin", Password: "a\nb"})
		if err == nil || strings.Contains(err.Error(), "a\nb") || len(nomad.Execs()) != 0 {
			t.Errorf("err = %v, execs = %d; want a refusal that doesn't quote the value", err, len(nomad.Execs()))
		}
	})

	t.Run("upload: the destination on standard input, the folder inside the volume", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-backup key=b/whoami/web/1791.opensearch.tar.gz bytes=900\ncaravana-expired 1700.opensearch.tar.gz\ncaravana-upload-done\n"}
		})
		out, err := d.OpenSearchUpload(ctx, id, "web-1791", "whoami", svc, sqliteDest(), "1791", 4, []string{"1700", "1750"})
		if err != nil || out.Object != "b/whoami/web/1791.opensearch.tar.gz" || out.Bytes != 900 || !slices.Equal(out.Expired, []string{"1700"}) {
			t.Fatalf("OpenSearchUpload = %+v, %v", out, err)
		}
		got := onlyExec(t, nomad)
		wantArgs := []string{"/caravana-volumes/snapshots/os/caravana-web-1791", "backups/caravana/whoami/web", "1791", "4", "1800", "1700 1750",
			"/alloc/data/caravana/opensearch/web-1791.upload.result", "1"}
		if got.Task != "caravana-upload" || got.Command[2] != nomadjob.OpenSearchUploadScript || !slices.Equal(got.Command[4:], wantArgs) {
			t.Errorf("exec = task %q, command %q, want %q", got.Task, got.Command[4:], wantArgs)
		}
		if !strings.Contains(got.Stdin, "RCLONE_CONFIG_DEST_SECRET_ACCESS_KEY="+sqliteSentinel+"\n") || !strings.HasSuffix(got.Stdin, "\n"+nomadjob.StepInputEnd+"\n") {
			t.Errorf("stdin lacks the credentials or the end line: %q", got.Stdin)
		}
		for _, arg := range got.Command {
			if strings.Contains(arg, sqliteSentinel) {
				t.Error("the secret key is in an argument")
			}
		}
	})

	t.Run("download", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-opensearch-download files=17\n"}
		})
		out, err := d.OpenSearchDownload(ctx, id, "web-2", "b/whoami/web/1791.opensearch.tar.gz", svc, sqliteDest(), "1000:0")
		if err != nil || out.Files != 17 {
			t.Fatalf("OpenSearchDownload = %+v, %v", out, err)
		}
		got := onlyExec(t, nomad)
		wantArgs := []string{"b/whoami/web/1791.opensearch.tar.gz", "/caravana-volumes/snapshots/os/caravana-web-2", "1800",
			"/alloc/data/caravana/opensearch/web-2.download.result", "1000:0", "1"}
		if got.Task != "caravana-upload" || got.Command[2] != nomadjob.OpenSearchDownloadScript || !slices.Equal(got.Command[4:], wantArgs) {
			t.Errorf("exec = task %q, command %q", got.Task, got.Command[4:])
		}
		if !strings.Contains(got.Stdin, "RCLONE_CONFIG_DEST_SECRET_ACCESS_KEY="+sqliteSentinel+"\n") || !strings.HasSuffix(got.Stdin, "\n"+nomadjob.StepInputEnd+"\n") {
			t.Errorf("stdin lacks the credentials or the end line: %q", got.Stdin)
		}
	})

	t.Run("restore", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-opensearch-restore indices=2\n"}
		})
		out, err := d.OpenSearchRestore(ctx, id, svc, "web-2", login)
		if err != nil || out.Indices != 2 {
			t.Fatalf("OpenSearchRestore = %+v, %v", out, err)
		}
		got := onlyExec(t, nomad)
		want := nomadjob.OpenSearchCommand(nomadjob.OpenSearchRestoreScript, "/snapshots/os", "web-2", port, "1800",
			"/alloc/data/caravana/opensearch/web-2.restore.result", "1")
		if got.Task != "web" || !slices.Equal(got.Command, want) || !strings.Contains(got.Stdin, "OPENSEARCH_PASSWORD="+osPassword) ||
			!strings.HasSuffix(got.Stdin, "\n"+nomadjob.StepInputEnd+"\n") {
			t.Errorf("exec = task %q, command %q, stdin %q", got.Task, got.Command, got.Stdin)
		}
	})

	t.Run("a service without the backup is refused", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		plain := withVolume("snapshots").Services[0]
		if _, err := d.OpenSearchSnapshot(ctx, id, plain, "web-1", "1", OpenSearchLogin{}); err == nil {
			t.Error("a service with no opensearch backup was snapshotted")
		}
		if err := d.OpenSearchClean(ctx, id, plain, "web-1", "1000:0", true); err == nil {
			t.Error("a service with no opensearch backup was cleaned")
		}
	})
}

func TestOpenSearchStepErrors(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	reply := func(stderr string) func(deploytest.ExecRequest) deploytest.ExecReply {
		return func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stderr: stderr, ExitCode: 1}
		}
	}

	t.Run("the script's last line is the reason", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(reply("warming up\nsnapshot: [caravana] location [/x] doesn't match any of the locations specified by path.repo\n"))
		_, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "snapshot: [caravana] location [/x] doesn't match any of the locations specified by path.repo" {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("a password a tool echoed is removed from the reason", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(reply("restore: User [name=admin, password=" + osPassword + "] has no permission\n"))
		_, err := d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{User: "admin", Password: osPassword})
		if err == nil || strings.Contains(err.Error(), osPassword) || !strings.Contains(err.Error(), "***") {
			t.Errorf("err = %v, want the password replaced", err)
		}
	})

	t.Run("a destination's key is removed from the reason", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(reply("upload: bad key " + sqliteSentinel + "\n"))
		_, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1", 4, nil)
		if err == nil || strings.Contains(err.Error(), sqliteSentinel) {
			t.Errorf("err = %v, want the key removed", err)
		}
	})

	t.Run("a copy that went away", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		execCopy(nomad, "running")
		if _, err := d.OpenSearchSnapshot(ctx, "gone", svc, "web-1", "1", OpenSearchLogin{}); !errors.Is(err, ErrCopyNotFound) {
			t.Errorf("err = %v, want ErrCopyNotFound", err)
		}
	})

	t.Run("a script that ran out of time", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{Hold: true} })
		tctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		_, err := d.OpenSearchRestore(tctx, id, svc, "web-1", OpenSearchLogin{})
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "restore: timed out" {
			t.Errorf("err = %v, want restore: timed out", err)
		}
	})
}

func TestOpenSearchStepsReadTheResultFile(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	exitedFirst := func(stdout string) func(deploytest.ExecRequest) deploytest.ExecReply {
		return func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: stdout, ExitFirst: true}
		}
	}

	t.Run("upload: the exit came before the output", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(exitedFirst("caravana-backup key=b/x/1791.opensearch.tar.gz bytes=900\n"))
		nomad.WriteAllocFile(id, nomadjob.OpenSearchResultFile("web-1", "upload"),
			"caravana-backup key=b/x/1791.opensearch.tar.gz bytes=900\ncaravana-expired 1700.opensearch.tar.gz\ncaravana-upload-done\n")
		out, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		if err != nil || out.Object != "b/x/1791.opensearch.tar.gz" || !slices.Equal(out.Expired, []string{"1700"}) {
			t.Fatalf("OpenSearchUpload = %+v, %v; want everything the result file says", out, err)
		}
	})

	t.Run("upload: no output and no file fails after five tries", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		_, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "upload: no answer from the container after 5 tries ("+execNoAnswer+")" {
			t.Errorf("err = %v", err)
		}
		if got := len(nomad.Execs()); got != 5 {
			t.Errorf("execs = %d, want 5: a script that never started did nothing", got)
		}
	})

	t.Run("upload: an answer with markers but no object keeps its own message", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-warning slow\n"}
		})
		_, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "upload: the object of the backup is unreadable" {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("download: no output and no file fails after five tries", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		_, err := d.OpenSearchDownload(ctx, id, "web-2", "b/x/1791.opensearch.tar.gz", svc, sqliteDest(), "1000:0")
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "download: no answer from the container after 5 tries ("+execNoAnswer+")" {
			t.Errorf("err = %v", err)
		}
		if got := len(nomad.Execs()); got != 5 {
			t.Errorf("execs = %d, want 5: a script that never started did nothing", got)
		}
	})

	t.Run("download: an answer with markers but no files keeps its own message", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-warning slow\n"}
		})
		_, err := d.OpenSearchDownload(ctx, id, "web-2", "b/x/1791.opensearch.tar.gz", svc, sqliteDest(), "1000:0")
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "download: the number of files extracted is unreadable" {
			t.Errorf("err = %v", err)
		}
	})

	t.Run("download: exit 0 and no output", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.WriteAllocFile(id, nomadjob.OpenSearchResultFile("web-2", "download"), "caravana-opensearch-download files=9\n")
		out, err := d.OpenSearchDownload(ctx, id, "web-2", "b/x/1791.opensearch.tar.gz", svc, sqliteDest(), "1000:0")
		if err != nil || out.Files != 9 {
			t.Fatalf("OpenSearchDownload = %+v, %v; want 9 files from the result file", out, err)
		}
	})

	t.Run("snapshot and restore with no output and no file fail, after five tries", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		for step, run := range map[string]func() error{
			"snapshot": func() error {
				_, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
				return err
			},
			"restore": func() error {
				_, err := d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{})
				return err
			},
		} {
			before := len(nomad.Execs())
			err := run()
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != step+": no answer from the container after 5 tries ("+execNoAnswer+")" {
				t.Errorf("%s: err = %v", step, err)
			}
			if got := len(nomad.Execs()) - before; got != 5 {
				t.Errorf("%s: execs = %d, want 5", step, got)
			}
		}
	})

	t.Run("snapshot and restore: the marker only in the result file is an answer", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.WriteAllocFile(id, nomadjob.OpenSearchResultFile("web-1", "snapshot"), "caravana-opensearch-snapshot indices=4\n")
		nomad.WriteAllocFile(id, nomadjob.OpenSearchResultFile("web-1", "restore"), "caravana-opensearch-restore indices=2\n")
		out, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
		if err != nil || out.Indices != 4 {
			t.Errorf("OpenSearchSnapshot = %+v, %v; want 4 indices from the result file", out, err)
		}
		out, err = d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{})
		if err != nil || out.Indices != 2 {
			t.Errorf("OpenSearchRestore = %+v, %v; want 2 indices from the result file", out, err)
		}
		if got := len(nomad.Execs()); got != 2 {
			t.Errorf("execs = %d, want 2: an answer isn't asked again", got)
		}
	})

	t.Run("snapshot and restore: indices=0 is an answer", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(indicesReply("caravana-opensearch-snapshot", 0))
		out, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
		if err != nil || out.Indices != 0 || !out.IndicesRead {
			t.Errorf("OpenSearchSnapshot = %+v, %v; want a success with no indices", out, err)
		}
		nomad.OnExec(indicesReply("caravana-opensearch-restore", 0))
		out, err = d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{})
		if err != nil || out.Indices != 0 || !out.IndicesRead {
			t.Errorf("OpenSearchRestore = %+v, %v; want a success with no indices", out, err)
		}
		if got := len(nomad.Execs()); got != 2 {
			t.Errorf("execs = %d, want 2", got)
		}
	})
}

// TestOpenSearchStepsAskAgain walks the snapshot and restore steps when Nomad answers their exec with nothing.
func TestOpenSearchStepsAskAgain(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	steps := []struct {
		name  string
		ran   deploytest.ExecReply // the answer of a script that ran
		run   func(d *Deployer, id string) error
		check string // what a failure of the script prints
	}{
		{"snapshot", deploytest.ExecReply{Stdout: "caravana-opensearch-snapshot indices=2\n"},
			func(d *Deployer, id string) error {
				_, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{User: "admin", Password: osPassword})
				return err
			}, "snapshot: nope"},
		{"restore", deploytest.ExecReply{Stdout: "caravana-opensearch-restore indices=2\n"},
			func(d *Deployer, id string) error {
				_, err := d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{User: "admin", Password: osPassword})
				return err
			}, "restore: nope"},
	}
	for _, st := range steps {
		t.Run(st.name+": answered on a later try", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			calls := 0
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				calls++
				if calls < 4 {
					return deploytest.ExecReply{}
				}
				return st.ran
			})
			if err := st.run(d, id); err != nil || calls != 4 {
				t.Errorf("err = %v after %d execs; want success after 4", err, calls)
			}
			// Every try sent the same standard input.
			stdins := map[string]bool{}
			for _, e := range nomad.Execs() {
				stdins[e.Stdin] = true
			}
			if len(stdins) != 1 {
				t.Errorf("the tries sent %d different standard inputs: %v", len(stdins), stdins)
			}
		})

		t.Run(st.name+": a failed script is not asked again", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				return deploytest.ExecReply{ExitCode: 1, Stderr: st.check + "\n"}
			})
			err := st.run(d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != st.check {
				t.Errorf("err = %v, want %q", err, st.check)
			}
			if got := len(nomad.Execs()); got != 1 {
				t.Errorf("execs = %d, want 1", got)
			}
		})

		t.Run(st.name+": never answered", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			err := st.run(d, id)
			var se *SQLiteError
			want := st.name + ": no answer from the container after 5 tries (Nomad reported the command ended before it gave any output or result)"
			if !errors.As(err, &se) || se.Message != want {
				t.Errorf("err = %v, want %q", err, want)
			}
			if got := len(nomad.Execs()); got != 5 {
				t.Errorf("execs = %d, want 5", got)
			}
			if strings.Contains(err.Error(), osPassword) {
				t.Error("the password is in the error")
			}
		})

		t.Run(st.name+": a context that ends while waiting", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			d.Timing.UnansweredWaits = []time.Duration{time.Hour}
			id := execCopy(nomad, "running")
			cctx, cancel := context.WithCancel(ctx)
			// The exec answers at once with nothing; the cancel comes during the wait after it.
			time.AfterFunc(200*time.Millisecond, cancel)
			var err error
			switch st.name {
			case "snapshot":
				_, err = d.OpenSearchSnapshot(cctx, id, svc, "web-1", "1", OpenSearchLogin{})
			case "restore":
				_, err = d.OpenSearchRestore(cctx, id, svc, "web-1", OpenSearchLogin{})
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want the context's error", err)
			}
		})
	}

	t.Run("one try when no wait is set", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		d.Timing.UnansweredWaits = []time.Duration{}
		id := execCopy(nomad, "running")
		_, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
		if err == nil || !strings.Contains(err.Error(), "after 1 try (") || len(nomad.Execs()) != 1 {
			t.Errorf("err = %v after %d execs", err, len(nomad.Execs()))
		}
	})
}

// TestOpenSearchStepsFollowTheResultFile walks the six steps, which all mark their start in a result file
// (prepare, clean, snapshot, restore, upload, download). When Nomad answers their exec with an exit 0 and no
// output, the script goes on running with its output lost: the step follows the file, and is run again only
// when the script never started or never got its input (prepare and clean read no input).
func TestOpenSearchStepsFollowTheResultFile(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	const object = "b/whoami/web/1791.opensearch.tar.gz"
	steps := []struct {
		name   string
		file   string // the result file
		done   string // what a script that finished wrote after its start
		secret string // a value the failure line holds and the error must not; "" when the step has none
		input  bool   // the step reads its standard input
		run    func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error)
		want   func(out nomadjob.SQLiteOutput) bool
	}{
		{"prepare", nomadjob.OpenSearchStepResultFile("web-1", "prepare"), "caravana-opensearch-owner uid=1000 gid=0\n", "", false,
			func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				owner, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
				return nomadjob.SQLiteOutput{Owner: owner}, err
			},
			func(out nomadjob.SQLiteOutput) bool { return out.Owner == "1000:0" }},
		{"clean", nomadjob.OpenSearchStepResultFile("web-1", "clean-fresh"), "caravana-opensearch-clean\n", "", false,
			func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				err := d.OpenSearchClean(ctx, id, svc, "web-1", "1000:0", true)
				return nomadjob.SQLiteOutput{Cleaned: err == nil}, err
			},
			func(out nomadjob.SQLiteOutput) bool { return out.Cleaned }},
		{"snapshot", nomadjob.OpenSearchResultFile("web-1", "snapshot"), "caravana-opensearch-snapshot indices=0\n", osPassword, true,
			func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{User: "admin", Password: osPassword})
			},
			func(out nomadjob.SQLiteOutput) bool { return out.IndicesRead && out.Indices == 0 }},
		{"restore", nomadjob.OpenSearchResultFile("web-1", "restore"), "caravana-opensearch-restore indices=2\n", osPassword, true,
			func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{User: "admin", Password: osPassword})
			},
			func(out nomadjob.SQLiteOutput) bool { return out.IndicesRead && out.Indices == 2 }},
		{"upload", nomadjob.OpenSearchResultFile("web-1", "upload"),
			"caravana-backup key=" + object + " bytes=900\ncaravana-expired 1700.opensearch.tar.gz\ncaravana-warning slow\ncaravana-upload-done\n", sqliteSentinel, true,
			func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
			},
			func(out nomadjob.SQLiteOutput) bool {
				return out.Object == object && out.Bytes == 900 && slices.Equal(out.Expired, []string{"1700"}) && out.Warning == "slow"
			}},
		{"download", nomadjob.OpenSearchResultFile("web-1", "download"), "caravana-opensearch-download files=9\n", sqliteSentinel, true,
			func(ctx context.Context, d *Deployer, id string) (nomadjob.SQLiteOutput, error) {
				return d.OpenSearchDownload(ctx, id, "web-1", object, svc, sqliteDest(), "1000:0")
			},
			func(out nomadjob.SQLiteOutput) bool { return out.Files == 9 }},
	}
	for _, st := range steps {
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

		t.Run(st.name+": the script failed, its reason is read from the file", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			reason, want := st.name+": boom", st.name+": boom"
			if st.secret != "" {
				reason, want = reason+" "+st.secret, want+" ***"
			}
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\ncaravana-failed "+reason+"\n")
			_, err := st.run(ctx, d, id)
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != want || len(nomad.Execs()) != 1 {
				t.Errorf("err = %v after %d execs; want %q after 1", err, len(nomad.Execs()), want)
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

		// The script ran without its standard input and stopped, having changed nothing (the end line never came).
		t.Run(st.name+": an input that never arrived is run again, answered early", func(t *testing.T) {
			if !st.input {
				t.Skip("the step reads no standard input")
			}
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
			if !st.input {
				t.Skip("the step reads no standard input")
			}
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
			if !st.input {
				t.Skip("the step reads no standard input")
			}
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
				t.Errorf("err = %v after %d execs; want %v", err, len(nomad.Execs()), want)
			}
			if err != nil && (strings.Contains(err.Error(), osPassword) || strings.Contains(err.Error(), sqliteSentinel)) {
				t.Error("a secret is in the error")
			}
		})

		t.Run(st.name+": an input that never arrived, on every try, in the result file", func(t *testing.T) {
			if !st.input {
				t.Skip("the step reads no standard input")
			}
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				try := execTry(req)
				nomad.WriteAllocFile(id, st.file, fmt.Sprintf("caravana-started %s\ncaravana-no-input %s\n", try, try))
				return deploytest.ExecReply{}
			})
			_, err := st.run(ctx, d, id)
			want := noAnswerError(st.name, len(d.Timing.UnansweredWaits)+1)
			if err == nil || err.Error() != want.Error() || len(nomad.Execs()) != len(d.Timing.UnansweredWaits)+1 {
				t.Errorf("err = %v after %d execs; want %v", err, len(nomad.Execs()), want)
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

		t.Run(st.name+": started, and the context is cancelled", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.WriteAllocFile(id, st.file, "caravana-started 1\n")
			cctx, cancel := context.WithCancel(ctx)
			time.AfterFunc(100*time.Millisecond, cancel)
			if _, err := st.run(cctx, d, id); !errors.Is(err, context.Canceled) {
				t.Errorf("err = %v, want the context's error", err)
			}
		})
	}

	// Try 1 ran without its input and left its marks in the file. Try 2 is answered early and its script starts a
	// moment later: the marks of try 1 must not be read as try 2's answer, or try 3 would run beside try 2.
	for _, st := range steps {
		t.Run(st.name+": the no-input marks of an earlier try are not the current try's answer", func(t *testing.T) {
			if !st.input {
				t.Skip("the step reads no standard input")
			}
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
					// The script of try 2 starts and ends a moment after Nomad's answer.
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

	t.Run("upload: Nomad answered early and the file is written in two stages, retention comes last", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		file := nomadjob.OpenSearchResultFile("web-1", "upload")
		head := "caravana-started 1\ncaravana-backup key=" + object + " bytes=900\ncaravana-expired 1700.opensearch.tar.gz\n"
		nomad.WriteAllocFile(id, file, head)
		time.AfterFunc(60*time.Millisecond, func() {
			nomad.WriteAllocFile(id, file, head+"caravana-expired 1701.opensearch.tar.gz\ncaravana-warning slow\ncaravana-upload-done\n")
		})
		out, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		if err != nil || out.Object != object || !slices.Equal(out.Expired, []string{"1700", "1701"}) || out.Warning != "slow" || !out.Uploaded {
			t.Fatalf("OpenSearchUpload = %+v, %v; want the expired list and the warning of retention, which ended after the object line", out, err)
		}
		if len(nomad.Execs()) != 1 {
			t.Errorf("%d execs, want 1", len(nomad.Execs()))
		}
	})

	t.Run("upload: a followed file that stops before its done line times out, never returns the partial output", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.WriteAllocFile(id, nomadjob.OpenSearchResultFile("web-1", "upload"),
			"caravana-started 1\ncaravana-backup key="+object+" bytes=900\ncaravana-expired 1700.opensearch.tar.gz\n")
		tctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
		defer cancel()
		out, err := d.OpenSearchUpload(tctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "upload: timed out" {
			t.Fatalf("OpenSearchUpload = %+v, %v; want upload: timed out", out, err)
		}
	})

	t.Run("upload: an exit 0 whose output has the object but no done line is refused", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			return deploytest.ExecReply{Stdout: "caravana-backup key=" + object + " bytes=900\ncaravana-expired 1700.opensearch.tar.gz\n"}
		})
		out, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "upload: the command gave no sign that it ended" {
			t.Fatalf("OpenSearchUpload = %+v, %v; want a refusal: no done line is no finished upload", out, err)
		}
	})

	t.Run("snapshot: runs again when the first exec never started, then follows the second", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		file := nomadjob.OpenSearchResultFile("web-1", "snapshot")
		calls := 0
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
			if calls++; calls == 2 {
				nomad.WriteAllocFile(id, file, "caravana-started 2\ncaravana-opensearch-snapshot indices=3\n")
			}
			return deploytest.ExecReply{}
		})
		out, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
		if err != nil || out.Indices != 3 || calls != 2 {
			t.Errorf("out = %+v, err = %v after %d execs; want 3 indices after 2", out, err, calls)
		}
	})
}

// TestOpenSearchIndicesAreTheProof keeps a snapshot or restore whose answer has another marker but not its own
// from passing as a success.
func TestOpenSearchIndicesAreTheProof(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	for _, step := range []string{"snapshot", "restore"} {
		t.Run(step, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				return deploytest.ExecReply{Stdout: "caravana-opensearch-owner uid=1000 gid=1000\n"}
			})
			var err error
			if step == "snapshot" {
				_, err = d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
			} else {
				_, err = d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{})
			}
			var se *SQLiteError
			if !errors.As(err, &se) || se.Message != step+": the number of indices is unreadable" {
				t.Errorf("err = %v, want the indices unreadable", err)
			}
		})
	}
}

// execTry is the try number a step's command was sent with: its last argument.
func execTry(req deploytest.ExecRequest) string {
	return req.Command[len(req.Command)-1]
}

// TestOpenSearchPrepareAndCleanNeedTheirProof keeps a prepare or clean whose answer has another marker but not
// its own from passing as a success.
func TestOpenSearchPrepareAndCleanNeedTheirProof(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	other := deploytest.ExecReply{Stdout: "caravana-opensearch-snapshot indices=1\n"}
	t.Run("prepare", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return other })
		owner, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "prepare: the service's user could not be read" || owner != "" {
			t.Errorf("owner = %q, err = %v, want the user unreadable", owner, err)
		}
	})
	t.Run("clean", func(t *testing.T) {
		d, _, nomad := newTestDeployer(t)
		id := execCopy(nomad, "running")
		nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return other })
		err := d.OpenSearchClean(ctx, id, svc, "web-1", "1000:0", true)
		var se *SQLiteError
		if !errors.As(err, &se) || se.Message != "clean: the command gave no sign that it ran" {
			t.Errorf("err = %v, want no sign that it ran", err)
		}
	})
}

// TestOpenSearchTriesAreNumbered keeps the try number as the last argument of every step, counting from 1.
func TestOpenSearchTriesAreNumbered(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	steps := map[string]func(d *Deployer, id string) error{
		"snapshot": func(d *Deployer, id string) error {
			_, err := d.OpenSearchSnapshot(ctx, id, svc, "web-1", "1", OpenSearchLogin{})
			return err
		},
		"restore": func(d *Deployer, id string) error {
			_, err := d.OpenSearchRestore(ctx, id, svc, "web-1", OpenSearchLogin{})
			return err
		},
		"prepare": func(d *Deployer, id string) error {
			_, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
			return err
		},
		"clean": func(d *Deployer, id string) error { return d.OpenSearchClean(ctx, id, svc, "web-1", "1000:0", true) },
		"upload": func(d *Deployer, id string) error {
			_, err := d.OpenSearchUpload(ctx, id, "web-1", "whoami", svc, sqliteDest(), "1791", 4, nil)
			return err
		},
		"download": func(d *Deployer, id string) error {
			_, err := d.OpenSearchDownload(ctx, id, "web-1", "b/x.opensearch.tar.gz", svc, sqliteDest(), "1000:0")
			return err
		},
	}
	for name, run := range steps {
		t.Run(name, func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			if err := run(d, id); err == nil {
				t.Fatalf("a %s nobody answered succeeded", name)
			}
			execs := nomad.Execs()
			if len(execs) != 5 {
				t.Fatalf("execs = %d, want 5", len(execs))
			}
			for i, e := range execs {
				if got, want := execTry(e), fmt.Sprint(i+1); got != want {
					t.Errorf("exec %d: last argument %q, want the try %q", i+1, got, want)
				}
			}
		})
	}
}

// TestOpenSearchPrepareAndCleanAnsweredEarly is the lab's failure of 2026-12-06: Nomad answered the exec of
// prepare and clean with an exit 0 and no output on every try, while the script went on running. The two steps
// keep a result file, so the step follows it instead of failing after its tries.
func TestOpenSearchPrepareAndCleanAnsweredEarly(t *testing.T) {
	ctx := context.Background()
	svc := openSearchSvc()
	tries := len(fastTiming.UnansweredWaits) + 1
	steps := []struct {
		name string
		file string // the result file
		done string // what a script that finished wrote after its start
		run  func(d *Deployer, id string) error
	}{
		{"prepare", nomadjob.OpenSearchStepResultFile("web-1", "prepare"), "caravana-opensearch-owner uid=1000 gid=0\n",
			func(d *Deployer, id string) error {
				owner, err := d.OpenSearchPrepare(ctx, id, svc, "web-1")
				if err == nil && owner != "1000:0" {
					return fmt.Errorf("owner = %q, want 1000:0", owner)
				}
				return err
			}},
		{"clean", nomadjob.OpenSearchStepResultFile("web-1", "clean-fresh"), "caravana-opensearch-clean\n",
			func(d *Deployer, id string) error { return d.OpenSearchClean(ctx, id, svc, "web-1", "1000:0", true) }},
	}
	for _, st := range steps {
		t.Run(st.name+": the first try ran and wrote its file", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply {
				nomad.WriteAllocFile(id, st.file, "caravana-started 1\n"+st.done)
				return deploytest.ExecReply{}
			})
			if err := st.run(d, id); err != nil || len(nomad.Execs()) != 1 {
				t.Errorf("err = %v after %d execs; want success after 1", err, len(nomad.Execs()))
			}
		})

		t.Run(st.name+": only the last try's script starts, and it is followed", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
				if execTry(req) == fmt.Sprint(tries) {
					nomad.WriteAllocFile(id, st.file, "caravana-started "+execTry(req)+"\n")
					time.AfterFunc(30*time.Millisecond, func() {
						nomad.WriteAllocFile(id, st.file, "caravana-started "+execTry(req)+"\n"+st.done)
					})
				}
				return deploytest.ExecReply{}
			})
			if err := st.run(d, id); err != nil || len(nomad.Execs()) != tries {
				t.Errorf("err = %v after %d execs; want success after %d", err, len(nomad.Execs()), tries)
			}
		})

		t.Run(st.name+": no try ever writes anything", func(t *testing.T) {
			d, _, nomad := newTestDeployer(t)
			id := execCopy(nomad, "running")
			nomad.OnExec(func(deploytest.ExecRequest) deploytest.ExecReply { return deploytest.ExecReply{} })
			err := st.run(d, id)
			want := noAnswerError(st.name, tries)
			if err == nil || err.Error() != want.Error() || len(nomad.Execs()) != tries {
				t.Errorf("err = %v after %d execs; want %v after %d", err, len(nomad.Execs()), want, tries)
			}
		})
	}
}
