package ui

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The restore panel of Operator › Caravana backup (feature 063, plan D10 to D14): after `caravana admin
// restore`, how each app's redeploy went, and the one button of the data step. It is drawn while a restore is
// running and for 30 days after it ended, as its own live region of the page (#sb-restore, swapped beside the
// state by the same part), and holds names, states and one sentence: never a value of a secret.

// sbRestoreRow is one item of the restore: a mark, what it says, and the reason when it has one.
type sbRestoreRow struct {
	Mark string
	Text sentence
}

// sbDataRow is a service the data step would restore.
type sbDataRow struct {
	Text sentence
}

// sbRestore is the panel.
type sbRestore struct {
	Status   statusView
	Intro    sentence
	Progress sentence
	Items    []sbRestoreRow
	Data     []sbDataRow
	DataRows []sbRestoreRow // the data step's items, once it was asked for
	PostHref string         // the data step's post, "" when there is nothing to ask for
	Poll     bool           // something is still going: the page reads this part again
}

// appWords is an app's ID as the console names an app: its place label when the ID reads as one, the name
// linking to the app while the app exists.
type appWords func(id string) sentence

func (s *server) appWordsOf(r *http.Request) appWords {
	return func(id string) sentence {
		words := sentence{mono(id)}
		if place, err := app.PlaceOf(id); err == nil {
			words = s.appHeading(r.Context(), id, place)
		}
		if _, err := s.svc.GetApp(r.Context(), id); err == nil {
			words[len(words)-1].Href = "/apps/" + url.PathEscape(id) // the app's name is the last part
		}
		return words
	}
}

// restoreItemMark is the mark of an item's state.
func restoreItemMark(status string) string {
	switch status {
	case store.RestoreItemDone:
		return "healthy"
	case store.RestoreItemFailed:
		return "failed"
	case store.RestoreItemRunning:
		return "rolling"
	}
	return "idle"
}

// restoreItemWords says what happened to an app's redeploy or a service's data: the app, the verb, and for a
// failure or a skip its reason as the way out ("blog skipped: it was stopped when the backup was made. Start
// deploys its last version."). A done or running item has no reason and no full stop to end its words.
func restoreItemWords(it store.SelfRestoreItem, who sentence) sentence {
	data := it.Kind == store.RestoreItemData
	out := who
	if data {
		out = join(who, sentence{plain(" › "), mono(it.Service)})
	}
	switch it.Status {
	case store.RestoreItemDone:
		return join(out, plainS(" "+map[bool]string{false: "redeployed", true: "restored"}[data]+"."))
	case store.RestoreItemRunning:
		return join(out, plainS(" "+map[bool]string{false: "redeploying", true: "restoring"}[data]))
	case store.RestoreItemFailed, store.RestoreItemSkipped:
		verb := map[string]string{store.RestoreItemFailed: "failed", store.RestoreItemSkipped: "skipped"}[it.Status]
		if it.Reason == "" {
			return join(out, plainS(" "+verb+"."))
		}
		return join(out, plainS(" "+verb+": "+sentenceEnd(it.Reason)))
	}
	return join(out, plainS(" waiting"))
}

// selfRestoreStateOf builds the panel; nil when there is none to draw.
func selfRestoreStateOf(now time.Time, v service.SelfRestoreView, who appWords) *sbRestore {
	if !v.Shown {
		return nil
	}
	r := v.Restore
	p := &sbRestore{}
	created := clockPart(clockOf(now, r.BackupCreatedAt))
	p.Intro = sentence{plain("This installation was restored from the backup made "), created}
	if r.BackupVersion != "" {
		p.Intro = append(p.Intro, plain(" by Caravana "), mono(r.BackupVersion))
	}
	p.Intro = append(p.Intro, plain("."))

	var redeploys, data []store.SelfRestoreItem
	for _, it := range v.Items {
		if it.Kind == store.RestoreItemData {
			data = append(data, it)
		} else {
			redeploys = append(redeploys, it)
		}
	}
	counts := map[string]int{}
	for _, it := range redeploys {
		counts[it.Status]++
		p.Items = append(p.Items, sbRestoreRow{Mark: restoreItemMark(it.Status), Text: restoreItemWords(it, who(it.App))})
	}
	for _, it := range data {
		p.DataRows = append(p.DataRows, sbRestoreRow{Mark: restoreItemMark(it.Status), Text: restoreItemWords(it, who(it.App))})
	}

	problems := counts[store.RestoreItemFailed]
	switch {
	case r.Status != store.SelfRestoreDone:
		p.Status = statusView{Kind: "rolling", Word: "Restoring"}
		finished := counts[store.RestoreItemDone] + counts[store.RestoreItemFailed] + counts[store.RestoreItemSkipped]
		p.Progress = plainS(fmt.Sprintf("Redeploying the apps one at a time: %d of %d handled.", finished, len(redeploys)))
		p.Poll = true
	case problems > 0:
		p.Status = statusView{Kind: "warning", Word: "Restored, with problems"}
	default:
		p.Status = statusView{Kind: "healthy", Word: "Restored"}
	}
	if r.Status == store.SelfRestoreDone {
		var bits []string
		for _, w := range []struct{ status, word string }{{store.RestoreItemDone, "redeployed"}, {store.RestoreItemFailed, "failed"}, {store.RestoreItemSkipped, "skipped"}} {
			if n := counts[w.status]; n > 0 {
				bits = append(bits, fmt.Sprintf("%d %s", n, w.word))
			}
		}
		if len(bits) == 0 {
			p.Progress = plainS("There were no apps to redeploy.")
		} else {
			p.Progress = plainS("Every app was handled: " + strings.Join(bits, ", ") + ".")
		}
	}
	for _, it := range data {
		if it.Status == store.RestoreItemWaiting || it.Status == store.RestoreItemRunning {
			p.Poll = true
		}
	}
	for _, c := range v.Data {
		p.Data = append(p.Data, sbDataRow{Text: join(who(c.App), sentence{plain(" › "), mono(c.Service), plain(": the backup made "), clockPart(clockOf(now, c.BackupAt)), plain(", " + humanBytes(c.Bytes))})})
	}
	if len(p.Data) > 0 {
		p.PostHref = "/ops/self-backup/restores/" + r.ID + "/data"
	}
	return p
}

// loadSelfRestore reads the restore for the page; nil when this installation was never restored.
func (s *server) loadSelfRestore(r *http.Request) (*sbRestore, error) {
	v, err := s.svc.SelfRestoreLatest(r.Context())
	if errors.Is(err, service.ErrSelfRestoreNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return selfRestoreStateOf(s.now().UTC(), v, s.appWordsOf(r)), nil
}

// startRestoreData answers POST /ops/self-backup/restores/{id}/data (admins): 303 to the panel. A refusal draws
// the page again with its sentence (409, or 404 for a restore that isn't this installation's).
func (s *server) startRestoreData(w http.ResponseWriter, r *http.Request, session string) {
	_, err := s.svc.RestoreSelfRestoreData(r.Context(), r.PathValue("id"))
	switch {
	case err == nil:
		http.Redirect(w, r, "/ops/self-backup#restore", http.StatusSeeOther)
	case errors.Is(err, service.ErrSelfRestoreDataRunning), errors.Is(err, service.ErrNoRestorableData):
		s.drawSelfBackup(w, r, http.StatusConflict, plainS(err.Error()+"."), false)
	case errors.Is(err, service.ErrSelfRestoreNotFound):
		s.drawSelfBackup(w, r, http.StatusNotFound, plainS(err.Error()+"."), false)
	default:
		s.serverError(w, r, "restore the data of the services", err)
	}
}
