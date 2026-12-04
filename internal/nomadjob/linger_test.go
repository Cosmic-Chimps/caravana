package nomadjob

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// runLinger runs the wrapper with the local sh, the way the entrypoint `sh -c` does. The sleep command is ":" so the
// test stays fast. It returns the stdout and the exit code.
func runLinger(t *testing.T, notFound string, argv ...string) (string, int) {
	t.Helper()
	args := lingerArgs(":", notFound, argv...)
	cmd := exec.Command("/bin/sh", append([]string{"-c"}, args...)...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.String(), 0
	case errors.As(err, &exit):
		return out.String(), exit.ExitCode()
	}
	t.Fatalf("run the wrapper: %v", err)
	return "", 0
}

// The wrapper keeps the command's exit code and its arguments exactly.
func TestLingerKeepsCodeAndArguments(t *testing.T) {
	tests := []struct {
		name     string
		argv     []string
		wantOut  string
		wantCode int
	}{
		{"success", []string{"/bin/sh", "-c", "echo hello"}, "hello\n", 0},
		{"exit 3", []string{"/bin/sh", "-c", "echo before; exit 3"}, "before\n", 3},
		{"exit 1", []string{"/bin/sh", "-c", "exit 1"}, "", 1},
		{"killed by TERM is 143", []string{"/bin/sh", "-c", "kill -TERM $$"}, "", 143},
		{"arguments with spaces and quotes", []string{"/bin/sh", "-c", `printf '[%s]' "$@"`, "x", "a b", `c"d`, "e'f", ""}, `[a b][c"d][e'f][]`, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, nf := range []string{"", filepath.Join(t.TempDir(), "nf")} {
				out, code := runLinger(t, nf, tc.argv...)
				if out != tc.wantOut || code != tc.wantCode {
					t.Errorf("marker %q: got %q, exit %d; want %q, exit %d", nf, out, code, tc.wantOut, tc.wantCode)
				}
			}
		})
	}
}

// With a marker path, a program that isn't there creates the marker and exits 127; one that is there doesn't.
func TestLingerNotFoundMarker(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "tool.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho ran\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(dir, "plain.txt") // present, not executable
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		argv       []string
		wantMarker bool
		wantCode   int
	}{
		{"a program on PATH", []string{"echo", "hi"}, false, 0},
		{"a path that exists", []string{script}, false, 0},
		{"a program not on PATH", []string{"nosuch-program-xyz"}, true, 127},
		{"a path that doesn't exist", []string{filepath.Join(dir, "missing")}, true, 127},
		{"a file that isn't executable", []string{plain}, true, 127},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "not-found")
			_, code := runLinger(t, marker, tc.argv...)
			_, err := os.Stat(marker)
			if (err == nil) != tc.wantMarker || code != tc.wantCode {
				t.Errorf("marker exists %v (stat %v), exit %d; want marker %v, exit %d", err == nil, err, code, tc.wantMarker, tc.wantCode)
			}
		})
	}
}

// With a marker path, a name the shell has as a builtin runs the image's program found on PATH, not the builtin.
func TestLingerRunsTheProgramNotTheBuiltin(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "echo"), []byte("#!/bin/sh\nprintf 'image-echo:%s' \"$*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	args := lingerArgs(":", filepath.Join(t.TempDir(), "nf"), "echo", "a b")
	cmd := exec.Command("/bin/sh", append([]string{"-c"}, args...)...)
	cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
	out, err := cmd.Output()
	if err != nil || string(out) != "image-echo:a b" {
		t.Errorf("output %q, error %v; want the image's echo", out, err)
	}
}

// A program that really exits 127 leaves no marker, so Caravana can tell it from a missing one.
func TestLingerExit127WithoutMarker(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "not-found")
	if _, code := runLinger(t, marker, "/bin/sh", "-c", "exit 127"); code != 127 {
		t.Errorf("exit = %d, want 127", code)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the marker exists for a program that was there")
	}
}

// The wrapper forwards TERM to its command and exits with the command's code.
func TestLingerForwardsTerm(t *testing.T) {
	args := lingerArgs(":", "", "/bin/sh", "-c", `trap 'echo got-term; exit 7' TERM; echo ready; while :; do sleep 0.05; done`)
	cmd := exec.Command("/bin/sh", append([]string{"-c"}, args...)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 16)
	if n, _ := stdout.Read(buf); !strings.HasPrefix(string(buf[:n]), "ready") {
		t.Fatalf("the command didn't start: %q", buf[:n])
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	restBytes, _ := io.ReadAll(stdout)
	rest := string(restBytes)
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.Contains(rest, "got-term") {
		t.Errorf("wait = %v, output %q; want exit 7 after the command saw TERM", err, rest)
	}
}

// The wrapper has no ${...}: Nomad interpolates it in a task's config before the shell sees it.
func TestLingerScriptHasNoInterpolation(t *testing.T) {
	if strings.Contains(lingerScript, "${") {
		t.Error("lingerScript contains ${")
	}
	if got := lingerArgs("sleep", "", "x"); !strings.Contains(got[0], "\nsleep 2\n") || strings.Contains(got[0], "@SLEEP@") {
		t.Errorf("the sleep isn't in the script: %q", got[0])
	}
	if got := lingerArgs("/alloc/data/caravana-busybox sleep", "/m", "a", "b"); got[1] != "caravana" || got[2] != "/m" || got[3] != "a" || got[4] != "b" {
		t.Errorf("args = %q", got[1:])
	}
}
