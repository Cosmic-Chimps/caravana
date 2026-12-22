package service

import (
	"context"
	"time"
)

// keepTryingTiming is how keepTrying tries: each try has its own limit, the next comes pause later, and after
// total it gives up.
type keepTryingTiming struct{ try, pause, total time.Duration }

// defaultKeepTrying rides out a Nomad that stalls for a moment or restarts.
var defaultKeepTrying = keepTryingTiming{try: 10 * time.Second, pause: 5 * time.Second, total: 2 * time.Minute}

// keepTrying runs fn in the background until it succeeds: what puts right a write that may or may not have landed
// (mayHaveLanded). It stops with Start's context, and logs one warning when it gives up: what, attrs and the
// last error, none of which may hold a secret.
func (s *Service) keepTrying(what string, fn func(context.Context) error, attrs ...any) {
	t := s.keepTryingTiming
	s.backupWatcher.Go(func() {
		ctx, cancel := context.WithTimeout(s.background(), t.total)
		defer cancel()
		for {
			try, done := context.WithTimeout(ctx, t.try)
			err := fn(try)
			done()
			if err == nil {
				return
			}
			select {
			case <-ctx.Done():
				s.log.Warn(what, append(attrs, "error", err)...)
				return
			case <-time.After(t.pause):
			}
		}
	})
}

// SetKeepTryingForTests sets keepTrying's limit per try, its pause and when it gives up.
func (s *Service) SetKeepTryingForTests(try, pause, total time.Duration) {
	s.keepTryingTiming = keepTryingTiming{try, pause, total}
}
