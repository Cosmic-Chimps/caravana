package deploytest

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hashicorp/nomad/api"

	"github.com/cosmic-chimps/caravana/internal/nomadjob"
)

// Commands run in copies (feature 020.5). The fake answers
// GET /v1/client/allocation/{id}/exec the way a Nomad server does: it upgrades
// the request to a websocket, streams the scripted output as frames and ends
// with the exit code. OnExec scripts what a command does; without it every
// command exits 0 and prints nothing.

// ExecRequest is one command the fake was asked to run.
type ExecRequest struct {
	Copy    string
	Task    string
	Command []string
	TTY     bool
	// Stdin is what the client sent on the command's standard input, in full
	// once the command's reply was played (a non-terminal exec ends its input
	// before it reads the output).
	Stdin string
}

// ExecReply is what a scripted command does.
type ExecReply struct {
	Stdout, Stderr string
	ExitCode       int
	// Hold keeps the command running until the client goes away: a command
	// that outlives the caller's time limit.
	Hold bool
	// Fail closes the websocket with this text before any exit code, as Nomad
	// does when the program can't be started.
	Fail string
	// ExitFirst sends the exit code before the output, as Nomad's exec stream
	// sometimes does (lab, 2026-11-13): the client returns on the exit and the
	// output never reaches it.
	ExitFirst bool
	// NoExit ends the stream with a normal close after the output and no exit
	// code at all.
	NoExit bool
	// Shell runs the fake interactive shell instead of the scripted output
	// (see runShell). A terminal request (TTY) with no OnExec hook set gets it
	// too, so a test of the terminal needs no script.
	Shell bool
}

// OnExec sets what a command does: fn is called with the request, without the
// fake's lock, and its reply is played. nil removes the hook.
func (n *Nomad) OnExec(fn func(ExecRequest) ExecReply) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onExec = fn
}

// OnExecPlayed sets fn, called without the fake's lock once the fake has played the reply to an
// exec: for a Hold, when its output was sent and the exec is held open; for any other reply, once
// the client closed the exec (it read the end) or a second passed. A test acts there (cancels its
// caller, removes the copy) once the command is under way, whatever the machine's load, instead of
// on a timer. A terminal's shell, and an exec whose client went away mid-reply, call nothing. nil
// removes the hook.
func (n *Nomad) OnExecPlayed(fn func(ExecRequest)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.onPlayed = fn
}

// OnCommand is OnExec for the owner's commands (Run a command and a schedule that runs
// in a copy), which Caravana runs through nomadjob's wrapper: fn sees the command as the
// owner asked for it, with no wrapper and no input, and its reply is played as the wrapper
// would, with its start marker first on stderr. A request that isn't the wrapper's goes to
// fn as it is. A test that wants Nomad's early answer, or an image with no shell, uses
// OnExec.
func (n *Nomad) OnCommand(fn func(ExecRequest) ExecReply) {
	n.OnExec(func(req ExecRequest) ExecReply {
		inner, try, ok := UnwrapCommand(req)
		if !ok {
			return fn(req)
		}
		reply := fn(inner)
		if reply.Fail == "" {
			reply.Stderr = "caravana-started " + strconv.Itoa(try) + "\n" + reply.Stderr
		}
		return reply
	})
}

// UnwrapCommand turns a request for nomadjob's wrapper into the request the owner's
// command made: the command without the wrapper's arguments and without its input. try is
// the wrapper's try number. ok is false for any other request, the stop of a command that ran
// out of time (nomadjob.StopCommandArgs) included: it has the wrapper's shape, and is not the
// owner's command.
func UnwrapCommand(req ExecRequest) (inner ExecRequest, try int, ok bool) {
	// sh -c <script> caravana <file> <try> <cutoff> <command...>
	c := req.Command
	if nomadjob.IsStopArgs(c) || len(c) < 8 || c[0] != "sh" || c[1] != "-c" || c[3] != "caravana" || !strings.HasPrefix(c[4], "/alloc/data/caravana-run-") {
		return req, 0, false
	}
	try, err := strconv.Atoi(c[5])
	if err != nil {
		return req, 0, false
	}
	inner = req
	inner.Command = c[7:]
	inner.Stdin = strings.TrimPrefix(req.Stdin, nomadjob.StepInput(""))
	return inner, try, true
}

// Commands returns the commands the fake was asked to run, oldest first, as the owner
// asked for them: a request for the wrapper is shown without it (UnwrapCommand). A command
// the wrapper ran again is listed once for each try.
func (n *Nomad) Commands() []ExecRequest {
	execs := n.Execs()
	for i, req := range execs {
		if inner, _, ok := UnwrapCommand(req); ok {
			execs[i] = inner
		}
	}
	return execs
}

// Execs returns the commands the fake was asked to run, oldest first.
func (n *Nomad) Execs() []ExecRequest {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.execs)
}

// FailExec makes every exec answer status (0 undoes it) instead of upgrading,
// as Nomad does when the token's policy has no alloc-exec capability (403).
func (n *Nomad) FailExec(status int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.execStatus = status
}

// SetChecks sets what GET /v1/client/allocation/{id}/checks answers for a
// copy: its service checks by ID. A copy with none set answers no checks.
func (n *Nomad) SetChecks(copyID string, checks api.AllocCheckStatuses) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.checks[copyID] = checks
}

// FailChecks makes every checks read answer status (0 undoes it), as a client does when
// it can't be reached.
func (n *Nomad) FailChecks(status int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.checksStatus = status
}

func (n *Nomad) serveChecks(w http.ResponseWriter, id string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.checksStatus != 0 {
		http.Error(w, "client unreachable", n.checksStatus)
		return
	}
	if n.copyStub(id) == nil {
		http.Error(w, "alloc not found", http.StatusNotFound)
		return
	}
	checks := n.checks[id]
	if checks == nil {
		checks = api.AllocCheckStatuses{}
	}
	n.writeJSON(w, checks)
}

// execFrame is the most one output frame carries, so a long output arrives in
// several, as it does from a real client.
const execFrame = 8 << 10

var upgrader = websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}

func (n *Nomad) serveExec(w http.ResponseWriter, r *http.Request, id string) {
	n.mu.Lock()
	status := n.execStatus
	hasCopy := n.copyStub(id) != nil
	n.mu.Unlock()
	switch {
	case status != 0:
		http.Error(w, "Permission denied", status)
		return
	case !hasCopy:
		http.Error(w, "Unknown allocation", http.StatusNotFound)
		return
	}

	var command []string
	_ = json.Unmarshal([]byte(r.URL.Query().Get("command")), &command)
	req := ExecRequest{Copy: id, Task: r.URL.Query().Get("task"), Command: command, TTY: r.URL.Query().Get("tty") == "true"}

	n.mu.Lock()
	n.execs = append(n.execs, req)
	index := len(n.execs) - 1
	hook := n.onExec
	n.mu.Unlock()
	reply := ExecReply{}
	if hook != nil {
		reply = hook(req)
	}

	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	if reply.Fail == "" && (reply.Shell || (hook == nil && req.TTY)) {
		runShell(conn)
		return
	}

	// Read the client's frames (stdin, heartbeats) so its close is noticed,
	// and keep the standard input for the test to read (Execs).
	gone := make(chan struct{})
	stdinClosed := make(chan struct{})
	go func() {
		defer close(gone)
		closed := false
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var in api.ExecStreamingInput
			if json.Unmarshal(data, &in) != nil || in.Stdin == nil {
				continue
			}
			n.mu.Lock()
			n.execs[index].Stdin += string(in.Stdin.Data)
			n.mu.Unlock()
			if in.Stdin.Close && !closed {
				closed = true
				close(stdinClosed)
			}
		}
	}()

	// played calls the OnExecPlayed hook, if one is set; ended first waits for the client to close the exec.
	played := func(ended bool) {
		n.mu.Lock()
		fn := n.onPlayed
		n.mu.Unlock()
		if fn == nil {
			return
		}
		if ended {
			select {
			case <-gone:
			case <-time.After(time.Second):
			}
		}
		fn(req)
	}

	if reply.Fail != "" {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseInternalServerErr, reply.Fail), time.Now().Add(time.Second))
		played(true)
		return
	}
	// A client that is not a terminal ends its standard input at once. Wait
	// for that, so a test that reads Execs after the command sees all of it.
	if !req.TTY {
		select {
		case <-stdinClosed:
		case <-gone:
		case <-time.After(time.Second):
		}
	}
	send := func(frame api.ExecStreamingOutput) bool { return conn.WriteJSON(frame) == nil }
	exit := api.ExecStreamingOutput{Exited: true, Result: &api.ExecStreamingExitResult{ExitCode: reply.ExitCode}}
	if reply.ExitFirst && !send(exit) {
		return
	}
	for _, c := range []struct {
		text string
		out  func([]byte) api.ExecStreamingOutput
	}{
		{reply.Stdout, func(b []byte) api.ExecStreamingOutput {
			return api.ExecStreamingOutput{Stdout: &api.ExecStreamingIOOperation{Data: b}}
		}},
		{reply.Stderr, func(b []byte) api.ExecStreamingOutput {
			return api.ExecStreamingOutput{Stderr: &api.ExecStreamingIOOperation{Data: b}}
		}},
	} {
		for data := []byte(c.text); len(data) > 0; {
			chunk := data[:min(execFrame, len(data))]
			data = data[len(chunk):]
			if !send(c.out(chunk)) {
				return
			}
		}
	}
	switch {
	case reply.Hold:
		played(false)
		<-gone
		return
	case reply.NoExit:
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		played(true)
		return
	case !reply.ExitFirst:
		send(exit)
	}
	// Give the client the frame before the connection closes.
	select {
	case <-gone:
	case <-time.After(time.Second):
	}
	played(false)
}
