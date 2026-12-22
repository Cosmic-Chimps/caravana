package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/cosmic-chimps/caravana/internal/app"
	"github.com/cosmic-chimps/caravana/internal/audit"
	"github.com/cosmic-chimps/caravana/internal/deploy"
	"github.com/cosmic-chimps/caravana/internal/store"
)

// Server labels (feature 042). The owner's labels for a server are stored with its row and written to
// its Nomad node as dynamic node metadata, beside the server's name; a service's placement rules read
// them as constraints and affinities. Nomad's metadata is what the scheduler sees, so Caravana keeps it
// equal to the row: at every save, when a server becomes ready, at start and every labelReconcileGap.

// defaultLabelReconcileGap is how often every server's node metadata is read and made to match its row.
const defaultLabelReconcileGap = 5 * time.Minute

// labelReconcileMargin is what the reconcile gives one server beyond the wait for Nomad to show its new
// metadata, for the reads and the write: a stalled Nomad mustn't keep labelMu for ever.
const labelReconcileMargin = 15 * time.Second

// SetLabelReconcileGap sets how often the node metadata is compared with the stored labels (5 minutes
// by default). Call it before Start; a value that isn't positive keeps the default.
func (s *Service) SetLabelReconcileGap(d time.Duration) {
	if d > 0 {
		s.labelGap = d
	}
}

// labelLockWait is how long a save waits for labelMu before it leaves the write to the reconcile: the
// reconcile holds it while it asks Nomad.
const labelLockWait = 2 * time.Second

// SetServerLabels replaces a managed server's labels with these and writes them to its Nomad node. The
// names and values are checked first (a field error on labels or labels.<name>). The labels are stored
// before Nomad is asked, so whatever Nomad does they stay, for the reconcile to apply. A write Nomad's
// servers haven't shown yet after 15 seconds is no failure (deploy.ErrLabelsPending), and neither is a
// Nomad that doesn't answer or can't be reached, or one the reconcile is busy asking: the view says
// LabelsApplied is false. A Nomad that answers with an error (a token without node:write) is the error.
//
// An unknown name, or a Nomad node Caravana doesn't manage, is ErrServerNotFound; a server that hasn't
// joined is ErrServerNotReady.
func (s *Service) SetServerLabels(ctx context.Context, name string, labels map[string]string) (ServerView, error) {
	if err := app.CheckLabels(labels, "labels"); err != nil {
		return ServerView{}, err
	}
	row, err := s.store.ServerByName(ctx, name)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return ServerView{}, &RefusalError{Field: "name", Err: ErrServerNotFound}
	case err != nil:
		return ServerView{}, fmt.Errorf("set server labels: %w", err)
	case row.State == store.ServerWaiting:
		return ServerView{}, ErrServerNotReady
	}
	if err := s.store.SetServerLabels(ctx, row.Index, labels); err != nil {
		return ServerView{}, fmt.Errorf("set server labels: %w", err)
	}
	changes := audit.Diff(map[string]any{"labels": row.Labels}, map[string]any{"labels": labels})
	if len(changes) > 0 {
		s.noteSetting(ctx, audit.ActionUpdated, serverResource(row.ID, row.Name), nil, changes...)
	} else {
		s.noChange(ctx)
	}
	applyErr := s.applySavedLabels(ctx, row.Index)

	s.publish(Change{What: ChangeServers})
	if applyErr != nil && !labelsPending(applyErr) {
		return ServerView{}, applyErr
	}
	return s.Server(ctx, name)
}

// applySavedLabels writes a server's stored labels to its node after a save. The row is read again under
// labelMu, so of two saves the later row wins and the reconcile never writes over it with an older one.
// When the lock isn't free in time, a reconcile is asked for and the labels are pending.
func (s *Service) applySavedLabels(ctx context.Context, index int) error {
	if !lockWithin(ctx, &s.labelMu, labelLockWait) {
		s.reconcileLabelsSoon()
		return deploy.ErrLabelsPending
	}
	defer s.labelMu.Unlock()
	row, err := s.store.ServerByIndex(ctx, index)
	if err != nil {
		return fmt.Errorf("set server labels: %w", err)
	}
	return s.applyLabels(ctx, row)
}

// labelsPending says a failed write of saved labels leaves them for the reconcile without a word to the
// owner: Nomad hasn't shown them yet, has no node up to take them, didn't answer or wasn't reached.
func labelsPending(err error) bool {
	return errors.Is(err, deploy.ErrLabelsPending) || errors.Is(err, errNoNode) ||
		mayHaveLanded(err) || NomadNotReached(err.Error())
}

// errNoNode says the server has no Nomad node that is up: nothing to write now; the reconcile writes the
// labels when the node is there.
var errNoNode = errors.New("the server has no Nomad node that is up")

// applyLabels writes the row's name and labels to its node. The caller holds labelMu.
func (s *Service) applyLabels(ctx context.Context, row store.Server) error {
	nodes, err := s.deployer.Nodes(ctx)
	if err != nil {
		return err
	}
	node := nodeOf(nodes, row.Index)
	if node == nil || node.Down() {
		return errNoNode
	}
	return s.deployer.SetNodeLabels(ctx, node.ID, row.Name, row.Labels)
}

// reconcileNodeLabels makes the metadata of every managed server's node what its row says: the name and
// the labels, with no other label. A node that is down or that Nomad doesn't list is left for the next
// pass. Failures are logged, never fatal: a Nomad that is down, or a token without node:write, is not a
// reason to stop anything else.
func (s *Service) reconcileNodeLabels(ctx context.Context) {
	rows, err := s.store.ListServers(ctx)
	if err != nil {
		s.log.Warn("reconcile server labels: list servers", "error", err)
		return
	}
	for _, r := range rows {
		if r.State != store.ServerReady || r.Name == "" {
			continue
		}
		one, cancel := context.WithTimeout(ctx, s.deployer.Timing.LabelWaitOrDefault()+labelReconcileMargin)
		err := s.reconcileServerLabels(one, r.Index)
		cancel()
		if err != nil && ctx.Err() == nil {
			s.log.Warn("reconcile server labels", "server", r.Name, "error", err)
		}
	}
}

// reconcileServerLabels is reconcileNodeLabels for one server, read again under labelMu so it never
// writes what a save has just replaced.
func (s *Service) reconcileServerLabels(ctx context.Context, index int) error {
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	row, err := s.store.ServerByIndex(ctx, index)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil // removed since the list was read
		}
		return err
	}
	nodes, err := s.deployer.Nodes(ctx)
	if err != nil {
		return err
	}
	node := nodeOf(nodes, row.Index)
	if node == nil || node.Down() {
		return nil
	}
	server, labels, err := s.deployer.FreshNodeLabels(ctx, node.ID)
	if err != nil {
		return err
	}
	if server == row.Name && maps.Equal(labels, row.Labels) {
		return nil
	}
	if err := s.deployer.SetNodeLabels(ctx, node.ID, row.Name, row.Labels); err != nil && !errors.Is(err, deploy.ErrLabelsPending) {
		return err
	}
	return nil
}

// reconcileLabelsSoon starts one reconcile in the background, for a server that just became ready.
func (s *Service) reconcileLabelsSoon() {
	s.watchers.Add(1)
	go func() {
		defer s.watchers.Done()
		ctx, cancel := context.WithTimeout(s.background(), time.Minute)
		defer cancel()
		s.reconcileNodeLabels(ctx)
	}()
}

// runLabelReconcile reconciles once at start and then every gap, until ctx ends.
func (s *Service) runLabelReconcile(ctx context.Context, gap time.Duration) {
	t := time.NewTicker(gap)
	defer t.Stop()
	for {
		s.reconcileNodeLabels(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// labelsApplied says the node's metadata holds the row's name and exactly its labels, as Nomad's servers
// show it now (the cached record: at most ten minutes old, fresh after a write).
func (s *Service) labelsApplied(ctx context.Context, r store.Server, node *deploy.Node) bool {
	if node == nil || node.Down() {
		return false
	}
	server, labels, err := s.deployer.NodeLabels(ctx, node.ID)
	return err == nil && server == r.Name && maps.Equal(labels, r.Labels)
}
