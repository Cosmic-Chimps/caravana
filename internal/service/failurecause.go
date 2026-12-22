package service

import (
	"context"
	"errors"
	"strings"

	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/secrets"
)

// FailureCause says, in words, why a deploy never reached Nomad, from the error text the service
// stored. The texts come from the sentinel errors of deploy and registry, which every such message
// contains. "" means the cause isn't one of the known ones; the raw error is shown under the sentence
// either way. It is the one wording of the needs-you list's "didn't start" sentence, of the app's
// summary and of the Deployments tab.
func FailureCause(errText string) string {
	// The registry's message carries the image's name in front ("ghcr.io: x:1: image not
	// found"), so these look for the phrase, not the start of the text.
	switch msg := strings.ToLower(errText); {
	case RegistryRefused(errText):
		return "the registry refused the stored credentials"
	case strings.Contains(msg, "image not found"):
		return "the image wasn't found"
	case strings.Contains(msg, "registry unavailable"):
		return "the registry couldn't be reached"
	case NomadTimedOut(errText):
		return NomadTimedOutWords
	case strings.Contains(msg, "cancelled before nomad"):
		// A call its own context cancelled (deploy's cutShort). A deploy can't meet it, so it has no
		// sentence; it must never read "couldn't be reached" either.
		return ""
	case strings.Contains(msg, "nomad unavailable"):
		return "Nomad couldn't be reached"
	case strings.Contains(msg, "nomad rejected the job"):
		return "Nomad rejected the job"
	case ForeignJob(errText):
		return "a job with this name already exists in Nomad and caravana didn't create it"
	case strings.Contains(msg, "job conflict"):
		return "the Nomad job changed while deploying"
	}
	return ""
}

// NomadTimedOutWords is the fragment that says Nomad was reached but didn't answer within Caravana's own
// time limit. FailureCause and the console's refusals build their sentences from it, and so does every
// other place that words a stalled Nomad.
const NomadTimedOutWords = "Nomad didn't answer in time"

// NomadTimedOut says whether a stored or returned error is a Nomad call that Caravana's own time limit cut
// short: the words of deploy's cutShort ("<action>: Nomad at <addr> didn't answer in time"), which still wrap
// deploy.ErrNomadUnavailable, also inside the secret store's "secret store unavailable: nomad unavailable: ...".
// It matches the text, never errors.Is(err, context.DeadlineExceeded): a dial that timed out matches that too,
// but it is Nomad unreachable ("Nomad is unreachable at <addr> (<action>): ..."), a different cause with
// different words, and an error read back from storage has no chain to test. Call it on err.Error(). It is the
// one test for every place that words a stalled Nomad: use it, don't write a second.
func NomadTimedOut(errText string) bool {
	msg := strings.ToLower(errText)
	return strings.Contains(msg, "nomad unavailable") && strings.Contains(msg, "didn't answer in time")
}

// mayHaveLanded says whether a failed write may have been applied all the same, so that it is put right:
// Nomad didn't answer it in time, the request was cancelled (the owner closed the page) while it waited, or
// the connection broke after the call left (deploy.ErrMayHaveLanded).
func mayHaveLanded(err error) bool {
	return NomadTimedOut(err.Error()) || errors.Is(err, context.Canceled) || errors.Is(err, deploy.ErrMayHaveLanded)
}

// NomadNotReached says whether a Nomad error that isn't a stall (NomadTimedOut) holds no answer of Nomad's:
// Nomad is unreachable, or the call was cancelled before it answered. Any other error of a Nomad call is Nomad
// answering with an error. Call it on err.Error().
func NomadNotReached(errText string) bool {
	msg := strings.ToLower(errText)
	return strings.Contains(msg, "nomad is unreachable at") || strings.Contains(msg, "cancelled before nomad at")
}

// NomadCause is the cause an action's sentence ends with: the error's text without Caravana's own wrappers,
// which all stand before the last of the sentinels' words. It names the Nomad call and what Nomad or the network
// said, and no value: Nomad's answers name a variable's path, never its items.
func NomadCause(errText string) string {
	// gitStoreError puts Nomad's error in parentheses.
	if _, inner, ok := strings.Cut(errText, secrets.ErrUnavailable.Error()+" ("); ok {
		errText = strings.TrimSuffix(inner, ")")
	}
	for _, wrapper := range []error{deploy.ErrNomadUnavailable, deploy.ErrNomadRejected} {
		if _, cause, ok := strings.Cut(errText, wrapper.Error()+": "); ok {
			return cause
		}
	}
	return errText
}

// RegistryRefused says whether a stored deploy error is the registry turning down the credentials
// Caravana sent (deploy.ErrRegistryAuth), which every such message carries. A missing image with
// credentials sent ("... or the stored credentials for X can't read it") is another error, about the
// image.
func RegistryRefused(errText string) bool {
	return strings.Contains(strings.ToLower(errText), "refused the stored credentials")
}

// ForeignJob says whether a stored error is the job conflict where Nomad already runs a job of that
// name which caravana didn't create. The other job conflict ("changed while deploying") is a race;
// the two need different words, and different fixes.
func ForeignJob(errText string) bool {
	msg := strings.ToLower(errText)
	return strings.Contains(msg, "job conflict") && !strings.Contains(msg, "changed while deploying")
}
