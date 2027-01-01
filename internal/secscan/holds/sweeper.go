// Package holds holds the commit of a finding of the security scan that must not ship.
// The sweep of the scan calls it every 10 minutes.
package holds

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

const (
	// Batch is how many findings one pass works off; each queue has half of it.
	Batch = 20
	// lookTime bounds one finding, so that a call that hangs does not stop the others.
	lookTime = 4 * time.Second
)

// Store is the part of the findings store that the holds need.
type Store interface {
	HoldQueue(ctx context.Context, state string, limit int) ([]model.Finding, error)
	DecideHold(ctx context.Context, id bson.ObjectID, from, to string, mark *bson.ObjectID) (bool, error)
	LookedAtHold(ctx context.Context, id bson.ObjectID, state string, at time.Time) error
}

// Lines reads the release line of a project; release.ErrNotFound when it has none.
type Lines interface {
	Get(ctx context.Context, projectID bson.ObjectID) (*releasemodel.Line, error)
}

// Release sets the holds.
type Release interface {
	HoldOnce(ctx context.Context, projectID bson.ObjectID, in *release.SystemHold) (*releasemodel.Mark, error)
	Announce(ctx context.Context, projectID bson.ObjectID)
}

// Sweeper works off the findings that may have to hold their commit.
type Sweeper struct {
	Store   Store
	Lines   Lines
	GitHub  secscan.GitHub
	Release Release
	Now     func() time.Time
	Log     *zap.Logger
}

// Sweep holds what was decided before and judges what waits, up to Batch findings.
// failed counts those that an error left where they are.
func (s *Sweeper) Sweep(ctx context.Context) (failed int, err error) {
	holding, err := s.Store.HoldQueue(ctx, model.HoldHolding, Batch)
	if err != nil {
		return 0, err
	}
	pending, err := s.Store.HoldQueue(ctx, model.HoldPending, Batch)
	if err != nil {
		return 0, err
	}
	// Half each, so that neither queue can keep the other waiting; unused places move over.
	h := min(len(holding), max(Batch/2, Batch-len(pending)))
	for i := range holding[:h] {
		if !s.of(ctx, &holding[i], func(ctx context.Context, fd *model.Finding) bool { return s.hold(ctx, fd, true) }) {
			failed++
		}
	}
	for i := range pending[:min(len(pending), Batch-h)] {
		if !s.of(ctx, &pending[i], s.judge) {
			failed++
		}
	}
	return failed, nil
}

// of works a finding off in the context of its tenant; one without a tenant is left alone.
func (s *Sweeper) of(ctx context.Context, fd *model.Finding, work func(context.Context, *model.Finding) bool) bool {
	if fd.TenantID == "" {
		s.warn(ctx, fd, "no tenant")
		return false
	}
	return work(tenant.Set(ctx, fd.TenantID), fd)
}

// warn logs the finding and the kind of the failure only: an error of GitHub may quote
// the repo.
func (s *Sweeper) warn(ctx context.Context, fd *model.Finding, kind string) {
	logctx.L(ctx, s.Log).Warn("security finding: hold not worked off", zap.String("finding", fd.ID.Hex()), zap.String("failure", kind))
}

// stays notes a look that leaves the finding in its queue.
func (s *Sweeper) stays(ctx context.Context, fd *model.Finding, state string) bool {
	if err := s.Store.LookedAtHold(ctx, fd.ID, state, s.Now()); err != nil {
		s.warn(ctx, fd, "store")
		return false
	}
	return true
}
