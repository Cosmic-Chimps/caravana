package service

import "testing"

// The texts are the shapes deploy writes: cutShort's two words, Variables.error's wrapping of them, and the
// unreachable text. A Nomad that didn't answer in time says so; an unreachable one still couldn't be reached.
func TestFailureCauseOfNomad(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"the time limit ended the call", "nomad unavailable: register job shop--staging--web: Nomad at http://127.0.0.1:4646 didn't answer in time",
			"Nomad didn't answer in time"},
		{"the same, in the secret store's step", "secret store unavailable: nomad unavailable: write variable nomad/jobs/x/web: Nomad at http://x didn't answer in time",
			"Nomad didn't answer in time"},
		{"the call was cancelled: no sentence, never \"couldn't be reached\"", "nomad unavailable: register job x: cancelled before Nomad at http://x answered", ""},
		{"unreachable", "nomad unavailable: Nomad is unreachable at http://x (register job x): dial tcp 127.0.0.1:4646: connect: connection refused",
			"Nomad couldn't be reached"},
		{"unreachable, a dial that timed out", "nomad unavailable: Nomad is unreachable at http://x (register job x): dial tcp 10.0.0.1:4646: i/o timeout",
			"Nomad couldn't be reached"},
		{"an older text stored with the context's own words", "nomad unavailable: Nomad is unreachable at http://x (register job x): context deadline exceeded",
			"Nomad couldn't be reached"},
		{"Nomad rejected the job", "nomad rejected the job: Nomad answered 400: bad", "Nomad rejected the job"},
		{"unknown", "something else", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := FailureCause(tc.text); got != tc.want {
				t.Errorf("FailureCause(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

func TestNomadTimedOut(t *testing.T) {
	for _, tc := range []struct {
		text string
		want bool
	}{
		{"nomad unavailable: register job x: Nomad at http://x didn't answer in time", true},
		{"secret store unavailable: nomad unavailable: read variable: Nomad at http://x didn't answer in time", true},
		{"nomad unavailable: register job x: cancelled before Nomad at http://x answered", false},
		{"nomad unavailable: Nomad is unreachable at http://x (register job x): context deadline exceeded", false},
		{"the registry didn't answer in time", false},
		{"", false},
	} {
		if got := NomadTimedOut(tc.text); got != tc.want {
			t.Errorf("NomadTimedOut(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}
