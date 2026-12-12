package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// App actions (feature 020.5): run a command in a copy, stop, start and
// restart an app, and the record of them. Everything goes through the service.
//
// runCommand's answer holds the command's output, which is shown to the caller
// once. It is sent with Cache-Control: no-store, and nothing in this file logs,
// stores or repeats it; the request log has the method, path and status only.

// codes of the refusals only the actions make.
const (
	codeAppStopped     = "app_stopped"
	codeAppNotStopped  = "app_not_stopped"
	codeAppBusy        = "app_busy"
	codeCopyNotRunning = "copy_not_running"
	// codeStopping is a Run a command that met Caravana stopping: not run (and asked for again once Caravana is
	// back), or cut short (its action says how it ended).
	codeStopping = "stopping"
)

// actionError maps the action errors to their codes; mapError calls it.
func actionError(err error) *Error {
	switch {
	case errors.Is(err, service.ErrAppStopped):
		return &Error{Status: http.StatusConflict, Code: codeAppStopped, Message: err.Error()}
	case errors.Is(err, service.ErrAppNotStopped):
		return &Error{Status: http.StatusConflict, Code: codeAppNotStopped, Message: err.Error()}
	case errors.Is(err, service.ErrAppBusy):
		return &Error{Status: http.StatusConflict, Code: codeAppBusy, Message: err.Error()}
	case errors.Is(err, service.ErrCopyNotRunning):
		return &Error{Status: http.StatusConflict, Code: codeCopyNotRunning, Message: err.Error()}
	case errors.Is(err, service.ErrStopping):
		return &Error{Status: http.StatusServiceUnavailable, Code: codeStopping, Message: service.StoppingWords(err), RetryAfter: service.StoppingRetryAfter(err)}
	}
	return nil
}

// appActionJSON is one action (schema AppAction). It never has command output
// or arguments: a run has its program (the first word) and its exit code.
type appActionJSON struct {
	ID         string     `json:"id"`
	Action     string     `json:"action"`
	Trigger    string     `json:"trigger"`
	Status     string     `json:"status"`
	CopyID     string     `json:"copyId,omitempty"`
	Service    string     `json:"service,omitempty"`
	Program    string     `json:"program,omitempty"`
	ExitCode   *int       `json:"exitCode,omitempty"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Actor is the email of the person who asked (feature 053); absent for a schedule, the
	// autoscaler and an action from before people.
	Actor string `json:"actor,omitempty"`
	// A scale step (feature 043): the counts it went between and why. The job
	// versions that map it to a deployment are not part of the API.
	FromCount *int   `json:"fromCount,omitempty"`
	ToCount   *int   `json:"toCount,omitempty"`
	Reason    string `json:"reason,omitempty"`
	// Note is on a succeeded run whose result couldn't be fully confirmed (service.NoShellNote); absent otherwise.
	Note string `json:"note,omitempty"`
}

func toAppActionJSON(a store.ActionRecord) appActionJSON {
	return appActionJSON{ID: a.ID, Action: a.Action, Trigger: a.Trigger, Status: a.Status, CopyID: a.CopyID,
		Service: a.Service, Program: a.Program, ExitCode: a.ExitCode, Error: a.Error,
		StartedAt: a.StartedAt, FinishedAt: a.FinishedAt,
		Actor: a.Actor, FromCount: a.FromCount, ToCount: a.ToCount, Reason: a.Reason, Note: a.Note}
}

// commandResultJSON is what runCommand answers (schema CommandResult).
type commandResultJSON struct {
	ExitCode        *int   `json:"exitCode,omitempty"`
	Stdout          string `json:"stdout"`
	Stderr          string `json:"stderr"`
	StdoutTruncated bool   `json:"stdoutTruncated"`
	StderrTruncated bool   `json:"stderrTruncated"`
	TimedOut        bool   `json:"timedOut"`
	// Stopped is with TimedOut or NeverRan: Caravana stopped the command at its limit, or what waited for it, and found no process of it left.
	Stopped       bool `json:"stopped"`
	FailedToStart bool `json:"failedToStart"`
	// OutputLost and Unconfirmed say Nomad answered before the command started (service.CommandResult).
	OutputLost  bool   `json:"outputLost,omitempty"`
	Unconfirmed string `json:"unconfirmed,omitempty"`
	// NeverRan says Nomad never delivered the command and Caravana proved it never ran, with Stopped.
	NeverRan bool `json:"neverRan,omitempty"`
}

// runCommand answers POST /v1/apps/{id}/copies/{copyId}/run: one command, run
// in that copy as given (no shell reads its arguments), without a terminal or input. The answer is 200 with the
// output, the exit code, or that it timed out or didn't start; it is the only
// place the output is ever shown, and it is never cached.
func (s *server) runCommand(w http.ResponseWriter, r *http.Request) error {
	// Before anything else, so no answer of this operation can be stored.
	w.Header().Set("Cache-Control", "no-store")
	var in struct {
		Command []string `json:"command"`
	}
	if err := decodeJSON(r, &in); err != nil {
		return err
	}
	// The answer can take the command's limit plus the stop of a command past it, longer than the
	// server's own write timeout, which would drop it.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.svc.CommandAnswerWithin()))
	res, err := s.svc.RunCommand(r.Context(), r.PathValue("id"), r.PathValue("copyId"), in.Command, app.TriggerManual)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, commandResultJSON{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr,
		StdoutTruncated: res.StdoutTruncated, StderrTruncated: res.StderrTruncated,
		TimedOut: res.TimedOut, Stopped: res.Stopped, FailedToStart: res.FailedToStart,
		OutputLost: res.OutputLost, Unconfirmed: string(res.Unconfirmed), NeverRan: res.NeverRan})
	return nil
}

// stopApp answers POST /v1/apps/{id}/stop with the app and its status.
func (s *server) stopApp(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if _, err := s.svc.StopApp(r.Context(), id, app.TriggerManual); err != nil {
		return err
	}
	return s.writeAppSummary(w, r, id)
}

// startApp answers POST /v1/apps/{id}/start with the app and its status.
func (s *server) startApp(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	if _, err := s.svc.StartApp(r.Context(), id, app.TriggerManual); err != nil {
		return err
	}
	return s.writeAppSummary(w, r, id)
}

func (s *server) writeAppSummary(w http.ResponseWriter, r *http.Request, id string) error {
	sum, err := s.svc.AppSummary(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, toAppSummaryJSON(sum))
	return nil
}

// restartApp answers POST /v1/apps/{id}/restart: 202 with the action, running.
// The copies restart one at a time in the background; list the actions to
// follow it.
func (s *server) restartApp(w http.ResponseWriter, r *http.Request) error {
	act, err := s.svc.RestartApp(r.Context(), r.PathValue("id"), app.TriggerManual)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, toAppActionJSON(act))
	return nil
}

// actionsListed is how many actions listAppActions answers.
const actionsListed = 20

// listAppActions answers GET /v1/apps/{id}/actions: the newest 20, newest first.
func (s *server) listAppActions(w http.ResponseWriter, r *http.Request) error {
	acts, err := s.svc.ListActions(r.Context(), r.PathValue("id"), actionsListed)
	if err != nil {
		return err
	}
	out := make([]appActionJSON, 0, len(acts))
	for _, a := range acts {
		out = append(out, toAppActionJSON(a))
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}
