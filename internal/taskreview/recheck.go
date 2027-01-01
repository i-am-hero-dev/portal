package taskreview

import (
	"context"
	"errors"
	"fmt"

	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// recheckPerRun bounds the model calls of one sweep, so a PRD rewrite in a
// project with many tasks spreads over several runs instead of one long one.
const recheckPerRun = 10

// Rechecker takes a second look at open reviewed tasks after their project's
// PRD changed. It only proposes: it writes what the new PRD would say next to
// the verdict and never moves a task, so the owner decides what to park.
type Rechecker struct {
	Reviewer *Reviewer
	Store    SweepStore
}

// Run checks every project with open reviewed tasks and returns how many
// proposals it made. A failure on one project is logged and does not stop the
// others; it is tried again on the next run.
func (c *Rechecker) Run(ctx context.Context) (int, error) {
	refs, err := c.Store.PRDReviewedProjects(ctx)
	if err != nil {
		return 0, err
	}
	made := 0
	for _, ref := range refs {
		n, perr := c.project(ctx, ref)
		made += n
		if perr != nil {
			logctx.L(ctx, c.Reviewer.Log).Warn("PRD recheck of a project failed", zap.String("project", ref.ProjectID.Hex()), zap.Error(perr))
		}
	}
	return made, nil
}

// project rechecks the stale tasks of one project, up to the per-run and the
// tenant's daily cap.
func (c *Rechecker) project(ctx context.Context, ref taskmodel.PRDReviewProject) (int, error) {
	ctx = actor.Set(tenant.Set(ctx, ref.TenantID), actor.Actor{ID: "task-review", Type: actor.TypeSystem, Name: "task review"})
	proj, err := c.Reviewer.Projects.FindByID(ctx, ref.ProjectID)
	if err != nil {
		return 0, fmt.Errorf("load project: %w", err)
	}
	if proj.PRDUpdatedAt == nil || proj.PRD == "" {
		return 0, nil
	}
	tasks, err := c.Store.StalePRDReviews(ctx, ref.ProjectID, *proj.PRDUpdatedAt, recheckPerRun)
	if err != nil {
		return 0, err
	}
	made := 0
	for _, t := range tasks {
		ok, rerr := c.Reviewer.Budget.Reserve(ctx, utc.Now(), DailyLimit, RecheckHolder(t.ID.Hex(), *proj.PRDUpdatedAt))
		if rerr != nil {
			return made, fmt.Errorf("reserve a review slot: %w", rerr)
		}
		if !ok {
			break // the day is full: the rest waits for tomorrow's run
		}
		if err = c.one(ctx, proj, t); err != nil {
			return made, err
		}
		made++
	}
	return made, nil
}

// one asks the model about one task under the new PRD and stores the answer.
// The model's rewrite of a "partly" is not kept: a proposal says only what and
// why, and the owner can ask for a fresh look by saving the PRD again.
func (c *Rechecker) one(ctx context.Context, proj *projectmodel.Project, t *taskmodel.Task) error {
	p := &taskmodel.PRDProposal{At: utc.Now(), PRDAt: *proj.PRDUpdatedAt}
	v, err := c.Reviewer.ask(ctx, t, Prompt(proj, t))
	var app *temporal.ApplicationError
	switch {
	case errors.As(err, &app) && app.Type() == "InvalidAnswer":
		// Asking again would spend the same calls on the same text: mark the
		// task as looked at, so it waits for the next PRD change.
		p.State, p.Reason = taskmodel.PRDReviewUnavailable, "the second look gave no usable answer"
	case err != nil:
		c.Reviewer.giveBack(ctx, RecheckHolder(t.ID.Hex(), *proj.PRDUpdatedAt), err)
		return err // the model is down: the next run tries again
	default:
		p.State, p.Reason = v.State, v.Reason
	}
	_, err = c.Store.ProposePRDReview(ctx, t.ID, t.PRDReview.Gen, p)
	return err
}
