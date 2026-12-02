package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A restore's secret comes from its variable, else from the file NAME_FILE names, else from the terminal; never
// from a flag (a command line is in the shell's history and in ps).
func TestRestoreSecret(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	withNewline := write("key", "cvrk_from_file\n")
	withCRLF := write("crlf", "from-file-crlf\r\n")
	empty := write("empty", "\n")
	big := write("big", strings.Repeat("x", maxSecretFile+1))

	old := readSecretFromTTY
	t.Cleanup(func() { readSecretFromTTY = old })

	cases := []struct {
		name    string
		env     map[string]string
		tty     func(string) (string, error)
		want    string
		wantErr string
	}{
		{name: "the variable wins", env: map[string]string{"K": "from-env", "K_FILE": withNewline}, want: "from-env"},
		{name: "the file, its line break dropped", env: map[string]string{"K_FILE": withNewline}, want: "cvrk_from_file"},
		{name: "a file with CRLF", env: map[string]string{"K_FILE": withCRLF}, want: "from-file-crlf"},
		{name: "an empty file", env: map[string]string{"K_FILE": empty}, wantErr: "empty file"},
		{name: "a file too big", env: map[string]string{"K_FILE": big}, wantErr: "over"},
		{name: "a missing file", env: map[string]string{"K_FILE": filepath.Join(dir, "nope")}, wantErr: "K_FILE"},
		{name: "the terminal", tty: func(string) (string, error) { return "typed", nil }, want: "typed"},
		{name: "nothing typed", tty: func(string) (string, error) { return "", nil }, wantErr: "set K, or K_FILE"},
		{name: "no terminal", tty: func(string) (string, error) { return "", errors.New("no terminal") }, wantErr: "no terminal"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			readSecretFromTTY = func(string) (string, error) { return "", errors.New("the terminal was asked") }
			if c.tty != nil {
				readSecretFromTTY = c.tty
			}
			got, err := restoreSecret(func(k string) string { return c.env[k] }, "K", "prompt: ")
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("err = %v, want one with %q", err, c.wantErr)
				}
				if strings.Contains(err.Error(), "cvrk_from_file") {
					t.Fatalf("the error holds the secret: %v", err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("restoreSecret = %q, %v; want %q", got, err, c.want)
			}
		})
	}
}
