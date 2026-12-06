package nomadjob

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
