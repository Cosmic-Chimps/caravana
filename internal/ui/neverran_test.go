package ui

import (
	"bytes"
	"fmt"
	"html"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cosmic-chimps/caravana/internal/deploy/deploytest"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/service"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Task 4n6f (designer's rulings R74 to R79): a command Nomad never delivered, which Caravana stopped and proved never ran,
// is a known failure: the pill "not started", the cause, no output blocks, and "You can run it again."

const wantNeverRanMsg = "It never ran: Nomad didn't deliver it to its copy within 15 s, and Caravana made sure it won't start later. You can run it again."

// neverRanBad is what no never-ran state draws (R89).
var neverRanBad = []string{"unknown", "cv-pill-warning", "cv-mark-warning", "may still start", "may still be running", "stopped", "didn't finish",
	"couldn't be confirmed", "exit "}

// R74 to R76: the result's words, from NeverRan alone; the time waited is the only thing that changes.
func TestNeverRanResultWords(t *testing.T) {
	for _, tc := range []struct {
		name string
		res  service.CommandResult
		want string
	}{
		{"R74 path A, 15 s", service.CommandResult{NeverRan: true, Stopped: true, Waited: 15 * time.Second}, wantNeverRanMsg},
		{"R75 path B, the limit passed, 1 min", service.CommandResult{NeverRan: true, Stopped: true, TimedOut: true, Waited: time.Minute},
			"It never ran: Nomad didn't deliver it to its copy within 1 min, and Caravana made sure it won't start later. You can run it again."},
		{"R76 path C, held at its input to the limit, 1 min", service.CommandResult{NeverRan: true, Stopped: true, TimedOut: true, Waited: time.Minute},
			"It never ran: Nomad didn't deliver it to its copy within 1 min, and Caravana made sure it won't start later. You can run it again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := resultOf("sleep 99", "abcdef0123456789", tc.res, "web")
			if r.Kind != "failed" || r.Started || !r.NoOutput || r.Unknown || r.Outcome.String() != tc.want {
				t.Fatalf("result = %q kind %s started %v noOutput %v unknown %v, want %q, failed, not started, no output, not unknown",
					r.Outcome.String(), r.Kind, r.Started, r.NoOutput, r.Unknown, tc.want)
			}
			var buf bytes.Buffer
			e := newConsoleEnv(t)
			if err := e.Server.pages["app"].ExecuteTemplate(&buf, "run-section", runSection{Result: r}); err != nil {
				t.Fatal(err)
			}
			region := buf.String()
			got := text(region)
			if !strings.Contains(region, "cv-pill-failed") || !strings.Contains(region, "cv-mark-failed") || !strings.Contains(got, "not started") ||
				!strings.Contains(got, tc.want) {
				t.Errorf("the pill isn't the failed 'not started', or the sentence is missing: %s", got)
			}
			for _, bad := range append(append([]string{}, outputBlocks...), neverRanBad...) {
				if strings.Contains(region, bad) || strings.Contains(got, bad) {
					t.Errorf("the result has %q: %s", bad, got)
				}
			}
		})
	}
	// R77: a result that isn't proven keeps its words.
	if r := resultOf("true", "abcdef0123456789", service.CommandResult{Unconfirmed: "not_started", Waited: 15 * time.Second}, "web"); !r.Unknown ||
		!strings.Contains(r.Outcome.String(), "may still start") {
		t.Errorf("an unproven result = %+v", r)
	}
	if r := resultOf("true", "abcdef0123456789", service.CommandResult{TimedOut: true}, "web"); !strings.Contains(r.Outcome.String(), "may still be running") {
		t.Errorf("an unproven timeout = %q", r.Outcome.String())
	}
	// Not matched by text: a result that says nothing of NeverRan is none, whatever its other fields say.
	if r := resultOf("true", "abcdef0123456789", service.CommandResult{Stopped: true, Waited: 15 * time.Second}, "web"); strings.Contains(r.Outcome.String(), "never ran") {
		t.Errorf("a result without NeverRan says %q", r.Outcome.String())
	}
}

// R79: the Recent actions row of an action that never ran: failed, "not started", the cause in sans, no exit chip.
func TestActionRowOfANeverRanAction(t *testing.T) {
	now := time.Now()
	cause := "Nomad didn't deliver the command to its copy within 15 s"
	run := store.ActionRecord{ID: "a1", Action: store.ActionRun, Status: store.ActionFailed, Program: "echo", CopyID: "abcdef0123456789",
		Error: service.NeverRanWords + cause}
	row := actionRowOf(now, run)
	if row.Status != (statusView{"failed", "not started"}) || row.Error != cause+"." || !row.ErrorProse || row.Reason != "" || row.Duration != "" {
		t.Errorf("row = %+v", row)
	}
	// Told by the service's predicate, never by text: the same words on a restart, or none of the prefix, are no such row.
	other := run
	other.Action = store.ActionRestart
	if r := actionRowOf(now, other); r.Status.Word == "not started" {
		t.Errorf("a restart = %+v", r)
	}
	other = run
	other.Error = cause
	if r := actionRowOf(now, other); r.Status.Word == "not started" {
		t.Errorf("a run without the prefix = %+v", r)
	}

	// What the page draws from the row.
	var buf bytes.Buffer
	e := newConsoleEnv(t)
	if err := e.Server.pages["app"].ExecuteTemplate(&buf, "actions-region", actionsRegion{Rows: []actionRow{row}}); err != nil {
		t.Fatal(err)
	}
	page := buf.String()
	got := text(page)
	if !strings.Contains(got, "not started Run") || !strings.Contains(page, `<span class="cv-detail-lead">`+html.EscapeString(cause)+`.</span>`) {
		t.Errorf("the row: %s", got)
	}
	for _, bad := range neverRanBad {
		if strings.Contains(got, bad) {
			t.Errorf("the row has %q: %s", bad, got)
		}
	}
}

// R74, R78, R79 end to end: a wrapper Nomad started with its input never delivered, whose exec was answered early, is
// stopped, and the console says it never ran, in the answer and in the recent actions.
func TestRunCommandNeverRanInTheConsole(t *testing.T) {
	e := actionsEnv(t)
	e.Nomad.OnExec(func(req deploytest.ExecRequest) deploytest.ExecReply {
		if nomadjob.IsStopArgs(req.Command) {
			return deploytest.ExecReply{Stdout: fmt.Sprintf("caravana-stop %s %s 0\n", req.Command[5], req.Command[7])}
		}
		if _, try, ok := deploytest.UnwrapCommand(req); ok {
			e.Nomad.WriteAllocFile(req.Copy, req.Command[4], "caravana-session "+strconv.Itoa(try)+" 4321\n")
		}
		return deploytest.ExecReply{}
	})
	resp, body := e.runIn(t, actCopy1, "true")
	region := resultRegion(t, body)
	got := text(region)
	want := "It never ran: Nomad didn't deliver it to its copy within 1 s, and Caravana made sure it won't start later. You can run it again."
	if resp.StatusCode != http.StatusOK || !strings.Contains(got, want) {
		t.Fatalf("run = %d, want %q in: %s", resp.StatusCode, want, got)
	}
	if !strings.Contains(region, "cv-pill-failed") || !strings.Contains(got, "not started") {
		t.Errorf("the pill isn't the failed 'not started': %s", got)
	}
	for _, bad := range append(append([]string{}, outputBlocks...), neverRanBad...) {
		if strings.Contains(region, bad) || strings.Contains(got, bad) {
			t.Errorf("the result has %q: %s", bad, got)
		}
	}
	acts := e.waitActions(t, "whoami", 1)
	if !service.ActionNeverRan(acts[0]) {
		t.Fatalf("the action = %+v", acts[0])
	}
	_, page := e.get(t, "/apps/whoami")
	cause := "Nomad didn't deliver the command to its copy within 1 s."
	if !strings.Contains(text(page), "not started Run") || !strings.Contains(page, `<span class="cv-detail-lead">`+html.EscapeString(cause)+`</span>`) {
		t.Errorf("the recent actions: %s", text(page))
	}
}

// R80, R81: a schedule run in a copy whose command never ran could not start: the run page and the Schedules row read
// "Couldn't start: …" through the sentence of any run that could not start, and the needs-you line says "Couldn't start.".
func TestScheduleRunNeverRanWords(t *testing.T) {
	now := time.Now()
	sc := service.Schedule{Name: "nightly"}
	for _, tc := range []struct{ stored, want string }{
		{"Nomad didn't deliver the command to its copy within 15 s", "Couldn't start: Nomad didn't deliver the command to its copy within 15 s."},
		{"Nomad didn't deliver the command to copy 1a2b3c4d within 15 s", "Couldn't start: Nomad didn't deliver the command to copy 1a2b3c4d within 15 s."},
	} {
		if got := runSentence(now, sc, service.ScheduleRun{Status: store.RunCouldNotStart, Error: tc.stored}).String(); got != tc.want {
			t.Errorf("runSentence = %q, want %q", got, tc.want)
		}
	}
	e := newConsoleEnv(t)
	row := e.Server.attentionRow(now, service.AttentionItem{Kind: service.AttentionScheduleFailed, AppID: "blog", Service: "web",
		Schedule: "nightly", ScheduleID: "abc123", When: now, Detail: "Couldn't start."}, places{}, nil)
	if want := "blog: the last run of nightly failed. Couldn't start."; row.Text.String() != want {
		t.Errorf("needs-you = %q, want %q", row.Text.String(), want)
	}
}
