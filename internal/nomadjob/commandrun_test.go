package nomadjob

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// runCommandScript runs the wrapper with the local sh, the way an exec of `sh -c` does: stdin is what the
// exec sends. It returns stdout, stderr and the exit code.
func runCommandScript(t *testing.T, file string, try int, cutoff int64, stdin string, env []string, command ...string) (stdout, stderr string, code int) {
	t.Helper()
	args := CommandRunArgs(file, try, cutoff, command)
	cmd := exec.Command("/bin/sh", args[1:]...)
	cmd.Stdin = strings.NewReader(stdin)
	if env != nil {
		cmd.Env = env
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.String(), errb.String(), 0
	case errors.As(err, &exit):
		return out.String(), errb.String(), exit.ExitCode()
	}
	t.Fatalf("run the wrapper: %v", err)
	return "", "", 0
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(b)
}

// The wrapper keeps the command's exit code, output and arguments, marks first on stderr and in the file, and
// gives the command no input.
func TestCommandRunKeepsCodeOutputAndArguments(t *testing.T) {
	tests := []struct {
		name       string
		argv       []string
		wantOut    string
		wantErrAft string // stderr after the marker line
		wantCode   int
	}{
		{"success", []string{"/bin/sh", "-c", "echo hello"}, "hello\n", "", 0},
		{"exit 3 with output on both streams", []string{"/bin/sh", "-c", "echo out; echo err >&2; exit 3"}, "out\n", "err\n", 3},
		{"killed by TERM is 143", []string{"/bin/sh", "-c", "kill -TERM $$"}, "", "*", 143}, // some shells report the signal
		{"arguments with spaces and quotes", []string{"/bin/sh", "-c", `printf '[%s]' "$@"`, "x", "a b", `c"d`, "e'f", ""}, `[a b][c"d][e'f][]`, "", 0},
		{"no input", []string{"/bin/sh", "-c", "cat; echo done"}, "done\n", "", 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
			out, errText, code := runCommandScript(t, file, 2, 0, StepInput(""), nil, tc.argv...)
			if out != tc.wantOut || code != tc.wantCode {
				t.Errorf("got %q, exit %d; want %q, exit %d", out, code, tc.wantOut, tc.wantCode)
			}
			if tc.wantErrAft == "*" {
				if !strings.HasPrefix(errText, "caravana-started 2\n") {
					t.Errorf("stderr = %q, want the marker first", errText)
				}
			} else if want := "caravana-started 2\n" + tc.wantErrAft; errText != want {
				t.Errorf("stderr = %q, want %q", errText, want)
			}
			marks := ParseCommandResult(readFile(t, file), 2)
			if !marks.Started || marks.NoInput || marks.Exit == nil || *marks.Exit != tc.wantCode {
				t.Errorf("marks = %+v (file %q), want started and exit %d", marks, readFile(t, file), tc.wantCode)
			}
			if mark, rest := SplitCommandMark(errText, 2); mark != MarkStarted || (tc.wantErrAft != "*" && rest != tc.wantErrAft) {
				t.Errorf("SplitCommandMark = %v, %q", mark, rest)
			}
		})
	}
}

// A command that never gets its input end line runs nothing: the file and stderr say so, with the try.
func TestCommandRunWithoutInputRunsNothing(t *testing.T) {
	for _, stdin := range []string{"", "something else\n"} {
		dir := t.TempDir()
		file := filepath.Join(dir, "caravana-run-100-act_1.result")
		ran := filepath.Join(dir, "ran")
		out, errText, code := runCommandScript(t, file, 3, 0, stdin, nil, "/bin/sh", "-c", "echo x > "+ran)
		if code != 1 || out != "" || errText != "caravana-no-input 3\n" {
			t.Errorf("stdin %q: got %q, %q, exit %d", stdin, out, errText, code)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Errorf("stdin %q: the command ran", stdin)
		}
		if marks := ParseCommandResult(readFile(t, file), 3); !marks.NoInput || marks.Started {
			t.Errorf("stdin %q: marks = %+v", stdin, marks)
		}
		if mark, _ := SplitCommandMark(errText, 3); mark != MarkNoInput {
			t.Errorf("stdin %q: mark = %v", stdin, mark)
		}
	}
}

// A result file that can't be written stops the wrapper before the command, with its own word.
func TestCommandRunWithoutResultFile(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	file := filepath.Join(dir, "missing-folder", "caravana-run-100-act_1.result")
	out, errText, code := runCommandScript(t, file, 1, 0, StepInput(""), nil, "/bin/sh", "-c", "echo x > "+ran)
	if code != 1 || out != "" || errText != "caravana-no-result-file\n" {
		t.Errorf("got %q, %q, exit %d", out, errText, code)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command ran")
	}
	if mark, _ := SplitCommandMark(errText, 1); mark != MarkNoResultFile {
		t.Errorf("mark = %v", mark)
	}
}

// The wrapper removes the result files of earlier runs that are older than the cutoff, and only those.
func TestCommandRunCleansOldFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("caravana-exit 1 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	old := write("caravana-run-100-act_old.result")
	older := write("caravana-run-5-act_older.result")
	edge := write("caravana-run-1000-act_edge.result") // not below the cutoff
	young := write("caravana-run-2000-act_young.result")
	other := write("caravana-opensearch-x.prepare.result")
	odd := write("caravana-run-soon-act_odd.result")
	own := filepath.Join(dir, "caravana-run-50-act_own.result") // old, but the wrapper's own
	write("caravana-run-50-act_own.result")

	if _, _, code := runCommandScript(t, own, 1, 1000, StepInput(""), nil, "/bin/sh", "-c", "exit 0"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, gone := range []string{old, older} {
		if _, err := os.Stat(gone); err == nil {
			t.Errorf("%s is still there", filepath.Base(gone))
		}
	}
	for _, kept := range []string{edge, young, other, odd, own} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("%s was removed", filepath.Base(kept))
		}
	}
	// With no old file to match, the unexpanded pattern removes nothing and breaks nothing.
	empty := t.TempDir()
	if _, _, code := runCommandScript(t, filepath.Join(empty, "caravana-run-1-x.result"), 1, 1000, StepInput(""), nil, "/bin/sh", "-c", "exit 0"); code != 0 {
		t.Errorf("an empty folder: exit %d", code)
	}
}

// A name the shell has as a builtin runs the image's program found on PATH, not the builtin; a program that isn't
// found is left for sh to report.
func TestCommandRunLooksTheProgramUpOnPath(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "echo"), []byte("#!/bin/sh\nprintf 'image-echo:%s' \"$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "PATH="+bin+":/usr/bin:/bin")
	file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
	out, _, code := runCommandScript(t, file, 1, 0, StepInput(""), env, "echo", "a b")
	if code != 0 || out != "image-echo:a b" {
		t.Errorf("got %q, exit %d; want the image's echo", out, code)
	}

	file = filepath.Join(t.TempDir(), "caravana-run-100-act_2.result")
	_, errText, code := runCommandScript(t, file, 1, 0, StepInput(""), env, "nosuch-program-xyz")
	if code != 127 {
		t.Errorf("a missing program: exit %d, want 127", code)
	}
	if !strings.HasPrefix(errText, "caravana-started 1\n") || !strings.Contains(errText, "nosuch-program-xyz") {
		t.Errorf("a missing program: stderr %q", errText)
	}
	if marks := ParseCommandResult(readFile(t, file), 1); marks.Exit == nil || *marks.Exit != 127 {
		t.Errorf("a missing program: marks %+v", marks)
	}
}

func TestCommandResultPath(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	path := CommandResultPath("act_ab12", now)
	if path != "/alloc/data/caravana-run-1700000000-act_ab12.result" {
		t.Errorf("path = %q", path)
	}
	if CommandResultFile(path) != "alloc/data/caravana-run-1700000000-act_ab12.result" {
		t.Errorf("file = %q", CommandResultFile(path))
	}
	if got := CommandResultCutoff(now); got != 1_700_000_000-86400 {
		t.Errorf("cutoff = %d", got)
	}
}

func TestSplitCommandMark(t *testing.T) {
	tests := []struct {
		name     string
		stderr   string
		try      int
		wantMark CommandMark
		wantRest string
	}{
		{"started", "caravana-started 2\nboom\n", 2, MarkStarted, "boom\n"},
		{"started alone", "caravana-started 1", 1, MarkStarted, ""},
		{"another try's marker", "caravana-started 1\nboom\n", 2, MarkNone, "caravana-started 1\nboom\n"},
		{"no input", "caravana-no-input 4\n", 4, MarkNoInput, ""},
		{"no result file", "caravana-no-result-file\n", 1, MarkNoResultFile, ""},
		{"nothing", "", 1, MarkNone, ""},
		{"the command's own words", "error: caravana-started 1\n", 1, MarkNone, "error: caravana-started 1\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mark, rest := SplitCommandMark(tc.stderr, tc.try)
			if mark != tc.wantMark || rest != tc.wantRest {
				t.Errorf("got %v, %q; want %v, %q", mark, rest, tc.wantMark, tc.wantRest)
			}
		})
	}
}

func TestParseCommandResultReadsOnlyItsTry(t *testing.T) {
	text := "caravana-no-input 1\ncaravana-started 2\ncaravana-exit 2 3\ncaravana-started 3\n"
	if m := ParseCommandResult(text, 1); !m.NoInput || m.Started || m.Exit != nil {
		t.Errorf("try 1: %+v", m)
	}
	if m := ParseCommandResult(text, 2); m.NoInput || !m.Started || m.Exit == nil || *m.Exit != 3 {
		t.Errorf("try 2: %+v", m)
	}
	if m := ParseCommandResult(text, 3); m.NoInput || !m.Started || m.Exit != nil {
		t.Errorf("try 3: %+v", m)
	}
	if m := ParseCommandResult(text, 4); m != (CommandMarks{}) {
		t.Errorf("try 4: %+v", m)
	}
	if m := ParseCommandResult("caravana-exit 1 x\ncaravana-exit 1\n", 1); m.Exit != nil {
		t.Errorf("a bad exit line: %+v", m)
	}
}

// Nomad interpolates ${...} in a job's config, not in an exec's arguments, but the script keeps to the
// linger wrapper's rule where it can: the only ${} it has are parameter expansions of the shell.
func TestCommandScriptTakesNoInterpolation(t *testing.T) {
	for _, bad := range []string{"${NOMAD", "${node.", "${attr.", "${meta.", "${env."} {
		if strings.Contains(commandScript, bad) {
			t.Errorf("commandScript contains %s", bad)
		}
	}
}

// hasProc says whether this machine has the /proc the session marks and the stop read: the Mac has not, CI has.
func hasProc() bool {
	_, err := os.Stat("/proc/self/stat")
	return err == nil
}

// startWrapper starts the wrapper with the local sh as its own session leader, as Nomad's exec runs it, with the
// input it needs. The caller waits for it.
func startWrapper(t *testing.T, file string, try int, setsid bool, command ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	args := CommandRunArgs(file, try, 0, command)
	cmd := exec.Command("/bin/sh", args[1:]...)
	cmd.Stdin = strings.NewReader(StepInput(""))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: setsid}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the wrapper: %v", err)
	}
	return cmd, &out
}

// runStop runs the stop script with the local sh and returns its stdout and exit code.
func runStop(t *testing.T, file string, try, session, round int, signal string, leader bool, stdin string) (string, int) {
	t.Helper()
	args := StopCommandArgs(file, try, session, round, signal, leader)
	cmd := exec.Command("/bin/sh", args[1:]...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &exit):
		return string(out), exit.ExitCode()
	}
	t.Fatalf("run the stop: %v", err)
	return "", 0
}

// A wrapper that leads its session marks it, before the start mark, and still keeps the command's output,
// arguments and exit code; one that doesn't lead its session marks none.
func TestCommandRunMarksItsSession(t *testing.T) {
	if !hasProc() {
		t.Skip("no /proc on this machine: the wrapper marks no session")
	}
	command := []string{"/bin/sh", "-c", `printf '[%s]' "$@"; exit 4`, "x", "a b", `c"d`}
	for _, setsid := range []bool{true, false} {
		file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
		cmd, out := startWrapper(t, file, 2, setsid, command...)
		pid := cmd.Process.Pid
		err := cmd.Wait()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 4 || out.String() != "[a b][c\"d]" {
			t.Errorf("setsid %v: got %q, %v; want the command's output and exit 4", setsid, out.String(), err)
		}
		text := readFile(t, file)
		marks := ParseCommandResult(text, 2)
		want := 0
		if setsid {
			want = pid
		}
		if marks.Session != want || !marks.Started || marks.Exit == nil || *marks.Exit != 4 {
			t.Errorf("setsid %v: marks = %+v (file %q), want session %d", setsid, marks, text, want)
		}
		if setsid && strings.Index(text, "caravana-session") > strings.Index(text, "caravana-started") {
			t.Errorf("the session line comes after the start line: %q", text)
		}
		if m := ParseCommandResult(text, 3); m.Session != 0 {
			t.Errorf("another try reads session %d", m.Session)
		}
	}
}

// A wrapper marks its session before it reads its input, so one that never gets its input marks a session and
// no start, and one that gets it marks the session line first.
func TestCommandRunWithoutInputMarksItsSession(t *testing.T) {
	if !hasProc() {
		t.Skip("no /proc on this machine: the wrapper marks no session")
	}
	file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
	args := CommandRunArgs(file, 3, 0, []string{"/bin/sh", "-c", "echo x"})
	cmd := exec.Command("/bin/sh", args[1:]...)
	cmd.Stdin = strings.NewReader("")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Wait()
	marks := ParseCommandResult(readFile(t, file), 3)
	if marks.Session != pid || !marks.NoInput || marks.Started {
		t.Errorf("marks = %+v (file %q), want session %d and no input", marks, readFile(t, file), pid)
	}
}

func TestStopCommandArgs(t *testing.T) {
	for _, leader := range []bool{false, true} {
		args := StopCommandArgs("/alloc/data/caravana-run-1-act_1.result", 2, 4321, 7, "TERM", leader)
		lead := "0"
		if leader {
			lead = "1"
		}
		want := []string{"sh", "-c", stopScript, "caravana", "/alloc/data/caravana-run-1-act_1.result", "2", "4321", "7", "TERM", lead}
		if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
			t.Errorf("leader %v: args = %q", leader, args)
		}
		if !IsStopArgs(args) {
			t.Errorf("leader %v: IsStopArgs is false for the stop's own arguments", leader)
		}
	}
	if IsStopArgs(CommandRunArgs("/alloc/data/f", 1, 0, []string{"a", "b"})) {
		t.Error("IsStopArgs is true for the wrapper's arguments, which are as many")
	}
}

func TestStopScriptTakesNoInterpolation(t *testing.T) {
	for _, bad := range []string{"${NOMAD", "${node.", "${attr.", "${meta.", "${env."} {
		if strings.Contains(stopScript, bad) {
			t.Errorf("stopScript contains %s", bad)
		}
	}
}

// Without the input end line the stop does nothing and says so, with its try and round.
func TestStopScriptWithoutInputDoesNothing(t *testing.T) {
	for _, stdin := range []string{"", "something else\n"} {
		file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
		out, code := runStop(t, file, 2, 1, 5, "KILL", false, stdin)
		if code != 1 || out != "caravana-stop-no-input 2 5\n" {
			t.Errorf("stdin %q: got %q, exit %d", stdin, out, code)
		}
		for _, text := range []string{out, readFile(t, file)} {
			if m := ParseStopMarks(text, 2, 5); !m.NoInput || m.Found {
				t.Errorf("stdin %q: marks of %q = %+v", stdin, text, m)
			}
		}
	}
}

// A machine with no /proc has no process of the run to find.
func TestStopScriptWithoutProcFindsNothing(t *testing.T) {
	if hasProc() {
		t.Skip("this machine has /proc")
	}
	file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
	out, code := runStop(t, file, 1, 4242, 1, "TERM", false, StepInput(""))
	if code != 0 || out != "caravana-stop 1 1 0\n" {
		t.Errorf("got %q, exit %d", out, code)
	}
	if m := ParseStopMarks(readFile(t, file), 1, 1); !m.Found || m.Left != 0 {
		t.Errorf("file marks = %+v", m)
	}
}

// The stop signals every process of the wrapper's session, a command's child and the shell that started it, not
// the wrapper, and counts them before it signals; a later round that only counts finds none.
func TestStopScriptStopsTheWholeSession(t *testing.T) {
	if !hasProc() {
		t.Skip("no /proc on this machine")
	}
	file := filepath.Join(t.TempDir(), "caravana-run-100-act_1.result")
	// sh runs sleep as a child and has echo to run after it: TERM to the sh alone would leave the sleep behind.
	cmd, _ := startWrapper(t, file, 1, true, "/bin/sh", "-c", "sleep 30; echo x")
	pid := cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) }) // the session, whatever happens

	deadline := time.Now().Add(5 * time.Second)
	for ParseCommandResult(readFile(t, file), 1).Session != pid {
		if time.Now().After(deadline) {
			t.Fatalf("no session line for %d in %q", pid, readFile(t, file))
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The command is its own child of the wrapper: wait for its shell and the sleep to be there.
	for {
		out, _ := runStop(t, file, 1, pid, 1, "0", false, StepInput(""))
		if m := ParseStopMarks(out, 1, 1); m.Found && m.Left >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the command's processes never showed: %q", out)
		}
		time.Sleep(10 * time.Millisecond)
	}

	out, code := runStop(t, file, 1, pid, 2, "TERM", false, StepInput(""))
	if m := ParseStopMarks(out, 1, 2); code != 0 || !m.Found || m.Left < 2 {
		t.Fatalf("TERM round: %q, exit %d; want at least the shell and its sleep", out, code)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 143 {
			t.Errorf("the wrapper ended with %v, want exit 143", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the wrapper did not end after TERM")
	}
	if m := ParseCommandResult(readFile(t, file), 1); m.Exit == nil || *m.Exit != 143 {
		t.Errorf("the wrapper marked %+v, want exit 143", m)
	}
	// The sleep may take a moment to be gone once its shell is: count until there is none.
	for round := 3; ; round++ {
		out, _ := runStop(t, file, 1, pid, round, "0", false, StepInput(""))
		m := ParseStopMarks(out, 1, round)
		if m.Found && m.Left == 0 {
			break
		}
		if time.Now().After(deadline.Add(5 * time.Second)) {
			t.Fatalf("a process of the run is left: %q", out)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The marks are in the file too, each under its round.
	text := readFile(t, file)
	if m := ParseStopMarks(text, 1, 2); !m.Found || m.Left < 2 {
		t.Errorf("the TERM round's mark in the file: %+v (%q)", m, text)
	}
}

// startHeldWrapper starts the wrapper as startWrapper does, but with a standard input that is never written: it
// sits at its read, as one does that Nomad started with its input open and never delivered (lab, 2026-12-11).
func startHeldWrapper(t *testing.T, file string, try int, command ...string) (cmd *exec.Cmd, done <-chan error) {
	t.Helper()
	args := CommandRunArgs(file, try, 0, command)
	cmd = exec.Command("/bin/sh", args[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the wrapper: %v", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // the session, whatever happens
		_ = stdin.Close()
	})
	return cmd, ended
}

// A wrapper held at its read has marked its session and no start: a stop that leaves the wrapper out finds
// nothing, which is why the stop of such a try counts it (leader). With the wrapper counted, a TERM round finds it
// and ends it, a later count finds none, and the command never ran.
func TestStopScriptStopsAWrapperHeldAtItsInput(t *testing.T) {
	if !hasProc() {
		t.Skip("no /proc on this machine")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "caravana-run-100-act_1.result")
	ran := filepath.Join(dir, "ran")
	cmd, done := startHeldWrapper(t, file, 1, "/bin/sh", "-c", "echo x > "+ran)
	pid := cmd.Process.Pid

	deadline := time.Now().Add(5 * time.Second)
	for ParseCommandResult(readFile(t, file), 1).Session != pid {
		if time.Now().After(deadline) {
			t.Fatalf("no session line for %d in %q", pid, readFile(t, file))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m := ParseCommandResult(readFile(t, file), 1); m.Started || m.NoInput {
		t.Fatalf("the held wrapper marked %+v, want a session only", m)
	}

	out, _ := runStop(t, file, 1, pid, 1, "0", false, StepInput(""))
	if m := ParseStopMarks(out, 1, 1); !m.Found || m.Left != 0 {
		t.Errorf("a count without the leader: %q, want 0 (the wrapper is left out)", out)
	}
	out, code := runStop(t, file, 1, pid, 2, "TERM", true, StepInput(""))
	if m := ParseStopMarks(out, 1, 2); code != 0 || !m.Found || m.Left != 1 {
		t.Fatalf("TERM round with the leader: %q, exit %d; want the wrapper found", out, code)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the wrapper did not end after TERM")
	}
	out, _ = runStop(t, file, 1, pid, 3, "0", true, StepInput(""))
	if m := ParseStopMarks(out, 1, 3); !m.Found || m.Left != 0 {
		t.Errorf("a count with the leader after the stop: %q, want 0", out)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("the command ran")
	}
	if m := ParseCommandResult(readFile(t, file), 1); m.Started || m.Exit != nil {
		t.Errorf("the result file says %+v after the stop, want no start", m)
	}
}

func TestParseStopMarksReadsOnlyItsRound(t *testing.T) {
	text := "caravana-stop-no-input 1 1\ncaravana-stop 1 2 3\ncaravana-stop 2 2 9\ncaravana-stop 1 3 0\ncaravana-stop 1 4 x\ncaravana-stop 1 5\ncaravana-started 1\n"
	tests := []struct {
		try, round int
		want       StopMarks
	}{
		{1, 1, StopMarks{NoInput: true}},
		{1, 2, StopMarks{Found: true, Left: 3}},
		{2, 2, StopMarks{Found: true, Left: 9}},
		{1, 3, StopMarks{Found: true, Left: 0}},
		{1, 4, StopMarks{}},
		{1, 5, StopMarks{}},
		{1, 6, StopMarks{}},
		{3, 2, StopMarks{}},
	}
	for _, tc := range tests {
		t.Run(strconv.Itoa(tc.try)+"/"+strconv.Itoa(tc.round), func(t *testing.T) {
			if got := ParseStopMarks(text, tc.try, tc.round); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseCommandResultReadsItsSession(t *testing.T) {
	text := "caravana-session 1 100\ncaravana-started 1\ncaravana-session 2 200\ncaravana-session 3 x\ncaravana-session 4 0\n"
	for try, want := range map[int]int{1: 100, 2: 200, 3: 0, 4: 0, 5: 0} {
		if got := ParseCommandResult(text, try).Session; got != want {
			t.Errorf("try %d: session %d, want %d", try, got, want)
		}
	}
}
