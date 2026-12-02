package ui

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Feature 063: the restore panel of Operator › Caravana backup, after `caravana admin restore`.

func restoreWho(id string) sentence { return sentence{mono(id)} }

func TestSelfRestorePanelWords(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	made := now.Add(-time.Hour)
	items := func(statuses ...string) []store.SelfRestoreItem {
		var out []store.SelfRestoreItem
		for i, st := range statuses {
			out = append(out, store.SelfRestoreItem{Seq: i + 1, Kind: store.RestoreItemRedeploy, App: string(rune('a' + i)), Status: st})
		}
		return out
	}
	base := store.SelfRestore{ID: strings.Repeat("a", 32), BackupCreatedAt: made, BackupVersion: "0.24.0"}

	if selfRestoreStateOf(now, service.SelfRestoreView{Restore: base, Shown: false}, restoreWho) != nil {
		t.Error("a restore past its 30 days is drawn")
	}

	running := base
	running.Status = store.SelfRestoreRunning
	p := selfRestoreStateOf(now, service.SelfRestoreView{Restore: running, Shown: true, Items: items(store.RestoreItemDone, store.RestoreItemRunning, store.RestoreItemWaiting)}, restoreWho)
	if p.Status.Word != "Restoring" || p.Status.Kind != "rolling" || !p.Poll || !strings.Contains(p.Progress.String(), "1 of 3 handled") || !strings.Contains(p.Intro.String(), "0.24.0") {
		t.Errorf("running = %+v", p)
	}
	var marks []string
	for _, it := range p.Items {
		marks = append(marks, it.Mark+":"+it.Text.String())
	}
	if got := strings.Join(marks, "|"); got != "healthy:a redeployed.|rolling:b redeploying|idle:c waiting" {
		t.Errorf("items = %s", got)
	}

	done := base
	done.Status, done.EndedAt = store.SelfRestoreDone, now
	skipped := items(store.RestoreItemDone, store.RestoreItemSkipped)
	skipped[1].Reason = "it was stopped when the backup was made. Start deploys its last version."
	p = selfRestoreStateOf(now, service.SelfRestoreView{Restore: done, Shown: true, Items: skipped}, restoreWho)
	if p.Status.Word != "Restored" || p.Status.Kind != "healthy" || p.Poll || p.Progress.String() != "Every app was handled: 1 redeployed, 1 skipped." ||
		p.Items[1].Text.String() != "b skipped: it was stopped when the backup was made. Start deploys its last version." {
		t.Errorf("done = %+v", p)
	}
	p = selfRestoreStateOf(now, service.SelfRestoreView{Restore: done, Shown: true, Items: items(store.RestoreItemFailed)}, restoreWho)
	if p.Status.Kind != "warning" || p.Status.Word != "Restored, with problems" {
		t.Errorf("with a failure = %+v", p.Status)
	}

	// The data step: candidates give the button; its items keep the page polling while they go.
	cand := []service.RestoreDataCandidate{{App: "shop", Service: "db", BackupID: "b1", BackupAt: made, Bytes: 2 << 20}}
	p = selfRestoreStateOf(now, service.SelfRestoreView{Restore: done, Shown: true, Data: cand}, restoreWho)
	if p.PostHref != "/ops/self-backup/restores/"+done.ID+"/data" || len(p.Data) != 1 || !strings.Contains(p.Data[0].Text.String(), "shop › db: the backup made") {
		t.Errorf("data = %+v", p)
	}
	data := []store.SelfRestoreItem{{Seq: 1, Kind: store.RestoreItemData, App: "shop", Service: "db", Status: store.RestoreItemRunning}}
	p = selfRestoreStateOf(now, service.SelfRestoreView{Restore: done, Shown: true, Items: data}, restoreWho)
	if !p.Poll || p.PostHref != "" || len(p.DataRows) != 1 || p.DataRows[0].Text.String() != "shop › db restoring" {
		t.Errorf("data running = %+v", p)
	}
}

func TestSelfRestorePanelOnThePage(t *testing.T) {
	e := newSBEnv(t)
	ctx := context.Background()
	if body := e.page(t); strings.Contains(body, `id="restore"`) {
		t.Error("an installation that was never restored draws the panel")
	}

	id := strings.Repeat("a", 32)
	if _, err := e.Store.InsertSelfRestore(ctx, store.SelfRestore{ID: id, Status: store.SelfRestoreRunning, Object: "x",
		BackupCreatedAt: time.Now().Add(-time.Hour), BackupVersion: "0.24.0"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.AddSelfRestoreItems(ctx, id, []store.SelfRestoreItem{{Kind: store.RestoreItemRedeploy, App: "web", Status: store.RestoreItemRunning}}); err != nil {
		t.Fatal(err)
	}
	body := e.page(t)
	got := text(body)
	for _, want := range []string{"Restore", "Restoring", "This installation was restored from the backup made", "web redeploying", "Redeploying the apps one at a time"} {
		if !strings.Contains(got, want) {
			t.Errorf("the page lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(body, `hx-trigger="every 3s"`) {
		t.Error("the page doesn't poll while a restore runs")
	}
	// The part is a plain 200 while it goes, and 286 once it is done.
	if resp, _ := e.get(t, "/parts/ops/self-backup"); resp.StatusCode != http.StatusOK {
		t.Errorf("the part while restoring = %d", resp.StatusCode)
	}
	if err := e.Store.UpdateSelfRestoreItem(ctx, id, 1, store.RestoreItemDone, "dep", "", time.Time{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SetSelfRestoreStatus(ctx, id, store.SelfRestoreDone, time.Now()); err != nil {
		t.Fatal(err)
	}
	resp, part := e.get(t, "/parts/ops/self-backup")
	if resp.StatusCode != 286 || !strings.Contains(text(part), "web redeployed.") {
		t.Errorf("the part when done = %d\n%s", resp.StatusCode, text(part))
	}
	if got := text(e.page(t)); !strings.Contains(got, "Restored") || !strings.Contains(got, "No service has a backup to restore, so there is no data to bring back.") {
		t.Errorf("the finished panel:\n%s", got)
	}

	// The data button's post: nothing to restore is a 409 with the reason; another restore's ID is a 404.
	resp, body = e.postForm(t, "/ops/self-backup/restores/"+id+"/data", url.Values{})
	if resp.StatusCode != http.StatusConflict || !strings.Contains(text(body), "no service has a backup to restore") {
		t.Errorf("the data step with nothing = %d\n%s", resp.StatusCode, text(body))
	}
	resp, _ = e.postForm(t, "/ops/self-backup/restores/"+strings.Repeat("b", 32)+"/data", url.Values{})
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("another restore = %d", resp.StatusCode)
	}
}

// Each item reads "<app> <verb>" with its reason after one colon, as a way out; the app's name is a link.
func TestSelfRestoreItemWords(t *testing.T) {
	who := sentence{mono("hollo")}
	who[0].Href = "/apps/hollo"
	for _, tc := range []struct {
		it   store.SelfRestoreItem
		want string
	}{
		{store.SelfRestoreItem{Kind: store.RestoreItemRedeploy, Status: store.RestoreItemDone}, "hollo redeployed."},
		{store.SelfRestoreItem{Kind: store.RestoreItemRedeploy, Status: store.RestoreItemRunning}, "hollo redeploying"},
		{store.SelfRestoreItem{Kind: store.RestoreItemRedeploy, Status: store.RestoreItemFailed, Reason: "the image ghcr.io/acme/hollo:0.6 isn't in the registry any more."},
			"hollo failed: the image ghcr.io/acme/hollo:0.6 isn't in the registry any more."},
		{store.SelfRestoreItem{Kind: store.RestoreItemRedeploy, Status: store.RestoreItemFailed, Reason: "the deployment failed: no copy became healthy"},
			"hollo failed: the deployment failed: no copy became healthy."}, // a failure's own words get a full stop
		{store.SelfRestoreItem{Kind: store.RestoreItemRedeploy, Status: store.RestoreItemSkipped, Reason: "it was stopped when the backup was made. Start deploys its last version."},
			"hollo skipped: it was stopped when the backup was made. Start deploys its last version."},
		{store.SelfRestoreItem{Kind: store.RestoreItemData, Service: "db", Status: store.RestoreItemDone}, "hollo › db restored."},
	} {
		got := restoreItemWords(tc.it, who)
		if got.String() != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.it.Kind, tc.it.Status, got.String(), tc.want)
		}
		if got[0].Href != "/apps/hollo" {
			t.Errorf("%q: the app's name isn't a link", tc.want)
		}
	}
}

// The restore panel's rows take its whole width, its wrapper adds no gap when empty, and the data part says only
// one sentence when there is nothing to restore.
func TestSelfRestorePanelLayoutAndEmptyData(t *testing.T) {
	e := newSBEnv(t)
	ctx := context.Background()
	if body := e.page(t); !strings.Contains(body, `<div id="sb-restore" class="cv-sbwrap"></div>`) {
		t.Error("the restore wrapper isn't empty (or isn't the one the stylesheet makes display: contents) without a restore")
	}
	id := strings.Repeat("a", 32)
	if _, err := e.Store.InsertSelfRestore(ctx, store.SelfRestore{ID: id, Status: store.SelfRestoreRunning, Object: "x", BackupCreatedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.AddSelfRestoreItems(ctx, id, []store.SelfRestoreItem{{Kind: store.RestoreItemRedeploy, App: "web", Status: store.RestoreItemDone}}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.SetSelfRestoreStatus(ctx, id, store.SelfRestoreDone, time.Now()); err != nil {
		t.Fatal(err)
	}
	body := e.page(t)
	if strings.Contains(body, "cv-sbrow") && strings.Contains(strings.SplitN(body, `id="sb-state-title"`, 2)[0], "cv-sbrow") {
		t.Error("the restore panel's rows use the four-column grid of the past backups")
	}
	if !strings.Contains(body, `cv-uppastrow cv-sbitem`) {
		t.Error("the restore panel's rows lack the full-width class")
	}
	got := text(body)
	if !strings.Contains(got, "No service has a backup to restore, so there is no data to bring back.") || strings.Contains(got, "Volumes come up empty") || strings.Contains(body, "Restore every service") {
		t.Errorf("with nothing to restore the panel says:\n%s", got)
	}
}
