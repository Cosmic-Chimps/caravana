package deploy

import (
	"errors"
	"net"

	"github.com/hashicorp/nomad/api"
)

// ErrMayHaveLanded marks the error of a write that left for Nomad and got no answer, as when the
// connection broke: Nomad may have taken it. Only a failed dial proves it didn't. A write Nomad didn't
// answer in time isn't always marked: service.NomadTimedOut finds it by its words.
var ErrMayHaveLanded = errors.New("nomad may have taken the call")

// Mark is err under its own words, in which errors.Is also finds mark.
func Mark(err, mark error) error { return &markedError{err, mark} }

type markedError struct{ err, mark error }

func (e *markedError) Error() string   { return e.err.Error() }
func (e *markedError) Unwrap() []error { return []error{e.err, e.mark} }

// sent is err, marked ErrMayHaveLanded when raw, the client's own error of a write, says the call
// left: it isn't an answer of Nomad's, and the connection was made.
func sent(err, raw error) error {
	var answer api.UnexpectedResponseError
	var op *net.OpError
	if err == nil || errors.As(raw, &answer) || errors.As(raw, &op) && op.Op == "dial" {
		return err
	}
	return Mark(err, ErrMayHaveLanded)
}
