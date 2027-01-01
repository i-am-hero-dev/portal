package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// replacedBy is why an attempt ended whose commit is not the newest any more.
const replacedBy = "a newer commit replaced this one, or its pull request conflicts with its base"

// errNotStopped: a review of a replaced commit may still run, so no other one starts.
// The caller tries again.
var errNotStopped = errors.New("the review of a replaced commit is not stopped yet")

// Stopper ends the reviews of replaced commits. It does so itself, before the review of
// the newer commit starts or waits, and does not leave it to the workflow of the old one.
type Stopper struct {
	Records interface {
		ByTask
		// AtWork lists the stale records of the task whose reviewer may still be at work,
		// all of them: ByTask leaves out the old ones.
		AtWork(ctx context.Context, taskID bson.ObjectID) ([]Record, error)
		// Drop makes a record that still waits stale.
		Drop(ctx context.Context, id bson.ObjectID) error
	}
	Deliveries delivery.Storage
	Codex      *Codex
	Reviewer   *Reviewer
	// Wake has the workflow of a stopped review look now. A look that was under way during
	// the stop may have started the run after it: this one stops that run.
	Wake func(ctx context.Context, id bson.ObjectID) error
	Log  *zap.Logger
}

// Stop ends every review of the task that is stale and still runs. An attempt that is
// ended already is left alone, so a repeat stops only what an earlier try did not.
func (s *Stopper) Stop(ctx context.Context, taskID bson.ObjectID) error {
	all, err := s.Records.AtWork(ctx, taskID)
	if err != nil {
		return fmt.Errorf("%w: %w", errNotStopped, err)
	}
	var failed error
	for i := range all {
		r := &all[i]
		if !r.stopping() {
			continue
		}
		if serr := s.stop(ctx, r); serr != nil {
			failed = errors.Join(failed, fmt.Errorf("%w: %s: %w", errNotStopped, r.ShortSHA(), serr))
			continue
		}
		if werr := s.Wake(ctx, r.ID); werr != nil {
			logctx.L(ctx, s.Log).Warn("wake a replaced review", zap.String("reaction", r.ID.Hex()), zap.Error(werr))
		}
	}
	return failed
}

func (s *Stopper) stop(ctx context.Context, r *Record) error {
	if r.Review == tasktier.ReviewCodex {
		_, err := s.Codex.over(ctx, r)
		return err
	}
	return s.Reviewer.over(ctx, r)
}

// stopping: a newer commit replaced this one, and its reviewer may still be at work.
func (r *Record) stopping() bool {
	a := r.Last()
	return r.Stale && r.State == StateRequested && a != nil && a.Problem == ""
}

// stoppedEarly: the review was replaced while its reviewer was being started. The stop may
// have come before there was a run to stop, so whoever started it looks once more.
func (r *Record) stoppedEarly() bool {
	return r.Stale && r.State == StateRequested && r.Last() != nil
}

// over stops the run of a replaced record. The run is first: the end of the attempt says
// that nothing is left to stop.
func (v *Reviewer) over(ctx context.Context, r *Record) error {
	a := r.Last()
	if err := v.Runs.Stop(ctx, r.TenantID, a.RunID, replacedBy); err != nil {
		return fmt.Errorf("stop the review run: %w", err)
	}
	if _, err := v.Records.EndAttempt(ctx, r.ID, a.RunID, replacedBy); err != nil {
		return err
	}
	return v.Seats.Leave(ctx, r, a)
}

// HeadsReplaced ends the reviews that wait or run at earlier last commits of the task's
// pull requests prs. It is called when the newer commit arrives, before its tier is read
// or its hand-over is waited for. A commit that is the last one of another open pull
// request, or was pushed to the default branch, keeps its review. A review that has its
// verdict is left to the plan.
func (s *Stopper) HeadsReplaced(ctx context.Context, taskID bson.ObjectID, repo string, prs []int) error {
	ctx = asReviewer(ctx, tenant.Get(ctx))
	rec, err := s.Deliveries.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	all, err := s.Records.ByTask(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load the reviews: %w", err)
	}
	heads := openAt(rec, repo)
	for i := range all {
		r := &all[i]
		if r.Stale || r.State != StateRequested || r.ForRelease || r.Pushed || !strings.EqualFold(r.Repo, repo) || len(heads[r.SHA]) > 0 || !wasHead(rec, repo, prs, r.SHA) {
			continue
		}
		if err = s.Records.Drop(ctx, r.ID); err != nil {
			return fmt.Errorf("retire the review of %s: %w", r.ShortSHA(), err)
		}
	}
	return s.Stop(ctx, taskID)
}

// wasHead: sha was the last commit of one of the pull requests before.
func wasHead(rec *deliverymodel.Delivery, repo string, prs []int, sha string) bool {
	return slices.ContainsFunc(rec.PRs, func(pr deliverymodel.PR) bool {
		return strings.EqualFold(pr.Repo, repo) && slices.Contains(prs, pr.Number) && slices.Contains(pr.OldHeads, sha)
	})
}

// retire makes the records of the repo's other commits stale and ends their reviews. An
// error means that one may still run: the plan is tried again before it starts another.
func (p *Planner) retire(ctx context.Context, taskID bson.ObjectID, repo string, keep []string) error {
	if err := p.Store.Retire(ctx, taskID, repo, keep); err != nil {
		return fmt.Errorf("%w: %w", errNotStopped, err)
	}
	if p.Stop == nil {
		return nil
	}
	return p.Stop(ctx, taskID)
}
