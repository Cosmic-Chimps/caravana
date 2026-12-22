package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/nomadjob"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Restoring from a place (feature 052, plan D11). A backup is in its own
// destination and in each copy that succeeded and that retention hasn't deleted.
// A restore reads from one of these places.

// BackupUnreachableError is a restore that didn't find its backup and couldn't
// ask every place it may be in: Missing are the destinations that say it isn't
// there, Unreachable those that couldn't be reached. It is not an error of
// Nomad's.
type BackupUnreachableError struct{ Missing, Unreachable []string }

func (e *BackupUnreachableError) Error() string {
	return e.Words(func(name string) string { return name })
}

// Words is the error's sentence with each destination's name as mark returns it,
// the missing ones first and then the unreachable ones.
func (e *BackupUnreachableError) Words(mark func(string) string) string {
	unreachable := joined(markedNames(e.Unreachable, mark), "and")
	if len(e.Missing) == 0 {
		return "None of the backup's places could be reached (" + unreachable +
			"), so nothing was restored. Try again in a moment."
	}
	return "The backup isn't in " + joined(markedNames(e.Missing, mark), "or") + " any more, and " +
		unreachable + " couldn't be reached, so nothing was restored. Try again in a moment."
}

// markedNames is names, each as mark returns it.
func markedNames(names []string, mark func(string) string) []string {
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = mark(name)
	}
	return out
}

// joined lists words as a sentence does: "a", "a or b", "a, b or c".
func joined(words []string, last string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " " + last + " " + words[len(words)-1]
}

// ErrBackupMissing means the backup is in none of its places any more: every
// place that could be asked says the object is gone.
var ErrBackupMissing = errors.New("the backup is in none of its places any more")

// BackupMissingError is ErrBackupMissing with the destinations that say so.
type BackupMissingError struct{ Places []string }

func (e *BackupMissingError) Error() string {
	return ErrBackupMissing.Error() + ": it isn't in " + joined(e.Places, "or") + " any more"
}

func (e *BackupMissingError) Unwrap() error { return ErrBackupMissing }

// Words is the console's sentence, with each destination's name as mark returns it.
func (e *BackupMissingError) Words(mark func(string) string) string {
	return "The backup isn't in " + joined(markedNames(e.Places, mark), "or") + " any more, so nothing was restored."
}

// restorePlace is one place a backup is: the destination's name and the object's
// path in it.
type restorePlace struct {
	Destination string
	Object      string
}

// restorePlaces lists the places that hold b, in the order a restore tries them:
// its own destination (own, unless retention deleted it there), then each copy
// that succeeded and is still there, in the order of the policy's copyTo (a copy
// the policy no longer names after the rest, in the order they were made).
func restorePlaces(b store.BackupRecord, own string, policy []string) []restorePlace {
	var out []restorePlace
	if !b.Expired && own != "" {
		out = append(out, restorePlace{Destination: own, Object: b.Object})
	}
	var copies []store.BackupCopy
	for _, c := range b.Copies {
		if c.Status == store.CopySucceeded && !c.Expired && c.Destination != own {
			copies = append(copies, c)
		}
	}
	rank := func(name string) int {
		if i := slices.Index(policy, name); i >= 0 {
			return i
		}
		return len(policy)
	}
	slices.SortStableFunc(copies, func(x, y store.BackupCopy) int { return rank(x.Destination) - rank(y.Destination) })
	for _, c := range copies {
		out = append(out, restorePlace{Destination: c.Destination, Object: c.Object})
	}
	return out
}

// namesOf lists the places' destinations, "main or offsite".
func namesOf(places []restorePlace) string {
	names := make([]string, len(places))
	for i, p := range places {
		names[i] = p.Destination
	}
	return joined(names, "or")
}

// chooseRestorePlace picks the place a restore of b reads from. from names it
// (a *app.FieldError on "from" when the backup isn't there). Without from, one
// place is the answer; with more, a check job asks each in order which still
// holds the object, and the places it finds missing are marked expired. The
// errors include ErrBackupMissing, a store.ErrNotFound for a backup in no place
// at all, and ErrNoBackupDestination when the destination to read from was removed.
func (s *Service) chooseRestorePlace(ctx context.Context, appID string, b store.BackupRecord, svc app.Service, from string) (restorePlace, deploy.BackupDestination, error) {
	own := b.Destination
	if own == "" {
		// A record from before destinations had names: where the policy sends backups now.
		var err error
		if own, _, err = s.backupPlaces(ctx, appID, *svc.Backup); err != nil {
			return restorePlace{}, deploy.BackupDestination{}, err
		}
	}
	places := restorePlaces(b, own, svc.Backup.CopyTo)
	if len(places) == 0 {
		return restorePlace{}, deploy.BackupDestination{}, fmt.Errorf("backup %s can't be restored: it was deleted by retention: %w", b.ID, store.ErrNotFound)
	}

	chosen := places[0]
	if from != "" {
		i := slices.IndexFunc(places, func(p restorePlace) bool { return p.Destination == from })
		if i < 0 {
			return restorePlace{}, deploy.BackupDestination{}, app.NewFieldError("from", "this backup has no copy in %q; it is in %s", from, namesOf(places))
		}
		chosen = places[i]
	} else if len(places) > 1 {
		var err error
		if chosen, err = s.locateBackup(ctx, appID, b, own, places); err != nil {
			return restorePlace{}, deploy.BackupDestination{}, err
		}
	}
	dest, ok, err := s.destinationNamed(ctx, chosen.Destination)
	if err != nil {
		return restorePlace{}, deploy.BackupDestination{}, err
	}
	if !ok {
		return restorePlace{}, deploy.BackupDestination{}, fmt.Errorf("%w: %q was removed", ErrNoBackupDestination, chosen.Destination)
	}
	return chosen, dest, nil
}

// locateBackup asks, with a check job, which of the places still holds the
// backup, in order, and returns the first that does. A place that says the object
// isn't there is marked expired in its record. Places whose destination was
// removed can't be asked and are left out.
func (s *Service) locateBackup(ctx context.Context, appID string, b store.BackupRecord, own string, places []restorePlace) (restorePlace, error) {
	var asked []restorePlace
	var checks []deploy.CheckPlace
	for _, p := range places {
		dest, ok, err := s.destinationNamed(ctx, p.Destination)
		if err != nil {
			return restorePlace{}, err
		}
		if ok {
			asked = append(asked, p)
			checks = append(checks, deploy.CheckPlace{Dest: dest, Path: p.Object})
		}
	}
	switch len(asked) {
	case 0:
		return restorePlace{}, fmt.Errorf("%w: %s was removed", ErrNoBackupDestination, namesOf(places))
	case 1:
		return asked[0], nil
	}
	res, err := s.checkPlaces(ctx, nomadjob.CheckModeLocate, checks)
	if err != nil {
		return restorePlace{}, err
	}
	for _, n := range res.Missing {
		p := asked[n-1]
		if p.Destination == own {
			err = s.store.ExpireBackups(ctx, appID, []string{b.ID})
		} else {
			err = s.store.ExpireBackupCopies(ctx, appID, p.Destination, []string{b.ID})
		}
		if err != nil {
			s.log.Warn("mark a backup missing from a destination", "app", appID, "backup", b.ID, "destination", p.Destination, "error", err)
		}
	}
	if len(res.Missing) > 0 {
		s.backupsChanged(appID)
	}
	if res.Found > 0 {
		return asked[res.Found-1], nil
	}
	if len(res.Unreachable) > 0 {
		names := func(places []int) []string {
			out := make([]string, len(places))
			for i, n := range places {
				out[i] = asked[n-1].Destination
			}
			return out
		}
		return restorePlace{}, &BackupUnreachableError{Missing: names(res.Missing), Unreachable: names(res.Unreachable)}
	}
	gone := make([]string, len(asked))
	for i, p := range asked {
		gone[i] = p.Destination
	}
	return restorePlace{}, &BackupMissingError{Places: gone}
}

// checkAnswerMargin is the time a request that runs a check job has, beside the
// check, for the store and the page it answers with.
const checkAnswerMargin = 10 * time.Second

// DestinationTestAnswerWithin is the longest TestBackupDestination's request
// takes to answer: what it asks Nomad before the check (the destination's key),
// the check, and the store and the page. The handlers extend their write
// deadline to it.
func (s *Service) DestinationTestAnswerWithin() time.Duration {
	return s.nomadReadLimit + s.deployer.CheckAnswerWithin() + checkAnswerMargin
}

// RestoreAnswerWithin is the longest Restore's request takes to answer: the
// budget of its start, what it waited for Nomad before that included, the check
// that looks for the backup, and the store and the page.
func (s *Service) RestoreAnswerWithin() time.Duration {
	return s.budget + s.deployer.CheckAnswerWithin() + checkAnswerMargin
}

// checkPlaces runs a check job, and has it removed in the background however it
// ended, so that no answer waits for that. After a Nomad that didn't answer, the
// request has no Nomad time left.
func (s *Service) checkPlaces(ctx context.Context, mode string, places []deploy.CheckPlace) (deploy.CheckResult, error) {
	res, err := s.deployer.CheckBackupPlaces(ctx, mode, places)
	if res.ID != "" {
		s.removeCheck(res.ID)
	}
	if err != nil && NomadTimedOut(err.Error()) {
		deploy.SpendReadLimit(ctx)
	}
	return res, err
}

// removeCheck removes the check job id and its variable: one try that a stopping
// Caravana waits for, then keepTrying.
func (s *Service) removeCheck(id string) {
	remove := func(ctx context.Context) error { return s.deployer.RemoveCheck(ctx, id) }
	s.backupWatcher.Go(func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.keepTryingTiming.try)
		defer cancel()
		if remove(ctx) != nil {
			s.keepTrying("couldn't remove a finished backup check job and its variable", remove, "check", id)
		}
	})
}

// TestBackupDestination checks the destination called name from the servers: a
// check job lists its folder, writes a small object and deletes it. The outcome
// is kept on the destination and returned; a destination that didn't pass is an
// outcome, not an error. An unknown name is ErrDestinationNotFound, and Nomad
// failing to run the check is Nomad's error.
func (s *Service) TestBackupDestination(ctx context.Context, name string) (store.DestinationTest, error) {
	d, err := s.store.GetBackupDestinationNamed(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return store.DestinationTest{}, fmt.Errorf("%w: %q", ErrDestinationNotFound, name)
	}
	if err != nil {
		return store.DestinationTest{}, err
	}
	dest, err := s.withSecret(ctx, d)
	if err != nil {
		return store.DestinationTest{}, err
	}
	res, err := s.checkPlaces(ctx, nomadjob.CheckModeTest, []deploy.CheckPlace{{Dest: dest, Path: deploy.DestinationBase(dest)}})
	if err != nil {
		return store.DestinationTest{}, err
	}
	out := store.DestinationTest{OK: res.OK, TestedAt: time.Now().UTC()}
	switch {
	case res.OK:
		out.Message = "listed, wrote and removed a test object"
	case res.Failed != "":
		out.Message = "could not " + res.Failed + ": " + res.Message
	default:
		out.Message = "could not run the check: " + res.Message
	}
	// An empty key (its variable is gone) would put "***" between every letter.
	if dest.SecretAccessKey != "" {
		out.Message = strings.ReplaceAll(out.Message, dest.SecretAccessKey, "***")
	}
	if err := s.store.SaveBackupDestinationTest(ctx, name, out); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.DestinationTest{}, fmt.Errorf("%w: %q", ErrDestinationNotFound, name)
		}
		return store.DestinationTest{}, err
	}
	s.noteSetting(ctx, audit.ActionTested, namedResource(audit.KindBackupDestination, name, name), nil)
	return out, nil
}
