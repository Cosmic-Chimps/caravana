package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// The restore of Caravana's own backup (feature 063): what happened after `caravana admin restore`, and the data
// step. Owners and admins; a deploy token is refused by the scope middleware's default deny; every answer is
// Cache-Control: no-store. Names, states and one sentence: never a value of a secret.

// The codes of the restore calls.
const (
	codeSelfRestoreNotFound    = "self_restore_not_found"
	codeSelfRestoreDataRunning = "self_restore_data_running"
	codeNoRestorableData       = "no_restorable_data"
)

// selfRestoreError maps the restore refusals to their codes; mapError calls it.
func selfRestoreError(err error) *Error {
	switch {
	case errors.Is(err, service.ErrSelfRestoreNotFound):
		return &Error{Status: http.StatusNotFound, Code: codeSelfRestoreNotFound, Field: "id", Message: err.Error()}
	case errors.Is(err, service.ErrSelfRestoreDataRunning):
		return &Error{Status: http.StatusConflict, Code: codeSelfRestoreDataRunning, Message: err.Error()}
	case errors.Is(err, service.ErrNoRestorableData):
		return &Error{Status: http.StatusConflict, Code: codeNoRestorableData, Message: err.Error()}
	}
	return nil
}

// selfRestoreItemJSON is schema SelfRestoreItem.
type selfRestoreItemJSON struct {
	Seq       int        `json:"seq"`
	Kind      string     `json:"kind"`
	App       string     `json:"app"`
	Service   string     `json:"service"`
	Status    string     `json:"status"`
	Ref       string     `json:"ref"`
	Reason    string     `json:"reason"`
	StartedAt *time.Time `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt"`
}

type selfRestoreDataJSON struct {
	App      string    `json:"app"`
	Service  string    `json:"service"`
	Engine   string    `json:"engine"`
	BackupID string    `json:"backupId"`
	BackupAt time.Time `json:"backupAt"`
	Bytes    int64     `json:"bytes"`
}

// selfRestoreJSON is schema SelfRestore.
type selfRestoreJSON struct {
	ID              string                `json:"id"`
	Status          string                `json:"status"`
	Object          string                `json:"object"`
	BackupCreatedAt time.Time             `json:"backupCreatedAt"`
	BackupVersion   string                `json:"backupVersion"`
	RestoredAt      time.Time             `json:"restoredAt"`
	EndedAt         *time.Time            `json:"endedAt"`
	Items           []selfRestoreItemJSON `json:"items"`
	Data            []selfRestoreDataJSON `json:"data"`
}

func toSelfRestoreJSON(v service.SelfRestoreView) selfRestoreJSON {
	r := v.Restore
	out := selfRestoreJSON{ID: r.ID, Status: r.Status, Object: r.Object, BackupCreatedAt: r.BackupCreatedAt.UTC(), BackupVersion: r.BackupVersion,
		RestoredAt: r.RestoredAt.UTC(), EndedAt: timePtr(r.EndedAt),
		Items: make([]selfRestoreItemJSON, 0, len(v.Items)), Data: make([]selfRestoreDataJSON, 0, len(v.Data))}
	for _, it := range v.Items {
		out.Items = append(out.Items, toSelfRestoreItemJSON(it))
	}
	for _, d := range v.Data {
		out.Data = append(out.Data, selfRestoreDataJSON{App: d.App, Service: d.Service, Engine: d.Engine, BackupID: d.BackupID, BackupAt: d.BackupAt.UTC(), Bytes: d.Bytes})
	}
	return out
}

func toSelfRestoreItemJSON(it store.SelfRestoreItem) selfRestoreItemJSON {
	return selfRestoreItemJSON{Seq: it.Seq, Kind: it.Kind, App: it.App, Service: it.Service, Status: it.Status, Ref: it.Ref, Reason: it.Reason,
		StartedAt: timePtr(it.StartedAt), EndedAt: timePtr(it.EndedAt)}
}

// getSelfRestore answers GET /v1/self-restores/latest.
func (s *server) getSelfRestore(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	v, err := s.svc.SelfRestoreLatest(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toSelfRestoreJSON(v))
	return nil
}

// restoreSelfRestoreData answers POST /v1/self-restores/{id}/data with 202 and the restore, its data items waiting.
func (s *server) restoreSelfRestoreData(w http.ResponseWriter, r *http.Request) error {
	noStore(w)
	v, err := s.svc.RestoreSelfRestoreData(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, toSelfRestoreJSON(v))
	return nil
}
