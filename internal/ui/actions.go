package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// App actions in the console (feature 020.5): Restart, Stop and Start in the
// app's header, "Run a command" on the Running tab, and the list of recent
// actions. The service decides everything; these pages say it in words.
//
// A command's output is shown on the one answer to the form that ran it, and
// nowhere else: not in a redirect, a notice, a live event, a log line or a
// page that is fetched later. The answer is sent no-store.

// ---- Reading a command line ---------------------------------------------------------

// splitCommand turns the line typed in the form into the program and its
// arguments, the way a shell reads words, and no further: words are separated
// by spaces; 'single quotes' keep everything inside literally; "double quotes"
// keep everything but \" and \\, which are the quote and the backslash; outside
// quotes a backslash makes the next character an ordinary one; quoted and
// unquoted pieces next to each other are one word, and "" is an empty word.
// Pipes, redirects, variables and globs are not understood: the command runs
// without a shell, so they reach the program as plain text (use sh -c '...').
// The error says what is wrong in lower case and without a full stop; the page
// capitalizes it.
func splitCommand(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false // a word has started, even an empty one ("")
	flush := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}

	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		switch r := rs[i]; r {
		case ' ', '\t', '\r', '\n':
			flush()
		case '\\':
			if i+1 == len(rs) {
				return nil, errors.New("the line ends with a backslash: add the character it escapes, or remove it")
			}
			i++
			word.WriteRune(rs[i])
			inWord = true
		case '\'':
			end := indexRune(rs, i+1, '\'')
			if end < 0 {
				return nil, errors.New("a ' quote isn't closed: add the closing '")
			}
			word.WriteString(string(rs[i+1 : end]))
			inWord, i = true, end
		case '"':
			inWord = true
			closed := false
			for i++; i < len(rs); i++ {
				c := rs[i]
				if c == '"' {
					closed = true
					break
				}
				if c == '\\' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\') {
					i++
					c = rs[i]
				}
				word.WriteRune(c)
			}
			if !closed {
				return nil, errors.New(`a " quote isn't closed: add the closing "`)
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	flush()
	if len(words) == 0 {
		return nil, errors.New("type a command: the program, then its arguments")
	}
	return words, nil
}

// capitalize upper-cases the first letter of s.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// indexRune is the index of the first r in rs at or after from, or -1.
func indexRune(rs []rune, from int, r rune) int {
	for i := from; i < len(rs); i++ {
		if rs[i] == r {
			return i
		}
	}
	return -1
}

// ---- What the pages draw -------------------------------------------------------------

// headerActions are the buttons of the app header: Restart and Stop for a
// running app, Start for a stopped one. An app with nothing deployed has none.
type headerActions struct {
	Stopped  bool
	Restart  string // where Restart posts
	StopHref string // the confirmation page
	Start    string // where Start posts
	// CanStop says the person may stop the app (maintain); Restart and Start need deploy, which is
	// why the header has no buttons at all for a person below it (feature 053).
	CanStop bool
}

// actionsOf says what the header offers an app, nil when nothing is deployed.
func actionsOf(sum service.AppSummary) *headerActions {
	if !sum.App.Defined() || sum.LastDeployment == nil {
		return nil
	}
	base := "/apps/" + url.PathEscape(sum.App.ID)
	if sum.StoppedAt != nil {
		return &headerActions{Stopped: true, Start: base + "/start"}
	}
	return &headerActions{Restart: base + "/restart", StopHref: base + "/stop"}
}

// runForm is one copy's "Run a command" form. Value and Error are what was
// typed and what is wrong with it when a post was refused.
type runForm struct {
	Action  string
	ID      string // the input's element ID
	CopyID  string
	Short   string
	Service string
	Value   string
	Error   sentence
	// Terminal is the link to the copy's terminal page; "" for a copy Nomad is stopping.
	Terminal string
	// Files is the link to the copy's files page; "" for a copy Nomad is stopping.
	Files string
}

// runResult is the answer to one command: what it printed and how it ended.
// It is drawn on that answer only.
type runResult struct {
	Command   string
	Short     string
	CopyID    string
	Service   string
	Outcome   sentence // "Exit code 0."; "It didn't finish in time and was stopped."
	Kind      string   // healthy for exit 0, warning for another exit code, failed for the rest
	Stdout    string
	Stderr    string
	StdoutCut bool
	StderrCut bool
	// Started is false when the program couldn't be started: Stderr then holds
	// Nomad's reason, and Stdout is empty.
	Started bool
	// Unknown says the result couldn't be confirmed (Nomad answered before the command
	// started and nothing says it ran); there is no exit code.
	Unknown bool
	// NoOutput says there is no output to show and nothing to say about it being shown once: it
	// was lost (Nomad answered early; the exit code was read afterwards) or never captured
	// (Unknown). The Output and Errors blocks and the "shown once" footer are left out.
	NoOutput bool
}

// runSection is the Running tab's "Run a command" part: a form per live copy,
// and, on the answer to a post, its result or why it was refused. It sits
// outside the live regions, so a refresh never replaces what is being typed or
// the result being read.
type runSection struct {
	Forms   []runForm
	Result  *runResult
	Refusal sentence
}

// Show says whether there is anything to draw.
func (r *runSection) Show() bool {
	return r != nil && (len(r.Forms) > 0 || r.Result != nil || len(r.Refusal) > 0)
}

// actionRow is one entry of the recent actions: what was done, how it ended,
// and who asked. It never has a command's output or arguments.
type actionRow struct {
	Label   string // "Restart", "Stop", "Start", "Run"
	Program string // a run's first word; "" for the others
	Copy    string // a run's copy, short
	CopyID  string
	Status  statusView
	// Duration is how long a terminal session lasted ("4 min"); "" for the other actions.
	Duration string
	Error    string // why it failed, in Caravana's words
	// ErrorProse and ReasonProse draw Error and the note of a success in sans: a whole sentence of
	// Caravana's (a result that couldn't be confirmed), not a short reason, so it must not read as
	// output (DESIGN.md, Mono-Is-Real).
	ErrorProse  bool
	ReasonProse bool
	Trigger     string // "from the console", "through the API"
	When        when
	// A scale step (feature 043) names its service and the counts it went between, "1 → 2", and
	// says why under the row.
	Service, Counts, Reason string
}

// actionsRegion is what the "actions" region draws: the newest actions, or
// Gone when the app was deleted.
type actionsRegion struct {
	Rows        []actionRow
	RefreshHref string
	Gone        sentence
}

// recentActions is how many actions the Running tab lists.
const recentActions = 10

// loadActions reads the app's newest actions. An unknown app is Gone.
func (s *server) loadActions(r *http.Request, id string) (actionsRegion, error) {
	region := actionsRegion{RefreshHref: "/parts/apps/" + id + "/actions"}
	recs, err := s.svc.ListActions(r.Context(), id, recentActions)
	if errors.Is(err, store.ErrNotFound) {
		region.Gone = sentence{mono(id), plain(" was deleted.")}
		return region, nil
	}
	if err != nil {
		return actionsRegion{}, err
	}
	now := s.now()
	for _, a := range recs {
		region.Rows = append(region.Rows, actionRowOf(now, a, viewerEmail(r.Context())))
	}
	return region, nil
}

// actionRowOf turns a record into a row.
func actionRowOf(now time.Time, a store.ActionRecord, viewer ...string) actionRow {
	row := actionRow{Program: a.Program, CopyID: a.CopyID, Copy: shortID(a.CopyID), Error: a.Error,
		Trigger: actionTrigger(a, viewer), When: whenOf(now, &a.StartedAt, "")}
	switch a.Action {
	case store.ActionStop:
		row.Label = "Stop"
	case store.ActionStart:
		row.Label = "Start"
	case store.ActionRestart:
		row.Label = "Restart"
	case store.ActionRun:
		row.Label = "Run"
	case store.ActionScale:
		row.Label, row.Service, row.Reason = "Scaled", a.Service, a.Reason
		if a.FromCount != nil && a.ToCount != nil {
			row.Counts = fmt.Sprintf("%d → %d", *a.FromCount, *a.ToCount)
		}
		if a.Status == store.ActionFailed {
			row.Label, row.Reason = "Couldn't scale", ""
		}
	case store.ActionTerminal:
		row.Label = "Terminal"
		if a.FinishedAt != nil {
			row.Duration = durationText(a.FinishedAt.Sub(a.StartedAt))
		}
	default:
		row.Label = a.Action
	}
	switch {
	case a.Status == store.ActionRunning:
		row.Status = statusView{"rolling", "running"}
	case service.ActionNeverRan(a):
		// A command Nomad never delivered, which Caravana proved never ran: stored failed (the API's
		// status), and the row says "not started" with the cause in words, never "unknown", "stopped"
		// or an exit chip. It can be run again.
		row.Status = statusView{"failed", "not started"}
		row.Error, row.ErrorProse = upperFirst(strings.TrimSuffix(strings.TrimPrefix(a.Error, service.NeverRanWords), "."))+".", true
	case service.ActionResultUnknown(a):
		// A command whose result couldn't be confirmed is stored failed (the API's status), and the
		// row says what Caravana knows: not that it failed, but that it can't tell.
		row.Status = statusView{"warning", "unknown"}
		row.Error, row.ErrorProse = upperFirst(strings.TrimSuffix(a.Error, "."))+".", true
	case service.ActionUnconfirmedNoShell(a):
		// A success with a note: the image has no shell, so nothing confirmed the exit 0.
		row.Status = statusView{"healthy", "exit 0"}
		row.Reason, row.ReasonProse = upperFirst(strings.TrimSuffix(a.Note, "."))+".", true
	case service.ActionMayStillRun(a):
		// Ended at its limit or early and Caravana couldn't prove it stopped: failed, said in words.
		row.Status = statusView{"failed", "failed"}
		row.Error, row.ErrorProse = upperFirst(strings.TrimSuffix(a.Error, "."))+".", true
	case service.ActionStoppedEarly(a):
		// Ended before its limit (a Stop, the app's stop, a schedule's removal, Caravana stopping, a closed
		// request) and proven stopped: stored failed (the API's status), drawn as what happened, with the cause.
		row.Status = statusView{"idle", "stopped"}
		row.Error, row.ErrorProse = upperFirst(strings.TrimSuffix(a.Error, "."))+".", true
	case a.Status == store.ActionFailed:
		row.Status = statusView{"failed", "failed"}
	case a.ExitCode != nil && *a.ExitCode != 0:
		row.Status = statusView{"warning", fmt.Sprintf("exit %d", *a.ExitCode)}
	case a.ExitCode != nil:
		row.Status = statusView{"healthy", "exit 0"}
	case a.Action == store.ActionTerminal:
		// A session closed by the browser, the idle timer or the time limit has no exit code; the
		// detail line says which.
		row.Status = statusView{"healthy", "ended"}
	default:
		row.Status = statusView{"healthy", "done"}
	}
	return row
}

// partActions answers GET /parts/apps/{id}/actions: the region alone.
func (s *server) partActions(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	region, err := s.loadActions(r, id)
	if err != nil {
		s.log.Error("list actions", "app", id, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	s.renderPart(w, "app", "actions-region", region)
}

// ---- Stop, Start, Restart --------------------------------------------------------------

// didNotice is the sentence after an action succeeded, for ?did=. It says
// something only while it is still true, so a reload later says nothing.
func didNotice(did string, sum service.AppSummary) sentence {
	switch did {
	case "restart":
		return sentence{plain("Restarting: its copies restart one at a time, so the app keeps answering. Recent actions shows how it goes.")}
	case "stop":
		if sum.StoppedAt != nil {
			return sentence{plain("Stopped. Nothing was deleted: Start runs it again exactly as it was.")}
		}
	case "start":
		if sum.StoppedAt == nil {
			return sentence{plain("Started. It runs the same images and settings as before it stopped.")}
		}
	}
	return nil
}

// actionRefusal says in words why an action was refused, with the status the
// API gives it. ok is false for errors the pages have no words for.
func actionRefusal(err error, verb string) (status int, text sentence, ok bool) {
	switch {
	case errors.Is(err, service.ErrAppStopped):
		if verb == "stop" {
			return http.StatusConflict, sentence{plain("The app is stopped already.")}, true
		}
		return http.StatusConflict, sentence{plain(appStoppedText)}, true
	case errors.Is(err, service.ErrAppNotStopped):
		return http.StatusConflict, sentence{plain("The app isn't stopped, so there is nothing to start.")}, true
	case errors.Is(err, service.ErrAppBusy):
		return http.StatusConflict, sentence{plain("A deploy, a volume backup or another action of this app is running. Wait for it to finish, then try again.")}, true
	case errors.Is(err, service.ErrAppNotDefined), errors.Is(err, service.ErrNoLiveDeployment):
		return http.StatusConflict, sentence{plain("Nothing is deployed yet, so there is nothing to " + verb + ". Deploy the app first.")}, true
	case errors.Is(err, service.ErrNoRunningCopy):
		return http.StatusConflict, sentence{plain("No copy of the app is running, so there is nothing to restart. Deploy it, or start it if it is stopped.")}, true
	case verb == "restart" && (errors.Is(err, deploy.ErrNomadUnavailable) || errors.Is(err, deploy.ErrNomadRejected)):
		// Restart asks Nomad only for the copies, before anything is recorded: nothing changed.
		const notRestarted = ", so the app wasn't restarted. Try again in a moment."
		return http.StatusBadGateway, sentence{plain(nomadRefusal(err, notRestarted, "Nomad couldn't be reached"+notRestarted, "the app wasn't restarted"))}, true
	case service.NomadTimedOut(err.Error()):
		return http.StatusBadGateway, sentence{plain(service.NomadTimedOutWords + ", so the app may not have changed. The attempt is in Recent actions.")}, true
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		return http.StatusBadGateway, sentence{plain("Nomad couldn't be reached or refused it, so the app may not have changed. The attempt is in Recent actions.")}, true
	}
	return 0, nil, false
}

// nomadFailure is the sentence for an action a call to Nomad didn't let happen: NomadTimedOutWords and then
// stalled when Caravana's time limit cut the call short (75bk), otherwise unreachable.
func nomadFailure(err error, stalled, unreachable string) string {
	if service.NomadTimedOut(err.Error()) {
		return service.NomadTimedOutWords + stalled
	}
	return unreachable
}

// nomadRefusal is nomadFailure for an action that has words of its own for a Nomad that answered with an
// error: "Nomad answered with an error, so ", answered and the cause. unreachable is for a Nomad that wasn't
// reached, a cancelled call included.
func nomadRefusal(err error, stalled, unreachable, answered string) string {
	words := err.Error()
	if service.NomadTimedOut(words) || service.NomadNotReached(words) {
		return nomadFailure(err, stalled, unreachable)
	}
	return "Nomad answered with an error, so " + answered + ": " + service.NomadCause(words)
}

// sentRefusal is nomadRefusal for an action whose write may have reached Nomad: a connection that broke after
// the call left takes the stalled words too, since only a failed dial proves Nomad didn't get it.
func sentRefusal(err error, stalled, unreachable, answered string) string {
	if errors.Is(err, deploy.ErrMayHaveLanded) {
		return service.NomadTimedOutWords + stalled
	}
	return nomadRefusal(err, stalled, unreachable, answered)
}

// nameSlot stands for a name in the words of a sentence until withName puts the name there, in mono. No
// error's text holds it.
const nameSlot = "\x00"

// withName is words as a sentence with the names, in mono, where the nameSlots are, in order.
func withName(words string, names ...string) sentence {
	pieces := strings.Split(words, nameSlot)
	out := sentence{plain(pieces[0])}
	for i, piece := range pieces[1:] {
		out = append(out, mono(names[i]), plain(piece))
	}
	return out
}

// fromNomad says err is Nomad's: it didn't answer, wasn't reached or answered with an error.
func fromNomad(err error) bool {
	return errors.Is(err, deploy.ErrNomadUnavailable) || errors.Is(err, deploy.ErrNomadRejected)
}

// appStoppedText is the refusal of anything that would deploy a stopped app.
const appStoppedText = "The app is stopped: start it first."

// stopView is the Stop confirmation page.
type stopView struct {
	AppID, Name string
	Headline    sentence
	Copies      string // "2 copies"
	Backups     bool   // a service has a backup policy
	Action      string
	Back        string
	// Refusal replaces the button: why it can't be stopped. Start is set when
	// the reason is that the app is stopped already.
	Refusal sentence
	Start   string
}

// stopPage is the whole Stop page.
type stopPage struct {
	pageData
	stopView
}

// showStop answers GET /apps/{id}/stop: what stopping the app does, and the
// button that does it.
func (s *server) showStop(w http.ResponseWriter, r *http.Request, session string) {
	id := r.PathValue("id")
	sum, err := s.svc.AppSummary(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	if err != nil {
		s.serverError(w, r, "read app", err)
		return
	}
	name := cmpName(sum)
	v := stopView{AppID: id, Name: name, Action: "/apps/" + url.PathEscape(id) + "/stop",
		Back: "/apps/" + url.PathEscape(id), Copies: copyCount(sum.Status.WantedCopies)}
	v.Headline = sentence{plain("Stop "), mono(name), plain("?")}
	for _, svc := range sum.App.Services {
		v.Backups = v.Backups || svc.Backup != nil
	}
	status := http.StatusOK
	switch {
	case sum.StoppedAt != nil:
		status = http.StatusConflict
		v.Refusal = sentence{plain("This app is stopped already.")}
		v.Start = "/apps/" + url.PathEscape(id) + "/start"
	case actionsOf(sum) == nil:
		status = http.StatusConflict
		v.Refusal = sentence{plain("Nothing is deployed yet, so there is nothing to stop.")}
	}
	head, err := s.appShell(r, id, "Stop the app", crumb{Label: name, Href: v.Back}, crumb{Label: "Stop"})
	if err != nil {
		s.serverError(w, r, "read admin", err)
		return
	}
	s.render(w, status, "stop", stopPage{pageData: head, stopView: v})
}

// stopApp answers POST /apps/{id}/stop: the app stops, and the browser goes
// back to its page, which says so.
func (s *server) stopApp(w http.ResponseWriter, r *http.Request, session string) {
	s.doAction(w, r, "stop", func(id string) error {
		_, err := s.svc.StopApp(r.Context(), id, app.TriggerConsole)
		return err
	})
}

// startApp answers POST /apps/{id}/start.
func (s *server) startApp(w http.ResponseWriter, r *http.Request, session string) {
	s.doAction(w, r, "start", func(id string) error {
		_, err := s.svc.StartApp(r.Context(), id, app.TriggerConsole)
		return err
	})
}

// restartApp answers POST /apps/{id}/restart: the restart goes on in the
// background; the browser goes back to the app's page.
func (s *server) restartApp(w http.ResponseWriter, r *http.Request, session string) {
	s.doAction(w, r, "restart", func(id string) error {
		_, err := s.svc.RestartApp(r.Context(), id, app.TriggerConsole)
		return err
	})
}

// doAction runs one of the three actions and answers: 303 to the app's page
// with ?did= on success; on a refusal, the Running tab again (never a
// redirect) with the reason and the status the API gives it.
func (s *server) doAction(w http.ResponseWriter, r *http.Request, verb string, do func(id string) error) {
	id := r.PathValue("id")
	err := do(id)
	if err == nil {
		http.Redirect(w, r, "/apps/"+url.PathEscape(id)+"?did="+verb, http.StatusSeeOther)
		return
	}
	if errors.Is(err, store.ErrNotFound) {
		s.appNotFound(w, r, id)
		return
	}
	status, text, ok := actionRefusal(err, verb)
	if !ok {
		s.serverError(w, r, verb+" the app", err)
		return
	}
	if status == http.StatusBadGateway {
		s.log.Warn("can't "+verb+" the app", "app", id, "error", err)
	}
	s.runningPage(w, r, status, id, runningExtras{Refusal: text})
}

// ---- Run a command -------------------------------------------------------------------

// runCommand answers POST /apps/{id}/copies/{copyId}/run: it runs the typed
// line in that copy and answers 200 with the Running tab and, above the copies,
// the result. That answer is the only place the output ever shows: it is sent
// no-store, nothing here logs or keeps it, and a later page has none of it. A
// refusal draws the tab again with the reason by the copy's form.
func (s *server) runCommand(w http.ResponseWriter, r *http.Request, session string) {
	w.Header().Set("Cache-Control", "no-store")
	id, copyID := r.PathValue("id"), r.PathValue("copyId")
	if !s.readForm(w, r) {
		return
	}
	line := r.PostForm.Get("command")
	typed := &typedCommand{CopyID: copyID, Line: line}

	words, err := splitCommand(line)
	if err != nil {
		typed.Error = sentence{plain(capitalize(err.Error()) + ".")}
		s.runningPage(w, r, http.StatusUnprocessableEntity, id, runningExtras{Typed: typed})
		return
	}
	// The answer can take the command's limit plus the stop of a command past it, longer than the
	// server's own write timeout, which would drop it.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.svc.CommandAnswerWithin()))
	res, err := s.svc.RunCommand(r.Context(), id, copyID, words, app.TriggerConsole)
	if err == nil {
		s.runningPage(w, r, http.StatusOK, id, runningExtras{Result: resultOf(line, copyID, res, s.copyService(r, id, copyID))})
		return
	}

	var fe *app.FieldError
	switch {
	case errors.Is(err, store.ErrNotFound):
		if _, getErr := s.svc.GetApp(r.Context(), id); errors.Is(getErr, store.ErrNotFound) {
			s.appNotFound(w, r, id)
			return
		}
		s.runningPage(w, r, http.StatusNotFound, id, runningExtras{
			Refusal: sentence{plain("That copy isn't part of the app any more. The copies below are the ones it has now.")}})
	case errors.As(err, &fe):
		typed.Error = sentence{plain("Can't run that: " + fe.Message + ".")}
		s.runningPage(w, r, http.StatusUnprocessableEntity, id, runningExtras{Typed: typed})
	case errors.Is(err, service.ErrCopyNotRunning):
		s.runningPage(w, r, http.StatusConflict, id, runningExtras{
			Refusal: sentence{plain("That copy isn't running any more, so nothing was run. The copies below are the ones it has now.")}})
	case errors.Is(err, service.ErrStopping):
		// The same words and Retry-After as the API's 503. A command that was refused keeps its typed line and
		// says when to try again; one that was running did run, so nothing invites running it again. Caravana
		// stopping cancels every request's context before its handler answers (cmd/caravana's endStreams), so the
		// page is read on a context of its own, or the store's reads would fail and the answer be a 500.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		extras := runningExtras{Refusal: sentence{plain(service.StoppingWords(err))}}
		if ra := service.StoppingRetryAfter(err); ra > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(ra.Seconds())))
			extras.Typed = typed
		}
		s.runningPage(w, r, http.StatusServiceUnavailable, id, extras)
	case errors.Is(err, deploy.ErrNomadUnavailable), errors.Is(err, deploy.ErrNomadRejected):
		s.log.Warn("can't run a command", "app", id, "copy", copyID, "error", err)
		words := sentence{plain("Nomad couldn't be reached or refused the command.")}
		switch {
		case errors.Is(err, service.ErrNothingRan) && service.NomadTimedOut(err.Error()):
			// The page can't list the copies either, so it has no form to keep the typed line in: the sentence does.
			words = sentence{plain(service.NomadTimedOutWords + ", so "), mono(line), plain(" wasn't run. Try again in a moment.")}
		case strings.Contains(err.Error(), "alloc-exec"):
			words = sentence{plain("Nomad refused the command: Caravana's token can't run commands yet. Run the installer again on the host to update its policy.")}
		}
		s.runningPage(w, r, http.StatusBadGateway, id, runningExtras{Refusal: words, Typed: typed})
	default:
		s.serverError(w, r, "run a command", err)
	}
}

// typedCommand is a refused post's line, drawn back in the copy's form.
type typedCommand struct {
	CopyID string
	Line   string
	Error  sentence
}

// copyService is the service of an app's copy, "" when it can't be found. It
// only labels the result, so a failure to read it says nothing.
func (s *server) copyService(r *http.Request, appID, copyID string) string {
	copies, err := s.svc.Copies(r.Context(), appID)
	if err != nil {
		return ""
	}
	for _, c := range copies {
		if c.ID == copyID {
			return c.Service
		}
	}
	return ""
}

// resultOf turns what the service answered into what the page draws.
func resultOf(line, copyID string, res service.CommandResult, svcName string) *runResult {
	out := &runResult{Command: line, CopyID: copyID, Short: shortID(copyID), Service: svcName,
		Stdout: res.Stdout, Stderr: res.Stderr, StdoutCut: res.StdoutTruncated, StderrCut: res.StderrTruncated,
		Started: !res.FailedToStart}
	switch {
	case res.NeverRan:
		// Nomad never delivered the command and Caravana stopped what waited for it and found nothing of
		// it left, at the limit or before it: a failure that is known, so no "unknown", no "didn't finish
		// in time" and no output to show. Started is false, so the pill says "not started".
		out.Kind, out.Started, out.NoOutput = "failed", false, true
		out.Outcome = sentence{plain("It never ran: " + service.NeverRanDelivery(res.Waited) +
			", and Caravana made sure it won't start later. You can run it again.")}
	case res.Unconfirmed == deploy.UnconfirmedNotStarted:
		out.Kind, out.Unknown, out.NoOutput = "warning", true, true
		out.Outcome = sentence{plain("Its result couldn't be confirmed: " + service.NotStartedWords(res.Waited) +
			". Check whether it ran before you run it again.")}
	case res.FailedToStart:
		out.Kind = "failed"
		out.Outcome = sentence{plain("It couldn't be started. This is what Nomad said:")}
	case res.TimedOut:
		// Still running at the limit. "Stopped" only when Caravana proved no process of it is left;
		// otherwise it may still be running and the cause is never named. A lost output (Nomad
		// answered before the command started) adds its own clause and leaves no blocks to draw.
		out.Kind, out.NoOutput = "failed", res.OutputLost
		switch {
		case res.Stopped && res.OutputLost:
			out.Outcome = sentence{plain("It didn't finish in time, so it was stopped. What it printed was lost: Nomad answered before the command started.")}
		case res.Stopped:
			out.Outcome = sentence{plain("It didn't finish in time, so it was stopped. What it printed until then is below.")}
		case res.OutputLost:
			out.Outcome = sentence{plain("It didn't finish in time and may still be running: Caravana couldn't confirm that it stopped. " +
				"What it printed was lost: Nomad answered before the command started. Check whether it ended before you run it again.")}
		default:
			out.Outcome = sentence{plain("It didn't finish in time and may still be running: Caravana couldn't confirm that it stopped. " +
				"Check whether it ended before you run it again. What it printed until then is below.")}
		}
	case res.ExitCode != nil:
		out.Kind = "warning"
		if *res.ExitCode == 0 {
			out.Kind = "healthy"
		}
		tail := "."
		switch {
		case res.OutputLost:
			out.NoOutput = true
			tail = ". What it printed was lost: Nomad answered before the command started."
		case res.Unconfirmed == deploy.UnconfirmedNoShell:
			// Exit 0 from an image with no shell, nothing printed: a success with a note.
			out.NoOutput = true
			tail = ". " + upperFirst(strings.TrimSuffix(service.NoShellNote, ".")) + "."
		}
		out.Outcome = sentence{plain("It finished with exit code "), mono(fmt.Sprint(*res.ExitCode)), plain(tail)}
	default:
		out.Kind = "failed"
		out.Outcome = sentence{plain("It ended without an exit code.")}
	}
	return out
}

// actionTrigger is who did an action, in the words the list shows: "by you" or "by ana@example.com"
// for a person at the console, "through the API by you" for one with a token; the words of the trigger
// for an action nobody asked for (a schedule, the autoscaler) or one from before people had names.
func actionTrigger(a store.ActionRecord, viewer []string) string {
	words := triggerWords(app.Trigger(a.Trigger))
	if a.Actor == "" {
		return words
	}
	who := a.Actor
	if len(viewer) > 0 {
		who = actorWords(a.Actor, viewer[0])
	}
	switch app.Trigger(a.Trigger) {
	case app.TriggerConsole:
		return "by " + who
	case app.TriggerManual:
		return words + " by " + who
	}
	return words
}
