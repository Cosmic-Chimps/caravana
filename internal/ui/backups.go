package ui

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/registry"
	"github.com/cosmic-chimps/caravana/internal/secrets"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The Backups tab (features 010, 016 and 021): the app's backed-up services as
// rows that open (the last 30 days as a strip, the runs, Restore…, Back up now),
// the services that could be backed up and aren't, with the one action that
// fixes it, and the recent restores. Plain forms; a restore asks for the
// service's name first, in a <details>.

const (
	// backupRunsShown is how many runs a service's row lists before "Show older".
	backupRunsShown = 10
	// stripDays is how many days the restore-points strip covers, today last.
	stripDays = 30
)

// backupsTab is the body of the Backups tab.
type backupsTab struct {
	ID       string
	Revision string
	Defined  bool
	Stopped  bool
	// NoDeploy, NoMaintain and NoConfigure say what the person may not do about the app (feature 053): Back
	// up now is deploy, Restore and Pin are maintain, a backup policy and where backups go are the configure
	// level. Their controls are not drawn.
	NoDeploy, NoMaintain, NoConfigure bool
	// Viewer is the email of the person looking, so a run says "by you" or by whom (feature 053).
	Viewer string
	// Destination says a destination is set; Bucket is what the count line says it is stored in: the
	// bucket's name with one destination, their names with several (feature 052).
	Destination bool
	Bucket      string
	// Dests are the installation's destinations, with the default marked (feature 052).
	Dests []store.BackupDestination
	// Places, an input, says where each backed-up service's policy resolves to (by service name):
	// its destination (policy, project or installation default) and its copies.
	Places map[string]resolvedPlaces
	// PlacesFor names the service whose "Where backups go" form was refused: its row opens and the form
	// draws Posted, with the refusal at PlacesField (destination, copyTo or copyKeep; "" for the form).
	PlacesFor, PlacesField string
	PlacesErr              sentence
	Posted                 *placesPosted
	// ChangeFor names the service whose "Change the policy" form was refused: its row opens and the
	// form draws ChangePosted, with the refusal at ChangeField (engine, file, schedule or keep; ""
	// for the form as a whole). Feature 059.
	ChangeFor, ChangeField string
	ChangeErr              sentence
	ChangePosted           *changePosted
	BackedUp               int // services with a policy
	Failing                int // of those, the ones whose newest run failed
	// Gaps are the services that could be backed up and have no policy.
	Gaps []backupGap
	// Rows are the services with a policy, in the order of the definition.
	Rows []backupSvcRow
	// Unmounted are volumes Nomad still has for the app that no service mounts.
	Unmounted []unmountedVolume
	// MultiServer says the cluster has more than one server, so a volume says which one it is on
	// (feature 031).
	MultiServer bool
	Restores    []restoreRow
	Notice      sentence
	// ConfirmErr is the backup whose restore confirmation was wrong; its row opens.
	ConfirmErr string
	// ShowAll is the service whose whole run list is shown ("Show older").
	ShowAll string
}

// resolvedPlaces is where a policy's backups go: the destination ("" when none exists) and its copies.
type resolvedPlaces struct {
	Primary string
	Copies  []string
}

// placesPosted is what the "Where backups go" form was given, drawn again after a refusal.
type placesPosted struct {
	Destination string
	CopyTo      []string
	CopyKeep    string
}

// changePosted is what the "Change the policy" form was given, drawn again after a refusal.
type changePosted struct {
	Engine, File, Repository, Schedule, Keep string
}

// Not is how many services could be backed up and aren't.
func (t backupsTab) Not() int { return len(t.Gaps) }

// backupGap is a service with something to back up and no policy: a database
// image, or a volume. Engine is the policy "Back up daily" sets.
type backupGap struct {
	Service string
	Label   string // the name as the sentence says it: "postgres", or "web · /data"
	Meta    string // "PostgreSQL · 0 copies kept", "MariaDB · 0 copies kept", "Volume · 210 MB"
	Engine  string
	// Confirm is what "Back up daily" says it will do, before it does it.
	Confirm sentence
	// SQLiteFile is the start of the database path the "SQLite file instead"
	// form offers (the first volume's path and "/"), for a service with a
	// volume; empty when the service has none (feature 029).
	SQLiteFile string
}

// backupSvcRow is one backed-up service: the row, and what opens under it.
type backupSvcRow struct {
	Name   string
	Volume bool
	// SQLite says the service backs up one SQLite file (feature 029): it keeps
	// running during a backup, and stops briefly for a restore.
	SQLite bool
	// OpenSearch says the service backs up an OpenSearch or Elasticsearch cluster (feature 061): it
	// keeps running during a backup and a restore.
	OpenSearch bool
	Open       bool
	What       string // "PostgreSQL", "MariaDB", "MongoDB", "Volume · /data, /cache"
	// Mark is the row's mark: rolling while a run is going, failed when the
	// newest failed, healthy otherwise, idle when it never ran.
	Mark string
	// State is what the row says to a screen reader first: "postgres, last backup failed".
	State    string
	Schedule string // in words, "Every day at 03:00 UTC"
	Keep     string // "7 backups"
	// LastWhen is when the newest run started; LastNow says it is running, and
	// LastNever that nothing ran yet. Took and Stopped are its facts.
	LastWhen  when
	LastClock clockTime
	LastNow   bool
	LastNever bool
	// LastFailed says the newest run failed: its time is led by "failed ·", so the local time
	// localtime.js puts on its own line under it stays the cell's last line.
	LastFailed bool
	Took       string
	Stopped    string
	Size       string // the newest run's size, the run the time is of; none when it failed
	SizeAll    string // the kept runs' sum, "1.4 GB all"
	Strip      []stripCell
	// StripLabel is the strip as one phrase, read before it by a screen reader (the strip has
	// no role, so its link bars stay reachable).
	StripLabel string
	Failure    sentence
	// VolumeFacts say where each volume of a volume service lives and how big it was
	// measured: "/srv/.../data on this host · 312 MB, measured 3 hours ago".
	VolumeFacts []string
	Runs        []backupRun
	OlderHref   string // "Show older", when there are more runs than are listed
	// RestoreLast is the newest healthy run, for "Restore from the last backup";
	// nil when there is none or a restore isn't possible.
	RestoreLast *backupRun
	CanBackUp   bool

	// Pinned is how many of the service's listed backups are pinned (feature 036); Keep says so.
	Pinned int
	// RestoreOn says the policy has a restore schedule; RestoreLine is "Restores golden every day at
	// 04:00 UTC", SchedLast how the newest scheduled restore went ("last: failed — …"), empty when
	// there is none in the recent restores, and NotPinned that no listed backup carries the label.
	RestoreOn    bool
	RestoreLine  sentence
	SchedLast    string
	NotPinned    bool
	RestoreLabel string
	// CanSchedule says the "Restore on a schedule…" form can be offered: the app is deployed
	// as defined and not stopped. Its inputs are the current schedule and label, or the defaults.
	CanSchedule     bool
	ScheduleInput   string
	LabelInput      string
	DefaultSchedule string

	// PlacesLine says where the backups go and are copied when that is more than the one destination
	// ("to main, copied to offsite (keeps 14)"); empty with one destination and no copies (feature 052).
	PlacesLine string
	// CanPlaces says the "Where backups go" form is offered: more than one destination, or a policy that
	// already names one. The form's inputs follow.
	CanPlaces    bool
	DestChoices  []backupPlaceChoice // the destination select; shown when there is more than one destination
	ManyDests    bool
	CopyChoices  []backupPlaceChoice // the "Also copy to" checkboxes
	CopyKeepText string
	// PlacesErr is the refusal of the form, drawn at PlacesField.
	PlacesField string
	PlacesErr   sentence

	// CanChange says the "Change the policy…" form is offered (feature 059): the app is deployed as
	// defined, not stopped, and the person may configure it. ChangeEngines, ChangeSchedules and the two
	// inputs are the form's, which draws what was posted after a refusal, with it at ChangeField.
	CanChange       bool
	ChangeEngines   []backupPlaceChoice
	ChangeSchedules []backupPlaceChoice
	ChangeFile      string
	ChangeRepo      string
	ChangeKeep      string
	ChangeField     string
	ChangeErr       sentence
	// ChangeHasFile says the engine select has the SQLite choice, so the form has its Database file input.
	ChangeHasFile bool
	// ChangeHasRepo says the engine select has the OpenSearch choice, so the form has its Snapshot folder input.
	ChangeHasRepo bool
}

// KeepsRunning says a backup of the service doesn't stop it.
func (r backupSvcRow) KeepsRunning() bool { return r.SQLite || r.OpenSearch }

// backupPlaceChoice is one option of the destination select or one "Also copy to" checkbox.
type backupPlaceChoice struct {
	Value, Label string
	On           bool
}

// backupRun is one backup run of a service, as the row lists it.
type backupRun struct {
	ID, Service, Status, Mark, Size, Took, Stopped, Message string
	// Cause is a plain reason for a failed run (causeOf), led before the detail in Message.
	Cause string
	When  when
	// Clock is when the run started as a clock time (feature 022): what the
	// row, the Restore button and its confirmation say.
	Clock      clockTime
	CanRestore bool
	Volume     bool
	SQLite     bool
	OpenSearch bool
	// File is the database a sqlite restore replaces, as the service sees it.
	File string
	// ByYou says the owner started the run (Back up now), not its schedule; By says who, when it was
	// another person (feature 053).
	ByYou bool
	By    string
	// Pin is the label the run is pinned under (feature 036), "" when it isn't. CanPin says Pin… is
	// offered: a succeeded run that isn't pinned.
	Pin    string
	CanPin bool
	// Where says where the backup is, once there is more than one place to say ("in main · copied to
	// offsite", "copying to offsite…", "deleted from main, kept in offsite"); empty with one destination
	// and no copies (feature 052). Places are the destinations that hold it, the ones a restore may read from.
	Where  string
	Places []string
}

// stripCell is one day of the restore-points strip. Kind is healthy (a day with
// a healthy run is restorable), failed (only failed runs), running (the day's
// newest run is going) or none (a day with no run: a gap). Capped says a healthy
// day's newest run failed: its bar has a failed cap. A day with a run links to
// the run the bar stands for.
type stripCell struct {
	Kind   string
	Capped bool
	Href   string
	Title  string
}

// unmountedVolume is a volume Nomad has for the app that no service mounts.
type unmountedVolume struct {
	Name, HostPath, Size string
	// Where is "this host", or the name of the server when the cluster has several.
	Where string
	// DeleteHref is the page that deletes it (feature 045), empty when Nomad doesn't say which server holds it.
	DeleteHref string
}

// restoreRow is one restore. Stopped is "stopped 4 s" for a volume restore
// once it was measured.
type restoreRow struct {
	Service, BackupID, Status, Mark, Took, Message string
	Created                                        when
	CreatedClock                                   clockTime
	Stopped                                        string
	// Scheduled says the service's restore schedule started it, from the backup pinned under Pin
	// (feature 036); else the owner did.
	Scheduled bool
	Pin       string
	// By is who restored it when it was another person than the viewer (feature 053); "" for the viewer
	// or for one from before people had names.
	By string
}

// restoreAskView is what the restore confirmation draws: the run it restores,
// whose form it is (Prefix keeps the IDs of two forms for one run apart) and
// whether the last answer said the typed name was wrong.
type restoreAskView struct {
	AppID  string
	Run    backupRun
	Prefix string
	Failed bool
	// When is the run's time, as the button says it: "26 minutes ago".
	When string
	// Places are where the backup is, offered as "Restore from" when there is more than one.
	Places []string
}

// restoreAskFor is the template function {{restoreAsk $ . ""}}.
func restoreAskFor(tab backupsTab, run backupRun, prefix string) restoreAskView {
	return restoreAskView{AppID: tab.ID, Run: run, Prefix: prefix, Failed: prefix == "" && tab.ConfirmErr == run.ID, When: run.Clock.Text, Places: run.Places}
}

// dumpImageEngines maps the repository of a database image Caravana can dump
// to the dump engine that backs it up (features 010 and 046). MariaDB and MySQL
// share one engine, which picks the dump tool the image has.
var dumpImageEngines = map[string]string{
	"postgres": app.BackupPostgres,
	"mysql":    app.BackupMySQL,
	"mariadb":  app.BackupMySQL,
	"mongo":    app.BackupMongoDB,
}

// dumpEngineOfImage is the dump engine of an image whose repository is (or ends
// in a path segment) postgres, mysql, mariadb or mongo, and the database's name
// as a person says it ("MariaDB"). ok is false for any other image.
func dumpEngineOfImage(image string) (engine, name string, ok bool) {
	ref, err := registry.Parse(image)
	if err != nil {
		return "", "", false
	}
	repo := ref.Repository
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		repo = repo[i+1:]
	}
	engine, ok = dumpImageEngines[repo]
	if !ok {
		return "", "", false
	}
	switch repo {
	case "postgres":
		name = "PostgreSQL"
	case "mysql":
		name = "MySQL"
	case "mariadb":
		name = "MariaDB"
	default:
		name = "MongoDB"
	}
	return engine, name, true
}

// isDumpImage says whether image is one the console offers a dump for.
func isDumpImage(image string) bool {
	_, _, ok := dumpEngineOfImage(image)
	return ok
}

// dumpName is how a service's dump engine is called on the page: "PostgreSQL",
// "MySQL", "MariaDB" or "MongoDB". The mysql engine serves two databases, so
// the image says which; an image that is neither (a custom one) gets "MySQL".
func dumpName(engine, image string) string {
	switch engine {
	case app.BackupMySQL:
		if _, name, ok := dumpEngineOfImage(image); ok && name == "MariaDB" {
			return "MariaDB"
		}
		return "MySQL"
	case app.BackupMongoDB:
		return "MongoDB"
	}
	return "PostgreSQL"
}

// backupEngineFor says how a service could be backed up, from what it is: a
// database image Caravana can dump (its repository is postgres, mysql, mariadb
// or mongo, and it has a port to dump over), else, with a volume, the volume
// engine. ok is false for a service with neither, which has nothing the console
// can offer. A database service on a volume gets the dump, which doesn't stop it.
func backupEngineFor(svc app.Service) (engine string, ok bool) {
	if engine, _, found := dumpEngineOfImage(svc.Image); found && len(svc.Ports) > 0 {
		return engine, true
	}
	if len(svc.Volumes) > 0 {
		return app.BackupVolume, true
	}
	return "", false
}

// engineText is a policy's engine as Configure lists it: the engine, and for
// a sqlite backup its file ("sqlite /data/app.db"), for an opensearch one its
// snapshot folder ("opensearch /usr/share/opensearch/snapshots").
func engineText(b app.Backup) string {
	switch {
	case b.Engine == app.BackupSQLite && b.File != "":
		return b.Engine + " " + b.File
	case b.Engine == app.BackupOpenSearch && b.Repository != "":
		return b.Engine + " " + b.Repository
	}
	return b.Engine
}

// mountsOf is the paths a service mounts its volumes at: "/data, /cache".
func mountsOf(svc app.Service) string {
	paths := make([]string, len(svc.Volumes))
	for i, v := range svc.Volumes {
		paths[i] = v.Path
	}
	return strings.Join(paths, ", ")
}

// upperFirst is s with its first letter in capitals: "every day" is "Every day".
func upperFirst(s string) string {
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+len(string(r)):]
	}
	return s
}

// backupsTabOf builds the tab's body: the services of the app, its runs and
// restores (newest first, as ListBackups gives them), its volumes and the
// destination (nil when none is set). extra carries what the answer to a post
// adds. It is pure.
func backupsTabOf(now time.Time, sum service.AppSummary, backups []store.BackupRecord, restores []store.RestoreRecord,
	volumes []service.VolumeView, dests []store.BackupDestination, extra backupsTab) backupsTab {
	a := sum.App
	tab := extra
	tab.ID, tab.Revision, tab.Defined, tab.Stopped = a.ID, sum.Revision, a.Defined(), sum.StoppedAt != nil
	tab.Dests = dests
	if len(dests) > 0 {
		tab.Destination = true
		tab.Bucket = storedIn(dests)
	}

	for _, svc := range a.Services {
		if svc.Backup == nil {
			engine, ok := backupEngineFor(svc)
			if !ok {
				continue
			}
			gap := backupGap{Service: svc.Name, Label: svc.Name, Engine: engine}
			if engine == app.BackupVolume {
				gap.Label = svc.Name + " · " + mountsOf(svc)
				gap.Confirm = sentence{plain("Backs up "), mono(mountsOf(svc)), plain(" on the schedule below and keeps 7. The service stops for a few seconds each time. This deploys the app.")}
				gap.Meta = "Volume"
				if size, ok := serviceVolumeBytes(svc.Name, volumes); ok {
					gap.Meta += " · " + humanBytes(size)
				}
				gap.SQLiteFile = svc.Volumes[0].Path + "/"
			} else {
				gap.Confirm = sentence{plain("Backs up the database on the schedule below and keeps 7. This deploys the app.")}
				gap.Meta = dumpName(engine, svc.Image) + " · 0 copies kept"
			}
			tab.Gaps = append(tab.Gaps, gap)
			continue
		}
		tab.BackedUp++
		var runs []store.BackupRecord
		for _, b := range backups {
			if b.Service == svc.Name {
				runs = append(runs, b)
			}
		}
		row := backupRowOf(now, a.ID, svc, runs, restores, volumes, tab)
		if row.Mark == "failed" {
			tab.Failing++
		}
		row.Open = len(tab.Rows) == 0 || svc.Name == tab.ShowAll || svc.Name == tab.PlacesFor || svc.Name == tab.ChangeFor || slices.ContainsFunc(row.Runs, func(r backupRun) bool { return r.ID == tab.ConfirmErr })
		tab.Rows = append(tab.Rows, row)
	}

	for _, v := range volumes {
		if !v.Mounted {
			u := unmountedVolume{Name: v.Name, HostPath: v.HostPath, Where: whereIs(tab.MultiServer, v.Server)}
			if v.Size != nil {
				u.Size = humanBytes(v.Size.Bytes)
			}
			if v.Server != "" {
				u.DeleteHref = volumeDeleteHref(v.Server, v.NomadName)
			}
			tab.Unmounted = append(tab.Unmounted, u)
		}
	}
	for _, x := range restores {
		row := restoreRow{Service: x.Service, BackupID: x.BackupID, Status: x.Status, Message: x.Message, Created: whenOf(now, &x.CreatedAt, ""),
			CreatedClock: clockOf(now, x.CreatedAt)}
		row.Mark = runMark(x.Status)
		row.Scheduled, row.Pin = x.Trigger == store.RestoreTriggerSchedule, x.Pin
		row.By = otherActor(x.Actor, tab.Viewer)
		if x.FinishedAt != nil {
			row.Took = durationText(x.FinishedAt.Sub(x.CreatedAt))
		}
		if x.Stopped != nil {
			row.Stopped = "stopped " + stoppedText(*x.Stopped)
		}
		tab.Restores = append(tab.Restores, row)
	}
	return tab
}

// storedIn is what the count line says the backups are stored in: the bucket with one destination (as it
// always said), the destinations' names with several.
func storedIn(dests []store.BackupDestination) string {
	if len(dests) == 1 {
		return dests[0].Bucket
	}
	names := make([]string, len(dests))
	for i, d := range dests {
		names[i] = d.Name
	}
	return strings.Join(names, ", ")
}

// whereIs says where a volume lives: "this host" with one server, else the server's name (or "this host" when
// the volume's server isn't known).
func whereIs(multi bool, server string) string {
	if multi && server != "" {
		return server
	}
	return "this host"
}

// serviceVolumeBytes is the measured size of the volumes a service mounts, and
// whether any of them has been measured.
func serviceVolumeBytes(svcName string, volumes []service.VolumeView) (int64, bool) {
	var total int64
	known := false
	for _, v := range volumes {
		if v.Size == nil || !slices.ContainsFunc(v.Mounts, func(m service.VolumeMount) bool { return m.Service == svcName }) {
			continue
		}
		total, known = total+v.Size.Bytes, true
	}
	return total, known
}

// runMark is a run's mark: a disc for one that went well, a square for one that
// failed, a half disc while it is going.
func runMark(status string) string {
	switch status {
	case store.BackupSucceeded:
		return "healthy"
	case store.BackupFailed:
		return "failed"
	case store.RestoreSkipped:
		return "idle" // it did nothing: the idle ring, not a failure
	}
	return "rolling"
}

// stateText is what a row says to a screen reader before its visible text: the
// service and how its last backup went.
func stateText(name, mark string) string {
	switch mark {
	case "healthy":
		return name + ", last backup succeeded"
	case "failed":
		return name + ", last backup failed"
	case "rolling":
		return name + ", backup running"
	}
	return name + ", never backed up"
}

// causeTable is the plain reasons a backup run fails for, as the rclone and S3
// errors say them: the first entry with a word in the message wins, so a
// specific cause beats the retries that ran out around it. A message with none
// of these words has no cause: its detail stands alone.
var causeTable = []struct {
	cause string
	words []string
}{
	{"The destination refused the connection.", []string{"connection refused"}},
	{"The destination's host name wasn't found.", []string{"no such host"}},
	{"The destination refused the access key.", []string{"accessdenied", "access denied", "invalidaccesskeyid", "signaturedoesnotmatch", "statuscode: 403", "status code: 403", "403 forbidden"}},
	{"The bucket wasn't found at the destination.", []string{"nosuchbucket", "bucket does not exist", "specified bucket"}},
	// The SDK gives up after its retries when the destination never answers well: a timeout, or no answer at all.
	{"The destination didn't answer in time.", []string{"i/o timeout", "timed out", "timeout", "deadline exceeded", "exceeded maximum number of attempt"}},
}

// causeOf is the plain reason for a failed run's message, or "".
func causeOf(message string) string {
	msg := strings.ToLower(message)
	for _, c := range causeTable {
		for _, w := range c.words {
			if strings.Contains(msg, w) {
				return c.cause
			}
		}
	}
	return ""
}

// backupRowOf builds one backed-up service's row. runs are its backups, newest first.
func backupRowOf(now time.Time, appID string, svc app.Service, runs []store.BackupRecord, restores []store.RestoreRecord,
	volumes []service.VolumeView, tab backupsTab) backupSvcRow {
	b := svc.Backup
	row := backupSvcRow{Name: svc.Name, Volume: b.Engine == app.BackupVolume, SQLite: b.Engine == app.BackupSQLite, OpenSearch: b.Engine == app.BackupOpenSearch, Mark: "idle", LastNever: true,
		Schedule: upperFirst(scheduleText(b.ScheduleOrDefault())), Keep: plural(b.KeepOrDefault(), "backup"),
		CanBackUp: tab.Destination && !tab.Stopped}
	if row.Volume {
		row.What = "Volume · " + mountsOf(svc)
		for _, v := range volumes {
			if !slices.ContainsFunc(v.Mounts, func(m service.VolumeMount) bool { return m.Service == svc.Name }) || v.HostPath == "" && v.Size == nil {
				continue
			}
			fact := v.Name
			if v.HostPath != "" {
				fact = v.HostPath + " on " + whereIs(tab.MultiServer, v.Server)
			}
			if v.Size != nil {
				fact += " · " + humanBytes(v.Size.Bytes) + ", measured " + relative(now, v.Size.MeasuredAt)
			}
			row.VolumeFacts = append(row.VolumeFacts, fact)
		}
	} else if row.SQLite {
		row.What = "SQLite · " + b.File
	} else if row.OpenSearch {
		row.What = "OpenSearch · " + b.Repository
	} else {
		row.What = dumpName(b.Engine, svc.Image)
	}

	var all int64
	sawSize := false
	for _, r := range runs {
		if r.Status == store.BackupSucceeded {
			all, sawSize = all+r.Bytes, true
		}
	}
	if sawSize {
		row.SizeAll = humanBytes(all) + " all"
	}

	for i, r := range runs {
		run := backupRun{ID: r.ID, Service: r.Service, Status: r.Status, Mark: runMark(r.Status), Message: r.Message,
			When: whenOf(now, &r.StartedAt, ""), Clock: clockOf(now, r.StartedAt), Volume: r.Engine == app.BackupVolume,
			SQLite: r.Engine == app.BackupSQLite, OpenSearch: r.Engine == app.BackupOpenSearch, File: b.File,
			CanRestore: r.Status == store.BackupSucceeded && tab.Destination && !tab.Stopped && !tab.NoMaintain,
			ByYou:      r.Trigger == store.BackupTriggerOwner && (r.Actor == "" || r.Actor == tab.Viewer),
			By:         otherActor(r.Actor, tab.Viewer),
			Pin:        r.Pin, CanPin: r.Status == store.BackupSucceeded && r.Pin == "" && !tab.NoMaintain}
		run.Where, run.Places = backupWhere(r, tab.Places[svc.Name].Primary, len(tab.Dests) > 1)
		if r.Pin != "" {
			row.Pinned++
		}
		if r.Status == store.BackupSucceeded {
			run.Size = humanBytes(r.Bytes)
		}
		if r.Status == store.BackupFailed {
			run.Cause = causeOf(r.Message)
		}
		if r.FinishedAt != nil {
			run.Took = durationText(r.FinishedAt.Sub(r.StartedAt))
		}
		if r.Stopped != nil {
			run.Stopped = "stopped " + stoppedText(*r.Stopped)
		}
		if i == 0 {
			row.Mark, row.LastNever, row.LastNow = run.Mark, false, r.Status == store.BackupRunning
			row.LastWhen, row.LastClock, row.Took, row.Stopped, row.Size = run.When, run.Clock, run.Took, run.Stopped, run.Size
			row.LastFailed = r.Status == store.BackupFailed
			if r.Status == store.BackupFailed {
				// The error is in the run's row, once.
				row.Failure = sentence{plain("The last backup failed " + relative(now, r.StartedAt) + ".")}
			}
		}
		if row.RestoreLast == nil && run.CanRestore {
			last := run
			row.RestoreLast = &last
		}
		// A pinned run is always listed: it is the one a restore schedule may need.
		if i < backupRunsShown || svc.Name == tab.ShowAll || r.Pin != "" {
			row.Runs = append(row.Runs, run)
		}
	}
	if len(runs) > backupRunsShown && svc.Name != tab.ShowAll {
		row.OlderHref = "/apps/" + appID + "/backups?all=" + svc.Name + "#svc-" + svc.Name
	}
	row.State = stateText(svc.Name, row.Mark)
	placesOf(&row, svc, tab)
	changeOf(&row, svc, tab)
	if row.Pinned > 0 {
		row.Keep += ", plus " + strconv.Itoa(row.Pinned) + " pinned"
	}
	restoreScheduleOf(&row, now, svc, runs, restores, tab)
	row.Strip = restoreStrip(now, runs)
	row.StripLabel = stripLabel(now, runs)
	return row
}

// backupWhere says where a succeeded backup is (feature 052), and which destinations hold it. own is the
// destination the record names, primary the one the service's policy resolves to now (a record from
// before destinations had names says none). With one destination and no copies there is nothing to say.
//
//	in main · copied to offsite
//	in main · copying to offsite…
//	in main · copy to offsite failed: <message>
//	deleted from main, kept in offsite
func backupWhere(r store.BackupRecord, primary string, many bool) (where string, places []string) {
	if r.Status != store.BackupSucceeded {
		return "", nil
	}
	own := r.Destination
	if own == "" {
		own = primary
	}
	if !r.Expired && own != "" {
		places = append(places, own)
	}
	var kept, going, failed []string
	for _, c := range r.Copies {
		if c.Expired || c.Destination == own {
			continue
		}
		switch c.Status {
		case store.CopySucceeded:
			kept = append(kept, c.Destination)
			places = append(places, c.Destination)
		case store.CopyFailed:
			text := "copy to " + c.Destination + " failed"
			if c.Message != "" {
				text += ": " + c.Message
			}
			failed = append(failed, text)
		default:
			going = append(going, c.Destination)
		}
	}
	if !many && len(r.Copies) == 0 && !r.Expired {
		return "", places
	}
	var parts []string
	switch {
	case r.Expired && len(kept) > 0:
		parts = append(parts, "deleted from "+own+", kept in "+strings.Join(kept, ", "))
	case r.Expired:
		parts = append(parts, "deleted from "+own)
	case own != "":
		parts = append(parts, "in "+own)
		if len(kept) > 0 {
			parts = append(parts, "copied to "+strings.Join(kept, ", "))
		}
	}
	if len(going) > 0 {
		parts = append(parts, "copying to "+strings.Join(going, ", ")+"…")
	}
	parts = append(parts, failed...)
	return strings.Join(parts, " · "), places
}

// placesOf fills the row's backup places (feature 052): the policy line, and the inputs of its "Where
// backups go" form, which draws what was posted after a refusal of that form.
func placesOf(row *backupSvcRow, svc app.Service, tab backupsTab) {
	b := svc.Backup
	pl := tab.Places[svc.Name]
	many := len(tab.Dests) > 1
	row.ManyDests = many
	switch {
	case len(pl.Copies) > 0:
		line := "to " + pl.Primary + ", copied to " + strings.Join(pl.Copies, ", ") + " (keeps " + strconv.Itoa(b.CopyKeepOrDefault()) + ")"
		if pl.Primary == "" {
			line = "copied to " + strings.Join(pl.Copies, ", ") + " (keeps " + strconv.Itoa(b.CopyKeepOrDefault()) + ")"
		}
		row.PlacesLine = line
	case many && pl.Primary != "":
		row.PlacesLine = "to " + pl.Primary
	}
	row.CanPlaces = tab.Defined && !tab.Stopped && !tab.NoConfigure && (many || b.Destination != "" || len(b.CopyTo) > 0)
	if !row.CanPlaces {
		return
	}
	dest, copies, keep := b.Destination, b.CopyTo, ""
	if b.CopyKeep > 0 {
		keep = strconv.Itoa(b.CopyKeep)
	}
	if tab.Posted != nil && tab.PlacesFor == svc.Name {
		dest, copies, keep = tab.Posted.Destination, tab.Posted.CopyTo, tab.Posted.CopyKeep
		row.PlacesField, row.PlacesErr = tab.PlacesField, tab.PlacesErr
	}
	row.CopyKeepText = keep
	row.DestChoices = []backupPlaceChoice{{Value: "", Label: "The project's default, else the installation's", On: dest == ""}}
	for _, d := range tab.Dests {
		row.DestChoices = append(row.DestChoices, backupPlaceChoice{Value: d.Name, Label: d.Name, On: d.Name == dest})
		// The destination the backups go to now can't also be a copy.
		if d.Name != pl.Primary {
			row.CopyChoices = append(row.CopyChoices, backupPlaceChoice{Value: d.Name, Label: d.Name, On: slices.Contains(copies, d.Name)})
		}
	}
}

// changeOf fills the row's "Change the policy…" form (feature 059): the engines the service can use
// (the one it has, the one backupEngineFor names, volume for a service with a volume and sqlite for one
// with a writable volume), the schedule (daily, none, or the stored line as "Keep …" when it is another)
// and the number to keep, as stored or as posted after a refusal.
func changeOf(row *backupSvcRow, svc app.Service, tab backupsTab) {
	row.CanChange = tab.Defined && !tab.Stopped && !tab.NoConfigure
	if !row.CanChange {
		return
	}
	b := svc.Backup
	engine, schedule, file, repo, keep := b.Engine, b.ScheduleOrDefault(), b.File, b.Repository, strconv.Itoa(b.KeepOrDefault())
	if b.Schedule != "" && b.Schedule != app.DefaultBackupSchedule && b.Schedule != app.BackupScheduleNever {
		schedule = b.Schedule
	}
	if p := tab.ChangePosted; p != nil && tab.ChangeFor == svc.Name {
		engine, schedule, file, repo, keep = p.Engine, p.Schedule, p.File, p.Repository, p.Keep
		row.ChangeField, row.ChangeErr = tab.ChangeField, tab.ChangeErr
	}
	row.ChangeFile, row.ChangeRepo, row.ChangeKeep = file, repo, keep

	engines := []string{b.Engine}
	if recommended, ok := backupEngineFor(svc); ok {
		engines = append(engines, recommended)
	}
	if len(svc.Volumes) > 0 {
		engines = append(engines, app.BackupVolume)
	}
	if slices.ContainsFunc(svc.Volumes, func(v app.Volume) bool { return !v.ReadOnly }) {
		engines = append(engines, app.BackupSQLite)
		if len(svc.Ports) > 0 {
			engines = append(engines, app.BackupOpenSearch) // the cluster is reached over a port
		}
	}
	seen := map[string]bool{}
	for _, e := range engines {
		if seen[e] {
			continue
		}
		seen[e] = true
		row.ChangeEngines = append(row.ChangeEngines, backupPlaceChoice{Value: e, Label: engineChoiceLabel(e), On: e == engine})
		row.ChangeHasFile = row.ChangeHasFile || e == app.BackupSQLite
		row.ChangeHasRepo = row.ChangeHasRepo || e == app.BackupOpenSearch
	}

	row.ChangeSchedules = []backupPlaceChoice{
		{Value: app.DefaultBackupSchedule, Label: "Daily at 03:00 UTC", On: schedule == app.DefaultBackupSchedule || schedule == ""},
		{Value: app.BackupScheduleNever, Label: "No automatic backups", On: schedule == app.BackupScheduleNever},
	}
	if schedule != "" && schedule != app.DefaultBackupSchedule && schedule != app.BackupScheduleNever {
		row.ChangeSchedules = append(row.ChangeSchedules, backupPlaceChoice{Value: schedule, Label: "Keep " + scheduleText(schedule), On: true})
	}
}

// engineChoiceLabel is an engine as the policy forms' select says it.
func engineChoiceLabel(engine string) string {
	switch engine {
	case app.BackupPostgres:
		return "PostgreSQL (the service keeps running)"
	case app.BackupMySQL:
		return "MySQL or MariaDB (the service keeps running)"
	case app.BackupMongoDB:
		return "MongoDB (the service keeps running)"
	case app.BackupVolume:
		return "Volume (stops the service while it runs)"
	case app.BackupSQLite:
		return "SQLite file (the service keeps running)"
	case app.BackupOpenSearch:
		return "OpenSearch or Elasticsearch snapshot (the service keeps running)"
	}
	return engine
}

// restoreScheduleOf fills the row's restore schedule (feature 036): the line that says it, how the
// newest scheduled restore went, a note when no listed backup carries the label, and what the
// "Restore on a schedule…" form starts with. runs are the service's listed backups, restores the
// app's recent ones, newest first.
func restoreScheduleOf(row *backupSvcRow, now time.Time, svc app.Service, runs []store.BackupRecord, restores []store.RestoreRecord, tab backupsTab) {
	row.CanSchedule = tab.Defined && !tab.Stopped && !tab.NoConfigure
	row.ScheduleInput, row.LabelInput, row.DefaultSchedule = "0 4 * * *", "golden", "0 4 * * *"
	r := svc.Backup.Restore
	if r == nil {
		return
	}
	row.RestoreOn, row.RestoreLabel = true, r.From
	row.ScheduleInput, row.LabelInput = r.Schedule, r.From
	row.RestoreLine = sentence{plain("Restores "), mono(r.From), plain(" " + scheduleText(r.Schedule))}
	row.NotPinned = !slices.ContainsFunc(runs, func(b store.BackupRecord) bool { return b.Pin == r.From })
	for _, x := range restores {
		if x.Service != svc.Name || x.Trigger != store.RestoreTriggerSchedule {
			continue
		}
		switch {
		case x.Status == store.BackupSucceeded:
			row.SchedLast = "last: " + relative(now, x.CreatedAt) + ", succeeded"
		case x.Status == store.BackupRunning:
			row.SchedLast = "last: running now"
		case x.Message != "":
			row.SchedLast = "last: " + x.Status + " — " + x.Message
		default:
			row.SchedLast = "last: " + x.Status
		}
		break
	}
}

// stripDay is the UTC day of t, as its midnight.
func stripDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// daysAgo is how many UTC days before now t is.
func daysAgo(now, t time.Time) int { return int(stripDay(now).Sub(stripDay(t)) / (24 * time.Hour)) }

// restoreStrip is the last 30 days as cells, oldest first and today last. A day
// is the UTC day. A day whose newest run is going is running; a day with any
// healthy run is restorable, a healthy bar (capped in failed when that day's
// newest run failed); a day with only failed runs is failed; a day with none is
// a gap. A cell with a run links to its row: the newest healthy one for a healthy
// bar. Runs are newest first.
func restoreStrip(now time.Time, runs []store.BackupRecord) []stripCell {
	cells := make([]stripCell, stripDays)
	newest := make([]int, stripDays)  // index into runs of the day's newest run, -1 for none
	healthy := make([]int, stripDays) // and of its newest healthy one
	count := make([]int, stripDays)
	for i := range cells {
		cells[i].Kind, newest[i], healthy[i] = "none", -1, -1
	}
	for i, r := range runs {
		ago := daysAgo(now, r.StartedAt)
		if ago < 0 || ago >= stripDays {
			continue
		}
		at := stripDays - 1 - ago
		count[at]++
		if newest[at] < 0 {
			newest[at] = i
		}
		if healthy[at] < 0 && r.Status == store.BackupSucceeded {
			healthy[at] = i
		}
	}
	for at := range cells {
		if newest[at] < 0 {
			continue
		}
		last := runs[newest[at]]
		shown := newest[at]
		switch {
		case last.Status == store.BackupRunning:
			cells[at].Kind = "running"
		case healthy[at] >= 0:
			cells[at].Kind, shown = "healthy", healthy[at]
			cells[at].Capped = last.Status == store.BackupFailed
		default:
			cells[at].Kind = "failed"
		}
		cells[at].Href = "#backup-" + runs[shown].ID
		when := "today"
		if ago := stripDays - 1 - at; ago > 0 {
			when = strconv.Itoa(ago) + " d ago"
		}
		title := when + " · " + runs[shown].StartedAt.UTC().Format("15:04")
		if count[at] > 1 {
			// More than one run that day: say how many and how the last went.
			how := map[string]string{store.BackupSucceeded: "healthy", store.BackupFailed: "failed", store.BackupRunning: "running"}[last.Status]
			title = when + " · " + strconv.Itoa(count[at]) + " runs, the last " + how
		} else {
			switch cells[at].Kind {
			case "healthy":
				title += " · " + humanBytes(last.Bytes)
			case "failed":
				title += " · failed"
			default:
				title += " · running"
			}
		}
		cells[at].Title = title
	}
	return cells
}

// stripLabel is the strip as one phrase: "30 days: 2 backups, 1 failed, the last 26
// minutes ago". Runs are newest first.
func stripLabel(now time.Time, runs []store.BackupRecord) string {
	total, failed := 0, 0
	for _, r := range runs {
		if ago := daysAgo(now, r.StartedAt); ago < 0 || ago >= stripDays {
			continue
		}
		total++
		if r.Status == store.BackupFailed {
			failed++
		}
	}
	if total == 0 {
		return "30 days: no backups"
	}
	label := "30 days: " + plural(total, "backup")
	if failed > 0 {
		label += ", " + strconv.Itoa(failed) + " failed"
	}
	return label + ", the last " + relative(now, runs[0].StartedAt)
}

// backupsPage draws the Backups tab with the given status.
func (s *server) backupsPage(w http.ResponseWriter, r *http.Request, status int, id string, extra backupsTab) {
	ctx := r.Context()
	sum, err := s.svc.AppSummary(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	backups, restores, err := s.svc.ListBackups(ctx, id)
	if err != nil {
		s.serverError(w, r, "list backups", err)
		return
	}
	destViews, err := s.svc.ListBackupDestinations(ctx)
	if err != nil {
		s.serverError(w, r, "read backup destinations", err)
		return
	}
	dests := make([]store.BackupDestination, len(destViews))
	for i, v := range destViews {
		dests[i] = v.BackupDestination
	}
	extra.Places = map[string]resolvedPlaces{}
	for _, svc := range sum.App.Services {
		if svc.Backup == nil {
			continue
		}
		primary, copies, placesErr := s.svc.BackupPlaces(ctx, id, *svc.Backup)
		if placesErr != nil {
			s.serverError(w, r, "resolve where backups go", placesErr)
			return
		}
		extra.Places[svc.Name] = resolvedPlaces{Primary: primary, Copies: copies}
	}
	head, err := s.appShell(r, id, "Backups")
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	head.LiveURL = "/live/apps/" + id

	volumes, err := s.svc.Volumes(ctx, id)
	if err != nil {
		s.serverError(w, r, "read volumes", err)
		return
	}
	if extra.ShowAll == "" {
		extra.ShowAll = r.URL.Query().Get("all")
	}
	extra.MultiServer = s.multiServer(ctx)
	extra.Viewer = viewerEmail(ctx)
	extra.NoDeploy, extra.NoMaintain, extra.NoConfigure = !s.can(ctx, "deploy", id), !s.can(ctx, "maintain", id), !s.can(ctx, "configure", id)
	tab := backupsTabOf(s.now(), sum, backups, restores, volumes, dests, extra)
	s.render(w, status, "app", appPage{pageData: head, appHeader: s.header(ctx, sum, "backups"), Backups: &tab})
}

// humanBytes is a size as people read it: "312 MB", "1.5 GB", "4 KB". Under 10
// of a unit it keeps one decimal (and drops a ".0"); from 10 up, whole units.
func humanBytes(n int64) string {
	if n < 1<<10 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB"}
	v, i := float64(n)/(1<<10), 0
	for v >= 1023.5 && i < len(units)-1 { // 1023.6 KB would print as "1024 KB"
		v /= 1 << 10
		i++
	}
	if v < 9.95 { // 9.96 would print as "10.0"
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + " " + units[i]
	}
	return fmt.Sprintf("%.0f %s", v, units[i])
}

// weekdays are the days of a cron expression's fifth field, 0 (or 7) being Sunday.
var weekdays = [...]string{"Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"}

// scheduleText tells a cron expression in words when it is a plain one: "every
// day at 03:00 UTC" for "0 3 * * *", "Sundays at 04:00 UTC" for "0 4 * * 0",
// "every 6 hours" for "0 */6 * * *", "every hour at :15" for "15 * * * *". Any
// other expression is shown as it is, so nothing is ever described wrongly.
// The word "never" (no automatic backups) is said as service.NoAutomaticBackups.
func scheduleText(spec string) string {
	if spec == app.BackupScheduleNever { // feature 039: not a cron line
		return strings.ToLower(service.NoAutomaticBackups[:1]) + service.NoAutomaticBackups[1:]
	}
	f := strings.Fields(spec)
	if len(f) == 5 && f[2] == "*" && f[3] == "*" {
		minute, errMinute := strconv.Atoi(f[0])
		hour, errHour := strconv.Atoi(f[1])
		goodMinute := errMinute == nil && minute >= 0 && minute <= 59
		goodHour := errHour == nil && hour >= 0 && hour <= 23
		switch {
		case !goodMinute:
		case f[4] == "*" && f[1] == "*":
			return fmt.Sprintf("every hour at :%02d", minute)
		case f[4] == "*" && goodHour:
			return fmt.Sprintf("every day at %02d:%02d UTC", hour, minute)
		case f[4] == "*" && minute == 0 && strings.HasPrefix(f[1], "*/"):
			if n, err := strconv.Atoi(f[1][2:]); err == nil && n >= 2 && n <= 23 {
				return fmt.Sprintf("every %d hours", n)
			}
		case goodHour:
			if day, err := strconv.Atoi(f[4]); err == nil && day >= 0 && day <= 7 {
				return fmt.Sprintf("%s at %02d:%02d UTC", weekdays[day%7], hour, minute)
			}
		}
	}
	return "on " + spec + " (UTC)"
}

// stoppedText is how long the service was stopped, in whole seconds ("4 s"),
// or "under 1 s" for a stop that was shorter.
func stoppedText(d time.Duration) string {
	if d < 500*time.Millisecond {
		return "under 1 s"
	}
	return fmt.Sprintf("%d s", int(math.Round(d.Seconds())))
}

// showBackups answers GET /apps/{id}/backups.
func (s *server) showBackups(w http.ResponseWriter, r *http.Request, session string) {
	s.backupsPage(w, r, http.StatusOK, r.PathValue("id"), backupsTab{})
}

// backUpNow answers POST /apps/{id}/backups: one service's backup, now.
func (s *server) backUpNow(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	_, err := s.svc.BackUpNow(r.Context(), id, r.PostForm.Get("service"))
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/backups", http.StatusSeeOther)
		return
	}
	s.refuseBackup(w, r, id, err, backUpWords)
}

// setBackupPolicy answers POST /apps/{id}/backups/policy: "Back up daily" on a
// service with something to back up and no policy. It sets the policy the
// service's kind calls for (an engine, 03:00 UTC, the last 7) and deploys, on the
// condition that the app still has the revision the page was drawn from.
func (s *server) setBackupPolicy(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	revision, ok := s.formRevision(w, r, "set the backup")
	if !ok {
		return
	}
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("service"))
	i, found := serviceNamed(rec.App, name)
	if !found {
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain("This app has no service "), mono(name), plain(".")}})
		return
	}
	engine, can := backupEngineFor(rec.App.Services[i])
	if !can {
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{mono(name), plain(" has no database or volume to back up.")}})
		return
	}
	policy := app.Backup{Engine: engine, Schedule: app.DefaultBackupSchedule, Keep: app.DefaultBackupKeep}
	// "No automatic backups" (feature 039): Back up now and pinning only.
	if r.PostForm.Get("schedule") == app.BackupScheduleNever {
		policy.Schedule = app.BackupScheduleNever
	}
	// "Back up a SQLite file instead" (feature 029) names the engine and the
	// file; the model checks the file, and a refusal is drawn as the notice.
	if r.PostForm.Get("engine") == app.BackupSQLite {
		policy.Engine, policy.File = app.BackupSQLite, strings.TrimSpace(r.PostForm.Get("file"))
	}
	deployment, err := s.svc.SetBackupPolicy(ctx, id, name, policy, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+deployment.Deployment.ID, http.StatusSeeOther)
		return
	}
	edited := rec.App
	edited.Services = slices.Clone(edited.Services)
	edited.Services[i].Backup = &policy
	var fieldErr *app.FieldError
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case errors.Is(err, service.ErrAppChanged):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(changedSincePage)}})
	case errors.As(err, &fieldErr) && fieldErr.Field == "service":
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(fieldErr.Message + ". Reload the page.")}})
	default:
		status, notice, ok := refusalOf(edited, err)
		if !ok {
			s.serverError(w, r, "set a backup policy", err)
			return
		}
		s.backupsPage(w, r, status, id, backupsTab{Notice: notice})
	}
}

// restoreBackup answers POST /apps/{id}/backups/{backupId}/restore. The form
// must carry the service's name as "confirm", exactly.
func (s *server) restoreBackup(w http.ResponseWriter, r *http.Request, session string) {
	id, backupID := r.PathValue("id"), r.PathValue("backupId")
	if !s.readForm(w, r) {
		return
	}
	if r.PostForm.Get("confirm") != serviceOfBackup(backupID) {
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{ConfirmErr: backupID})
		return
	}
	// A restore that has to look for its backup runs a job and waits for it, which outlasts the server's
	// 30 s write timeout.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.svc.RestoreAnswerWithin())); err != nil {
		s.log.Warn("can't extend the write deadline of a restore", "app", id, "error", err)
	}
	_, err := s.svc.Restore(r.Context(), id, backupID, strings.TrimSpace(r.PostForm.Get("from")))
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/backups", http.StatusSeeOther)
		return
	}
	s.refuseBackup(w, r, id, err, restoreWords(err))
}

// serviceOfBackup is the service a backup ID belongs to: the ID is "<service>-<unix seconds>", and a
// service's name may hold "-" too, so the service ends at the last one.
func serviceOfBackup(backupID string) string {
	if i := strings.LastIndex(backupID, "-"); i >= 0 {
		return backupID[:i]
	}
	return backupID
}

// pinBackup answers POST /apps/{id}/backups/{backupId}/pin (feature 036): the run gets the label of
// the form. The label moves from the backup that had it, as the sentence under Pin… says.
func (s *server) pinBackup(w http.ResponseWriter, r *http.Request, session string) {
	id, backupID := r.PathValue("id"), r.PathValue("backupId")
	if !s.readForm(w, r) {
		return
	}
	if _, err := s.svc.PinBackup(r.Context(), id, backupID, strings.TrimSpace(r.PostForm.Get("label"))); err != nil {
		s.refuseBackup(w, r, id, err, pinWords("Pin it again."))
		return
	}
	http.Redirect(w, r, "/apps/"+id+"/backups#svc-"+serviceOfBackup(backupID), http.StatusSeeOther)
}

// unpinBackup answers POST /apps/{id}/backups/{backupId}/unpin.
func (s *server) unpinBackup(w http.ResponseWriter, r *http.Request, session string) {
	id, backupID := r.PathValue("id"), r.PathValue("backupId")
	if !s.readForm(w, r) {
		return
	}
	if _, err := s.svc.UnpinBackup(r.Context(), id, backupID); err != nil {
		s.refuseBackup(w, r, id, err, pinWords("Unpin it again."))
		return
	}
	http.Redirect(w, r, "/apps/"+id+"/backups#svc-"+serviceOfBackup(backupID), http.StatusSeeOther)
}

// labelSentence is what a label that isn't one is told.
const labelSentence = "A label is 1 to 32 lowercase letters, digits or hyphens, starting and ending with a letter or digit."

// setRestoreSchedule answers POST /apps/{id}/backups/restore-schedule (feature 036): a service's
// restore schedule is set, or with an empty schedule removed, as a deploy of the stored app on the
// revision the page was drawn from. The schedule and the label are given together or not at all.
func (s *server) setRestoreSchedule(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	revision, ok := s.formRevision(w, r, "set the restore schedule")
	if !ok {
		return
	}
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("service"))
	i, found := serviceNamed(rec.App, name)
	if !found || rec.App.Services[i].Backup == nil {
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain("This app has no backed-up service "), mono(name), plain(".")}})
		return
	}

	var restore *app.RestoreSchedule
	spec, from := strings.TrimSpace(r.PostForm.Get("schedule")), strings.TrimSpace(r.PostForm.Get("from"))
	switch {
	case r.PostForm.Get("stop") != "" || spec == "" && from == "":
		// Stop restoring: "Stop restoring" or an emptied form.
	case spec == "" || from == "":
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain("Give both a schedule and a label, or neither.")}})
		return
	case !app.ValidLabel(from):
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain(labelSentence)}})
		return
	default:
		restore = &app.RestoreSchedule{Schedule: spec, From: from}
	}

	deployment, err := s.svc.SetRestoreSchedule(ctx, id, name, restore, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+deployment.Deployment.ID, http.StatusSeeOther)
		return
	}
	edited := rec.App
	edited.Services = slices.Clone(edited.Services)
	policy := *edited.Services[i].Backup
	policy.Restore = restore
	edited.Services[i].Backup = &policy
	var fieldErr *app.FieldError
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case errors.Is(err, service.ErrAppChanged):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(changedSincePage)}})
	case errors.Is(err, service.ErrAppStopped):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(appStoppedText)}})
	case errors.As(err, &fieldErr) && fieldErr.Field == "service":
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(fieldErr.Message + ". Reload the page.")}})
	case errors.As(err, &fieldErr) && strings.HasSuffix(fieldErr.Field, ".backup.restore.schedule"):
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain("The schedule " + fieldErr.Message)}})
	default:
		status, notice, ok := refusalOf(edited, err)
		if !ok {
			s.serverError(w, r, "set a restore schedule", err)
			return
		}
		s.backupsPage(w, r, status, id, backupsTab{Notice: notice})
	}
}

// setBackupPlaces answers POST /apps/{id}/backups/places (feature 052): where a service's backups go and
// are copied, as a deploy of the stored app on the revision the page was drawn from. A refusal draws the
// tab again with the form open, what was posted and the refusal at its field.
func (s *server) setBackupPlaces(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	revision, ok := s.formRevision(w, r, "set where backups go")
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("service"))
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	if i, found := serviceNamed(rec.App, name); !found || rec.App.Services[i].Backup == nil {
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain("This app has no backed-up service "), mono(name), plain(".")}})
		return
	}

	posted := &placesPosted{Destination: strings.TrimSpace(r.PostForm.Get("destination")), CopyKeep: strings.TrimSpace(r.PostForm.Get("copyKeep"))}
	for _, c := range r.PostForm["copyTo"] {
		if c = strings.TrimSpace(c); c != "" && !slices.Contains(posted.CopyTo, c) {
			posted.CopyTo = append(posted.CopyTo, c)
		}
	}
	refuse := func(status int, field, text string) {
		s.backupsPage(w, r, status, id, backupsTab{PlacesFor: name, PlacesField: field, PlacesErr: sentence{plain(text)}, Posted: posted})
	}
	keep := 0
	if posted.CopyKeep != "" {
		n, convErr := strconv.Atoi(posted.CopyKeep)
		if convErr != nil {
			refuse(http.StatusUnprocessableEntity, "copyKeep", "The number of backups to keep in a copy must be a whole number.")
			return
		}
		keep = n
	}

	deployment, err := s.svc.SetBackupPlaces(ctx, id, name, posted.Destination, posted.CopyTo, keep, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+deployment.Deployment.ID, http.StatusSeeOther)
		return
	}
	var fieldErr *app.FieldError
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case errors.Is(err, service.ErrAppChanged):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(changedSincePage)}})
	case errors.Is(err, service.ErrAppStopped):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(appStoppedText)}})
	case errors.As(err, &fieldErr) && fieldErr.Field == "service":
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(fieldErr.Message + ". Reload the page.")}})
	case errors.As(err, &fieldErr) && strings.Contains(fieldErr.Field, ".backup."):
		field := ""
		switch {
		case strings.HasSuffix(fieldErr.Field, ".destination"):
			field = "destination"
		case strings.Contains(fieldErr.Field, ".copyTo"):
			field = "copyTo"
		case strings.HasSuffix(fieldErr.Field, ".copyKeep"):
			field = "copyKeep"
		}
		refuse(http.StatusUnprocessableEntity, field, capital(strings.TrimSuffix(fieldErr.Message, "."))+".")
	default:
		edited := rec.App
		status, notice, ok := refusalOf(edited, err)
		if !ok {
			s.serverError(w, r, "set where backups go", err)
			return
		}
		s.backupsPage(w, r, status, id, backupsTab{Notice: notice})
	}
}

// changeBackupPolicy answers POST /apps/{id}/backups/policy/change (feature 059): the engine, database
// file, schedule and number to keep of a service that already has a policy, as a deploy of the stored app
// on the revision the page was drawn from. Its restore schedule, destination and copies stay as they are.
// A refusal draws the tab again with the form open, what was posted and the refusal at its field.
func (s *server) changeBackupPolicy(w http.ResponseWriter, r *http.Request, session string) {
	ctx := r.Context()
	id := r.PathValue("id")
	if !s.readForm(w, r) {
		return
	}
	revision, ok := s.formRevision(w, r, "change the policy")
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PostForm.Get("service"))
	rec, err := s.svc.GetApp(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	i, found := serviceNamed(rec.App, name)
	if !found || rec.App.Services[i].Backup == nil {
		s.backupsPage(w, r, http.StatusUnprocessableEntity, id, backupsTab{Notice: sentence{plain("This app has no backed-up service "), mono(name), plain(".")}})
		return
	}

	posted := &changePosted{Engine: strings.TrimSpace(r.PostForm.Get("engine")), File: strings.TrimSpace(r.PostForm.Get("file")), Repository: strings.TrimSpace(r.PostForm.Get("repository")),
		Schedule: strings.TrimSpace(r.PostForm.Get("schedule")), Keep: strings.TrimSpace(r.PostForm.Get("keep"))}
	refuse := func(status int, field, text string) {
		s.backupsPage(w, r, status, id, backupsTab{ChangeFor: name, ChangeField: field, ChangeErr: sentence{plain(text)}, ChangePosted: posted})
	}
	keep := 0
	if posted.Keep != "" {
		n, convErr := strconv.Atoi(posted.Keep)
		if convErr != nil || n < 1 || n > 100 {
			refuse(http.StatusUnprocessableEntity, "keep", "Enter a whole number from 1 to 100.")
			return
		}
		keep = n
	}
	file, repository := "", ""
	if posted.Engine == app.BackupSQLite {
		file = posted.File // the file belongs to the SQLite engine alone
	}
	if posted.Engine == app.BackupOpenSearch {
		repository = posted.Repository // and the snapshot folder to the OpenSearch one
	}

	deployment, err := s.svc.ChangeBackupPolicy(ctx, id, name, posted.Engine, file, repository, posted.Schedule, keep, service.Condition{IfRevision: revision}, app.TriggerConsole)
	if err == nil {
		http.Redirect(w, r, "/apps/"+id+"/deployments#deployment-"+deployment.Deployment.ID, http.StatusSeeOther)
		return
	}
	var fieldErr *app.FieldError
	switch {
	case errors.Is(err, store.ErrNotFound):
		s.appNotFound(w, r, id)
	case errors.Is(err, service.ErrAppChanged):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(changedSincePage)}})
	case errors.Is(err, service.ErrAppStopped):
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(appStoppedText)}})
	case errors.As(err, &fieldErr) && fieldErr.Field == "service":
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: sentence{plain(fieldErr.Message + ". Reload the page.")}})
	case errors.As(err, &fieldErr) && strings.Contains(fieldErr.Field, ".backup"):
		field := ""
		for _, f := range []string{"engine", "file", "repository", "schedule", "keep"} {
			if strings.HasSuffix(fieldErr.Field, ".backup."+f) {
				field = f
			}
		}
		refuse(http.StatusUnprocessableEntity, field, capital(strings.TrimSuffix(fieldErr.Message, "."))+".")
	default:
		edited := rec.App
		status, notice, ok := refusalOf(edited, err)
		if !ok {
			s.serverError(w, r, "change a backup policy", err)
			return
		}
		s.backupsPage(w, r, status, id, backupsTab{Notice: notice})
	}
}

// backupWords are what one of the actions on a backup says when it didn't end because of Nomad, or
// because the service's copy went away while it was starting.
type backupWords struct {
	stalled     string // follows "Nomad didn't answer in time", also when the connection broke after a write left
	unreachable string // a whole sentence
	answered    string // follows "Nomad answered with an error, so ", before the cause
	copyGone    string // a whole sentence
}

var backUpWords = backupWords{
	stalled:     ", so the backup may not have started. Try again in a moment.",
	unreachable: "Nomad can't be reached right now, so the backup didn't start. Try again in a moment.",
	answered:    "the backup didn't start",
	copyGone:    "The service's copy went away, so the backup didn't start. Try again when a copy is running.",
}

// restoreWords are Restore's. A stall before the place to read from was known leaves nothing restored;
// after that the restore may have started, and the list says whether it did.
func restoreWords(err error) backupWords {
	words := backupWords{
		stalled:     ", so the restore may have started. Check the list below before you restore again.",
		unreachable: "Nomad can't be reached right now, so nothing was restored. Try again in a moment.",
		answered:    "nothing was restored",
		copyGone:    "The service's copy went away, so nothing was restored. Try again when a copy is running.",
	}
	if errors.Is(err, service.ErrNothingRestored) {
		words.stalled = ", so nothing was restored. Try again in a moment."
	}
	return words
}

// pinWords are Pin's and Unpin's, which write the backup job's variable; again names the action that
// settles a stall.
func pinWords(again string) backupWords {
	return backupWords{
		stalled:     ", so the backup job may not have the change. " + again,
		unreachable: "Nomad can't be reached right now, so the pin wasn't changed. Try again in a moment.",
		answered:    "the pin wasn't changed",
	}
}

// refuseBackup draws the tab again with why an action on a backup didn't happen, in that action's words.
// An error that is neither Nomad's nor one of the service's is the error page.
func (s *server) refuseBackup(w http.ResponseWriter, r *http.Request, id string, err error, words backupWords) {
	status, notice := http.StatusConflict, ""
	var fe *app.FieldError
	var unreachable *service.BackupUnreachableError
	var missing *service.BackupMissingError
	switch {
	case errors.Is(err, service.ErrAppStopped):
		notice = appStoppedText
	case errors.Is(err, service.ErrBackupRunning):
		notice = "A backup or restore of this service is running. Try again when it ends."
	case errors.Is(err, service.ErrAppBusy):
		notice = "The app is busy: a deploy or a backup run has it. Try again when it ends."
	case errors.Is(err, service.ErrCopyGone):
		notice = words.copyGone
	case errors.Is(err, service.ErrNoRunningCopy):
		notice = "The service has no running copy. Start it with a deploy first."
	case errors.Is(err, service.ErrNoBackupDestination):
		notice = "No backup destination is set. Set one in Settings first."
	case errors.As(err, &missing):
		words := missing.Words(func(string) string { return nameSlot })
		s.backupsPage(w, r, http.StatusConflict, id, backupsTab{Notice: withName(words, missing.Places...)})
		return
	case errors.As(err, &unreachable):
		s.log.Warn("restore: a place of the backup couldn't be reached", "app", id, "error", err)
		words := unreachable.Words(func(string) string { return nameSlot })
		s.backupsPage(w, r, http.StatusBadGateway, id, backupsTab{Notice: withName(words, slices.Concat(unreachable.Missing, unreachable.Unreachable)...)})
		return
	case errors.Is(err, store.ErrNotFound):
		if _, appErr := s.svc.GetApp(r.Context(), id); errors.Is(appErr, store.ErrNotFound) {
			s.appNotFound(w, r, id)
			return
		}
		status, notice = http.StatusNotFound, err.Error()
	case errors.As(err, &fe):
		status, notice = http.StatusUnprocessableEntity, fe.Message
	case errors.Is(err, deploy.ErrCheckUnfinished):
		// Only a restore that has to look for its backup runs a check. "90 s" is the check job's own wait
		// (deploy.Timing.CheckWait).
		s.log.Warn("restore: the backup wasn't looked for in time", "app", id, "error", err)
		status, notice = http.StatusBadGateway, "Caravana couldn't find the backup within 90 s, so nothing was restored. Choose a place under Restore from, or try again."
	case fromNomad(err) || errors.Is(err, secrets.ErrUnavailable):
		s.log.Warn("backup from the console failed", "app", id, "error", err)
		status, notice = http.StatusBadGateway, sentRefusal(err, words.stalled, words.unreachable, words.answered)
	default:
		s.serverError(w, r, "change a backup", err)
		return
	}
	s.backupsPage(w, r, status, id, backupsTab{Notice: sentence{plain(notice)}})
}

// otherActor is the actor of a record when it is not the person looking: "" for them, or for a record
// with none.
func otherActor(actor, viewer string) string {
	if actor == viewer {
		return ""
	}
	return actor
}
