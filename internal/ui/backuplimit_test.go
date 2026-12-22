package ui

import (
	"database/sql"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/store"
)

// Back up now, Restore, Pin and Unpin against a Nomad that stalls, can't be reached, loses the connection or
// answers with an error (cd8x). The sentences are the designer's, word for word.

const (
	backupMayNotHaveStarted = "Nomad didn't answer in time, so the backup may not have started. Try again in a moment."
	backupUnreachable       = "Nomad can't be reached right now, so the backup didn't start. Try again in a moment."
	backupAnswered          = "Nomad answered with an error, so the backup didn't start: "
	nothingRestored         = "Nomad didn't answer in time, so nothing was restored. Try again in a moment."
	restoreMayHaveStarted   = "Nomad didn't answer in time, so the restore may have started. Check the list below before you restore again."
	restoreUnreachable      = "Nomad can't be reached right now, so nothing was restored. Try again in a moment."
	restoreAnswered         = "Nomad answered with an error, so nothing was restored: "
)

var (
	stallsReads = nomadFault{"stall of a read", func(e *consoleEnv, reads string) { e.Nomad.StallReads(reads) }}
	variables   = func(status int) nomadFault {
		return nomadFault{http.StatusText(status), func(e *consoleEnv, _ string) { e.Nomad.FailVariables(status) }}
	}
)

// shortLimits are the request's clock and the budget of a start, short enough to stall a test, and t's end
// lets go of what the fake holds before the service is waited for.
func shortLimits(t *testing.T, e *consoleEnv) {
	t.Helper()
	e.Svc.SetNomadReadLimitForTests(stallLimit)
	e.Svc.SetBudgetForTests(stallLimit)
	t.Cleanup(e.Nomad.ReleaseWrites)
	t.Cleanup(e.Nomad.ReleaseReads)
}

// volumeToBackUp is kuma with a running copy and one finished volume backup.
func volumeToBackUp(t *testing.T) *consoleEnv {
	t.Helper()
	e := volumeBackupsEnv(t)
	e.saveVolumeBackup(t, "uptime-kuma-1000", 4*time.Second, 2048)
	e.Nomad.SetCopies("kuma", api.AllocationListStub{ID: "c1", TaskGroup: "uptime-kuma", ClientStatus: "running", JobVersion: 1})
	shortLimits(t, e)
	return e
}

const (
	kumaBackups = "/apps/kuma/backups"
	kumaRestore = "/apps/kuma/backups/uptime-kuma-1000/restore"
)

var (
	backUpKuma  = url.Values{"service": {"uptime-kuma"}}
	restoreKuma = url.Values{"confirm": {"uptime-kuma"}}
)

// wantBackupAlert is the tab drawn again with want, and nothing secret on it.
func wantBackupAlert(t *testing.T, resp *http.Response, body string, status int, want string) {
	t.Helper()
	got := wantAlert(t, resp, body, status, want)
	if strings.HasSuffix(want, ": ") {
		wantNoWrappers(t, got)
	}
	if strings.Contains(body, destSecret) {
		t.Error("the page holds the destination's secret key")
	}
}

func TestBackUpNowSaysWhatNomadDidNotDo(t *testing.T) {
	for _, c := range []struct {
		fault nomadFault
		want  string
	}{
		{stallsWrite, backupMayNotHaveStarted},
		{breaksWrite, backupMayNotHaveStarted},
		{noDial, backupUnreachable},
		{variables(http.StatusForbidden), backupAnswered},
		{variables(http.StatusInternalServerError), backupAnswered},
	} {
		t.Run(c.fault.name, func(t *testing.T) {
			e := volumeToBackUp(t)
			c.fault.apply(e, "/v1/var/")
			resp, body := e.postBounded(t, kumaBackups, backUpKuma)
			wantBackupAlert(t, resp, body, http.StatusBadGateway, c.want)
		})
	}

	// A database's backup is one call to Nomad, which starts the job.
	for _, fault := range []nomadFault{stallsWrite, breaksWrite} {
		t.Run("database, "+fault.name, func(t *testing.T) {
			e := backupsEnv(t, true)
			shortLimits(t, e)
			fault.apply(e, "/v1/job/")
			resp, body := e.postBounded(t, "/apps/duo/backups", url.Values{"service": {"web"}})
			wantBackupAlert(t, resp, body, http.StatusBadGateway, backupMayNotHaveStarted)
		})
	}
}

func TestRestoreSaysWhatNomadDidNotDo(t *testing.T) {
	for _, c := range []struct {
		fault nomadFault
		want  string
	}{
		{stallsReads, nothingRestored},
		{stallsWrite, restoreMayHaveStarted},
		{breaksWrite, restoreMayHaveStarted},
		{noDial, restoreUnreachable},
		{variables(http.StatusForbidden), restoreAnswered},
		{variables(http.StatusInternalServerError), restoreAnswered},
	} {
		t.Run(c.fault.name, func(t *testing.T) {
			e := volumeToBackUp(t)
			c.fault.apply(e, "/v1/var/")
			resp, body := e.postBounded(t, kumaRestore, restoreKuma)
			wantBackupAlert(t, resp, body, http.StatusBadGateway, c.want)
		})
	}

	t.Run("a database restore that may have started is on the list", func(t *testing.T) {
		e := backupsEnv(t, true)
		e.saveBackupAt(t, "web-1700000000", time.Now().Add(-time.Hour), false)
		shortLimits(t, e)
		e.Nomad.StallAppliedWrites("/v1/jobs")
		resp, body := e.postBounded(t, "/apps/duo/backups/web-1700000000/restore", url.Values{"confirm": {"web"}})
		wantBackupAlert(t, resp, body, http.StatusBadGateway, restoreMayHaveStarted)
		list, err := e.Store.ListRestores(t.Context(), "duo", 0)
		if err != nil || len(list) != 1 || list[0].Status != store.BackupRunning {
			t.Errorf("restores = %+v, %v; want the running one", list, err)
		}
	})
}

func TestACopyThatGoesAwayWhileABackupStarts(t *testing.T) {
	for _, c := range []struct {
		name, path string
		form       url.Values
		want       string
	}{
		{"back up now", kumaBackups, backUpKuma,
			"The service's copy went away, so the backup didn't start. Try again when a copy is running."},
		{"restore", kumaRestore, restoreKuma,
			"The service's copy went away, so nothing was restored. Try again when a copy is running."},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := volumeToBackUp(t)
			e.Svc.SetBudgetForTests(10 * time.Second) // nothing here stalls but the read the test lets go of
			e.Svc.SetNomadReadLimitForTests(10 * time.Second)
			reads := e.Nomad.StallReads("/v1/client/fs/cat/")
			go func() {
				<-reads
				e.Nomad.SetCopies("kuma")
				e.Nomad.ReleaseReads()
			}()
			resp, body := e.postBounded(t, c.path, c.form)
			wantBackupAlert(t, resp, body, http.StatusConflict, c.want)
		})
	}
}

func TestPinSaysWhatNomadDidNotDo(t *testing.T) {
	const unreachable = "Nomad can't be reached right now, so the pin wasn't changed. Try again in a moment."
	const answered = "Nomad answered with an error, so the pin wasn't changed: "
	for _, call := range []string{"pin", "unpin"} {
		for _, c := range []struct {
			fault nomadFault
			want  string
		}{
			{noDial, unreachable},
			{variables(http.StatusForbidden), answered},
			{variables(http.StatusInternalServerError), answered},
		} {
			t.Run(call+", "+c.fault.name, func(t *testing.T) {
				e := backupsEnv(t, true)
				e.saveBackupAt(t, "web-1700000000", time.Now().Add(-time.Hour), false)
				if call == "unpin" {
					if _, err := e.Svc.PinBackup(t.Context(), "duo", "web-1700000000", "golden"); err != nil {
						t.Fatal(err)
					}
				}
				shortLimits(t, e)
				c.fault.apply(e, "")
				resp, body := e.postBounded(t, "/apps/duo/backups/web-1700000000/"+call, url.Values{"label": {"golden"}})
				wantBackupAlert(t, resp, body, http.StatusBadGateway, c.want)
			})
		}
	}
}

// A record caravana can't save is caravana's fault: the error page, which blames Nomad for nothing.
func TestABackupThatCannotBeRecordedIsTheErrorPage(t *testing.T) {
	for _, c := range []struct {
		name, table, path string
		form              url.Values
	}{
		{"back up now", "backups", kumaBackups, backUpKuma},
		{"restore", "restores", kumaRestore, restoreKuma},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := volumeToBackUp(t)
			e.Svc.SetBudgetForTests(10 * time.Second)
			db, err := sql.Open("sqlite", filepath.Join(e.Dir, "caravana.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec("CREATE TRIGGER refused BEFORE INSERT ON " + c.table + " BEGIN SELECT RAISE(ABORT, 'no'); END"); err != nil {
				t.Fatal(err)
			}
			resp, body := e.postBounded(t, c.path, c.form)
			if resp.StatusCode != http.StatusInternalServerError || strings.Contains(text(body), "Nomad") {
				t.Errorf("answer = %d, want the 500 page with no word of Nomad:\n%s", resp.StatusCode, text(body))
			}
		})
	}
}

func TestRestoreOfABackupThatIsInNoPlace(t *testing.T) {
	e := twoDestinations(t)
	e.saveBackupAt(t, "web-1700000000", time.Now().Add(-time.Hour), false,
		store.BackupCopy{Destination: "offsite", Status: store.CopySucceeded, Object: "offsite-bkt/web.dump"})
	e.Nomad.FinishOnRegisterPrefix("_backup-check-", true, "", func(*api.Job) (string, string) {
		return "caravana-check: missing 1\ncaravana-check: missing 2\n", ""
	})
	resp, body := e.postBounded(t, "/apps/duo/backups/web-1700000000/restore", url.Values{"confirm": {"web"}})
	wantBackupAlert(t, resp, body, http.StatusConflict,
		"The backup is in none of its places any more: it isn't in main or offsite any more.")
}
