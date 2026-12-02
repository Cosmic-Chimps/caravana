package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/secrets/secretstest"
	"github.com/cosmic-chimps/caravana/internal/selfbackup"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// plainApp is whoami under another ID and host, so several apps can be live at once.
func plainApp(id string) app.App {
	a := whoamiAs(id)
	a.Services[0].Replicas = nil
	a.Services[0].Domains = []app.Domain{{Host: id + ".localhost", Port: "http"}}
	return a
}

// restored is a Caravana that started on the database a restore brought, over a Nomad that has no jobs.
type restored struct {
	*selfEnv
	svc    *Service
	store  *store.Store
	nomad  *deploytest.Nomad
	logs   *lockedBuffer
	result HostRestoreResult
}

// restoreAndStart restores the backup of e's installation onto a new server and starts a service on it.
func (e *selfEnv) restoreAndStart(t *testing.T, key selfbackup.RecoveryKey) *restored {
	t.Helper()
	to := newRestoreTarget(t, e)
	res, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, ""))
	if err != nil {
		t.Fatalf("RestoreFromBackup: %v", err)
	}
	st, err := store.Open(context.Background(), to.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	to.nomad.Succeed()
	// The secrets' values live in Nomad Variables in production and come back with the restore; the fake
	// provider of these tests stands for them.
	sec := secretstest.New()
	apps, _ := e.store.ListApps(context.Background())
	for _, a := range apps {
		sec.SetLive(a.App.ID, e.secrets.Live(a.App.ID))
	}
	logs := &lockedBuffer{}
	svc := startServiceLogging(t, st, newDeployer(t, e.registry, to.nomad), sec, slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return &restored{selfEnv: e, svc: svc, store: st, nomad: to.nomad, logs: logs, result: res}
}

// waitRestoreDone waits for the restore to end.
func (r *restored) waitRestoreDone(t *testing.T) store.SelfRestore {
	t.Helper()
	var got store.SelfRestore
	waitFor(t, "the restore to end", func() bool {
		v, ok, err := r.store.LatestSelfRestore(context.Background())
		got = v
		return err == nil && ok && v.Status == store.SelfRestoreDone
	})
	return got
}

func (r *restored) items(t *testing.T) map[string]store.SelfRestoreItem {
	t.Helper()
	rest, ok, err := r.store.LatestSelfRestore(context.Background())
	if err != nil || !ok {
		t.Fatalf("no restore: %v", err)
	}
	list, err := r.store.ListSelfRestoreItems(context.Background(), rest.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]store.SelfRestoreItem{}
	for _, it := range list {
		out[it.Kind+"/"+it.App+"/"+it.Service] = it
	}
	return out
}

func TestARestoredInstallationRedeploysItsAppsOneAtATime(t *testing.T) {
	e := newSelfEnv(t, true)
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	ctx := context.Background()
	deployHealthy(t, e.env, plainApp("alpha"))
	deployHealthy(t, e.env, plainApp("delta"))
	deployHealthy(t, e.env, plainApp("beta"))
	if _, err := e.svc.StopApp(ctx, "beta", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateAppOnly(ctx, app.App{ID: "gamma", Name: "gamma"}); err != nil {
		t.Fatal(err)
	}
	e.variables()
	key := e.makeKey(t)
	e.backupNow(t)

	r := e.restoreAndStart(t, key)
	rest := r.waitRestoreDone(t)
	if rest.Object != r.result.Object || rest.BackupVersion != r.result.Meta.Version {
		t.Errorf("restore = %+v", rest)
	}
	items := r.items(t)
	if len(items) != 4 {
		t.Fatalf("items = %+v", items)
	}
	for _, id := range []string{"alpha", "delta"} {
		it := items["redeploy/"+id+"/"]
		if it.Status != store.RestoreItemDone || it.Ref == "" || it.Reason != "" {
			t.Fatalf("%s = %+v", id, it)
		}
		dep, err := r.store.GetDeployment(ctx, it.Ref)
		if err != nil || dep.Deployment.Trigger != app.TriggerRestore || dep.Status != store.StatusHealthy {
			t.Errorf("%s's deployment = %+v, %v", id, dep, err)
		}
		if r.nomad.Job(id) == nil {
			t.Errorf("Nomad has no job %s after the restore", id)
		}
	}
	if it := items["redeploy/beta/"]; it.Status != store.RestoreItemSkipped || !strings.Contains(it.Reason, "stopped") || r.nomad.Job("beta") != nil {
		t.Errorf("beta = %+v", it)
	}
	if it := items["redeploy/gamma/"]; it.Status != store.RestoreItemSkipped || !strings.Contains(it.Reason, "no definition yet") {
		t.Errorf("gamma = %+v", it)
	}
	// One at a time: alpha ends before delta starts.
	a, d := items["redeploy/alpha/"], items["redeploy/delta/"]
	if a.EndedAt.IsZero() || d.StartedAt.IsZero() || a.EndedAt.After(d.StartedAt) {
		t.Errorf("alpha ended %v, delta started %v", a.EndedAt, d.StartedAt)
	}

	// The view says the restore is shown, with its items; a start of the stopped app deploys its version again
	// even though this Nomad never had the job.
	view, err := r.svc.SelfRestoreLatest(WithPrincipal(ctx, selfAdmin))
	if err != nil || !view.Shown || len(view.Items) != 4 {
		t.Fatalf("view = %+v, %v", view, err)
	}
	if _, err := r.svc.StartApp(ctx, "beta", app.TriggerManual); err != nil {
		t.Fatalf("StartApp of an app Nomad has no job for: %v", err)
	}
	if rec, _ := r.store.GetApp(ctx, "beta"); rec.StoppedAt != nil {
		t.Error("beta is still stopped")
	}
	waitFor(t, "beta to be deployed", func() bool { return r.nomad.Job("beta") != nil })
}

func TestARestoreGoesOnAfterARestartOfCaravana(t *testing.T) {
	e := newSelfEnv(t, true)
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	deployHealthy(t, e.env, plainApp("alpha"))
	key := e.makeKey(t)
	e.backupNow(t)
	to := newRestoreTarget(t, e)
	res, err := RestoreFromBackup(context.Background(), e.hostRestore(t, to, key, ""))
	if err != nil {
		t.Fatal(err)
	}
	// A first process planned the restore, marked it running and ended with the item still waiting.
	st := openRestored(t, to.dir)
	ctx := context.Background()
	if err := st.SetSelfRestoreStatus(ctx, res.ID, store.SelfRestoreRunning, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSelfRestoreItems(ctx, res.ID, []SelfRestoreItem{{Kind: store.RestoreItemRedeploy, App: "alpha", Status: store.RestoreItemWaiting}}); err != nil {
		t.Fatal(err)
	}
	to.nomad.Succeed()
	startServiceLogging(t, st, newDeployer(t, e.registry, to.nomad), secretstest.New(), discardLogger())
	waitFor(t, "the restore to end", func() bool {
		r, _, _ := st.LatestSelfRestore(ctx)
		return r.Status == store.SelfRestoreDone
	})
	items, _ := st.ListSelfRestoreItems(ctx, res.ID)
	if len(items) != 1 || items[0].Status != store.RestoreItemDone {
		t.Errorf("items = %+v (a second start must not plan the restore again)", items)
	}
}

func TestARestoredAppThatFailsIsReportedAndTheRestoreEnds(t *testing.T) {
	e := newSelfEnv(t, true)
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	deployHealthy(t, e.env, plainApp("alpha"))
	key := e.makeKey(t)
	e.backupNow(t)
	// The image is gone from the registry by the time the new server redeploys it.
	e.registry.Delete("traefik/whoami", whoamiDigest)
	r := e.restoreAndStart(t, key)
	r.waitRestoreDone(t)
	it := r.items(t)["redeploy/alpha/"]
	if it.Status != store.RestoreItemFailed || !strings.Contains(it.Reason, "image") {
		t.Errorf("alpha = %+v", it)
	}
	if r.nomad.Job("alpha") != nil {
		t.Error("a job was registered for an image that is gone")
	}
}

func TestStartOfAnAppWhoseJobIsGoneKeepsItStoppedWhenTheDeployIsRefused(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)
	deployHealthy(t, e, plainApp("alpha"))
	if _, err := e.svc.StopApp(ctx, "alpha", app.TriggerManual); err != nil {
		t.Fatal(err)
	}
	client, err := deploy.NewNomadClient(e.nomad.Addr(), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.Jobs().Deregister("alpha", true, nil); err != nil {
		t.Fatal(err)
	}
	e.registry.Delete("traefik/whoami", whoamiDigest)
	var ie *deploy.ImageError
	if _, err := e.svc.StartApp(ctx, "alpha", app.TriggerManual); !errors.As(err, &ie) {
		t.Fatalf("StartApp with the image gone = %v, want the image's error", err)
	}
	if rec, _ := e.store.GetApp(ctx, "alpha"); rec.StoppedAt == nil {
		t.Error("the refused start took the stop marker off")
	}
	// With the image back, the same start works, and the job is made again from the pinned version.
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	if _, err := e.svc.StartApp(ctx, "alpha", app.TriggerManual); err != nil {
		t.Fatalf("StartApp = %v", err)
	}
	if rec, _ := e.store.GetApp(ctx, "alpha"); rec.StoppedAt != nil {
		t.Error("alpha is still stopped")
	}
	waitFor(t, "the job to come back", func() bool { return e.nomad.Job("alpha") != nil })
}

// The data step restores each service's newest backup that isn't gone, one at a time, once its app is back.
func TestTheDataStepRestoresTheNewestBackupOfEachServiceOnceItsAppIsBack(t *testing.T) {
	ctx := context.Background()
	e := newSelfEnv(t, true)
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	database := plainApp("shop")
	database.Services[0].Env = []app.EnvVar{{Name: "POSTGRES_PASSWORD", Value: "plain-" + marker}}
	database.Services[0].Backup = &app.Backup{Engine: app.BackupPostgres, Keep: 3}
	deployHealthy(t, e.env, database)
	other := plainApp("plain") // no backup policy: nothing to restore
	deployHealthy(t, e.env, other)
	// Two succeeded backups and an expired newer one: the newest that isn't gone is the one.
	for _, b := range []store.BackupRecord{
		{AppID: "shop", ID: "b1", Service: "web", JobID: "j1", Status: store.BackupSucceeded, Object: "k/1.dump", Engine: app.BackupPostgres,
			StartedAt: time.Now().Add(-3 * time.Hour)},
		{AppID: "shop", ID: "b2", Service: "web", JobID: "j2", Status: store.BackupSucceeded, Object: "k/2.dump", Engine: app.BackupPostgres,
			StartedAt: time.Now().Add(-2 * time.Hour)},
		{AppID: "shop", ID: "b3", Service: "web", JobID: "j3", Status: store.BackupSucceeded, Object: "k/3.dump", Engine: app.BackupPostgres,
			Expired: true, StartedAt: time.Now().Add(-1 * time.Hour)},
	} {
		if err := e.store.SaveBackup(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	key := e.makeKey(t)
	e.backupNow(t)

	r := e.restoreAndStart(t, key)
	r.waitRestoreDone(t)
	adm := WithPrincipal(ctx, selfAdmin)
	view, err := r.svc.SelfRestoreLatest(adm)
	if err != nil || len(view.Data) != 1 || view.Data[0].App != "shop" || view.Data[0].BackupID != "b2" {
		t.Fatalf("data candidates = %+v, %v", view.Data, err)
	}

	// Only an admin may ask; the restore must be the installation's own.
	if _, err := r.svc.RestoreSelfRestoreData(WithPrincipal(ctx, Principal{PersonID: "p9", Email: "m@example.com", OrgRole: OrgMember}), view.Restore.ID); !notAllowed(err) {
		t.Errorf("a member: %v", err)
	}
	if _, err := r.svc.RestoreSelfRestoreData(adm, strings.Repeat("0", 32)); !errors.Is(err, ErrSelfRestoreNotFound) {
		t.Errorf("another restore: %v", err)
	}
	started, err := r.svc.RestoreSelfRestoreData(adm, view.Restore.ID)
	if err != nil {
		t.Fatalf("RestoreSelfRestoreData: %v", err)
	}
	if len(started.Items) == 0 || len(started.Data) != 0 {
		t.Errorf("started = %+v", started)
	}
	// A second ask while it goes is refused.
	if _, err := r.svc.RestoreSelfRestoreData(adm, view.Restore.ID); !errors.Is(err, ErrSelfRestoreDataRunning) {
		t.Errorf("a second ask: %v", err)
	}
	waitFor(t, "the restore job", func() bool { return r.nomad.Job("shop_web_restore") != nil })
	if job := r.nomad.Job("shop_web_restore"); job.Meta["backup_key"] != "k/2.dump" {
		t.Errorf("the restore job reads %q, want the newest backup that isn't gone (k/2.dump)", job.Meta["backup_key"])
	}
	r.nomad.FinishRun("shop_web_restore", true, "", "", "")
	waitFor(t, "the data item to be done", func() bool {
		it := r.items(t)["data/shop/web"]
		return it.Status == store.RestoreItemDone
	})
	it := r.items(t)["data/shop/web"]
	recs, _ := r.store.ListRestores(ctx, "shop", 5)
	if len(recs) != 1 || it.Ref != recs[0].ID || recs[0].BackupID != "b2" || recs[0].Status != store.BackupSucceeded {
		t.Errorf("item = %+v, restores = %+v", it, recs)
	}
}

func TestTheDataStepSkipsAServiceWhoseAppIsNotBackAndAsksForNothingWhenThereIsNothing(t *testing.T) {
	ctx := context.Background()
	e := newSelfEnv(t, true)
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	database := plainApp("shop")
	database.Services[0].Env = []app.EnvVar{{Name: "POSTGRES_PASSWORD", Value: "plain-" + marker}}
	database.Services[0].Backup = &app.Backup{Engine: app.BackupPostgres, Keep: 3}
	deployHealthy(t, e.env, database)
	if err := e.store.SaveBackup(ctx, store.BackupRecord{AppID: "shop", ID: "b1", Service: "web", JobID: "j1", Status: store.BackupSucceeded,
		Object: "k/1.dump", Engine: app.BackupPostgres, StartedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	key := e.makeKey(t)
	e.backupNow(t)
	e.registry.Delete("traefik/whoami", whoamiDigest) // the redeploy of shop fails
	r := e.restoreAndStart(t, key)
	r.waitRestoreDone(t)
	adm := WithPrincipal(ctx, selfAdmin)
	view, _ := r.svc.SelfRestoreLatest(adm)
	if _, err := r.svc.RestoreSelfRestoreData(adm, view.Restore.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the data item to be skipped", func() bool { return r.items(t)["data/shop/web"].Status == store.RestoreItemSkipped })
	if it := r.items(t)["data/shop/web"]; !strings.Contains(it.Reason, "its app isn't back") {
		t.Errorf("item = %+v", it)
	}
	if r.nomad.Job("shop_web_restore") != nil {
		t.Error("a restore job was made for an app that isn't back")
	}
	// With no service that has a backup, there is nothing to ask for.
	lone := newSelfEnv(t, true)
	lone.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	lone.nomad.Succeed()
	deployHealthy(t, lone.env, plainApp("alpha"))
	k2 := lone.makeKey(t)
	lone.backupNow(t)
	r2 := lone.restoreAndStart(t, k2)
	r2.waitRestoreDone(t)
	v2, _ := r2.svc.SelfRestoreLatest(adm)
	if _, err := r2.svc.RestoreSelfRestoreData(adm, v2.Restore.ID); !errors.Is(err, ErrNoRestorableData) {
		t.Errorf("nothing to restore: %v", err)
	}
	// A never-restored installation has no restore.
	if _, err := lone.svc.SelfRestoreLatest(adm); !errors.Is(err, ErrSelfRestoreNotFound) {
		t.Errorf("a never restored installation: %v", err)
	}
}

// What a restore shows holds no secret: not a variable's item, not the destination's key, not a key.
func TestARestoreShowsNoSecret(t *testing.T) {
	e := newSelfEnv(t, true)
	e.registry.AddIndex("traefik/whoami", "latest", whoamiDigest)
	e.nomad.Succeed()
	deployHealthy(t, e.env, plainApp("alpha"))
	e.variables()
	res, err := e.svc.CreateRecoveryKey(e.own, false)
	if err != nil {
		t.Fatal(err)
	}
	e.waitIdle(t)
	key, _ := selfbackup.ParseKey(res.Key)
	e.backupNow(t)
	r := e.restoreAndStart(t, key)
	r.waitRestoreDone(t)
	view, err := r.svc.SelfRestoreLatest(WithPrincipal(context.Background(), selfAdmin))
	if err != nil {
		t.Fatal(err)
	}
	hay := r.logs.String() + "\n" + strings.Join([]string{view.Restore.Object, view.Restore.BackupVersion}, " ")
	for _, it := range view.Items {
		hay += "\n" + it.App + it.Reason + it.Ref
	}
	for _, s := range []string{res.Key, strings.TrimPrefix(res.Key, "cvrk_"), selfVariableSentinel, e.s3.SecretAccessKey} {
		if strings.Contains(hay, s) {
			t.Errorf("the restore's log or view holds %q", s)
		}
	}
}
