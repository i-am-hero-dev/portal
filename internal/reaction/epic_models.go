package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// codexModel stands for every model of a Codex session.
const codexModel = "codex"

// Walkers are the models that a runner can check a whole epic with, the preferred one
// first. Codex is not one of them: its session works on the machine itself and could read
// the repository, which the walk forbids.
var Walkers = slices.Clone(reviewers)

// Independent picks the first of Walkers whose family did none of the work, not even as
// a helper; "" = nobody is left.
func Independent(worked []string) string {
	for _, w := range Walkers {
		if !slices.ContainsFunc(worked, func(m string) bool { return vendorFamily(m) == vendorFamily(w) }) {
			return w
		}
	}
	return ""
}

// vendorFamily is family, with one name for all models that Codex runs on.
func vendorFamily(m string) string {
	if l := strings.ToLower(m); strings.Contains(l, "gpt") || strings.Contains(l, codexModel) {
		return codexModel
	}
	return family(m)
}

// EpicModels tells which models had a hand in the tasks of an epic. All fields are required.
type EpicModels struct {
	Opinion *SecondOpinion
	Records interface {
		ByTask(ctx context.Context, taskID bson.ObjectID) ([]Record, error)
	}
	Deliveries interface {
		ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]deliverymodel.Delivery, error)
	}
	Runs interface {
		Get(ctx context.Context, tenantID string, id bson.ObjectID) (*runnermodel.Run, error)
	}
}

// Worked names the models that wrote a commit of the tasks or gave an ok on one of them.
// ErrAuthorUnknown, with the task: one of them cannot be named.
func (e *EpicModels) Worked(ctx context.Context, tasks []*taskmodel.Task) ([]string, error) {
	ids := make([]bson.ObjectID, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	recs, err := e.Deliveries.ByTasks(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load the commits: %w", err)
	}
	var out []string
	for _, t := range tasks {
		wrote, err := e.wrote(ctx, t, recs)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", t.Key, err)
		}
		accepted, err := e.accepted(ctx, t)
		if err != nil {
			return nil, fmt.Errorf("the ok on %s: %w", t.Key, err)
		}
		for _, m := range slices.Concat(wrote, accepted) {
			out = addModel(out, m)
		}
	}
	return out, nil
}

// wrote are the authors of what the task brought to a default branch, helpers included.
func (e *EpicModels) wrote(ctx context.Context, t *taskmodel.Task, recs []deliverymodel.Delivery) ([]string, error) {
	i := slices.IndexFunc(recs, func(d deliverymodel.Delivery) bool { return d.TaskID == t.ID }) //nolint:gocritic // one per task
	if i < 0 {
		return nil, nil
	}
	var out []string
	for _, c := range recs[i].OwnWork() {
		if c.SHA == "" {
			return nil, ErrAuthorUnknown
		}
		commit, err := e.Opinion.Commits.Find(ctx, t.TenantID, c.Repo, c.SHA)
		if err != nil {
			return nil, fmt.Errorf("find the commit %s: %w", c.SHA, err)
		}
		a, err := e.Opinion.Workers.Authors(ctx, &Record{TaskID: t.ID, CreatedAt: t.UpdatedAt, CommittedAt: commit.madeAt()})
		if err != nil {
			return nil, err
		}
		for _, m := range slices.Concat(a.Main, a.Helpers) {
			out = addModel(out, m)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	worked, err := e.Opinion.codexWorked(ctx, t)
	if worked {
		out = addModel(out, codexModel)
	}
	return out, err
}

// accepted are the models of every ok on the task, also of one that no longer counts.
func (e *EpicModels) accepted(ctx context.Context, t *taskmodel.Task) ([]string, error) {
	recs, err := e.Records.ByTask(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("load the automatic reviews: %w", err)
	}
	var out []string
	for i := range recs {
		if a := recs[i].Last(); a != nil && recs[i].State == StateOK {
			out = addModel(out, a.Model)
		}
	}
	comments, err := e.Opinion.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("load the comments: %w", err)
	}
	for _, c := range comments {
		if c.Review == nil || c.Review.Verdict != taskmodel.ReviewOK || c.AuthorType != string(actor.TypeAgent) {
			continue
		}
		m, err := e.reviewer(ctx, t, c)
		if err != nil {
			return nil, err
		}
		if m == "" {
			return nil, ErrAuthorUnknown
		}
		out = addModel(out, m)
	}
	return out, nil
}

// reviewer is the model that wrote the review c, "" when it is not known.
func (e *EpicModels) reviewer(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment) (string, error) {
	_, session, _ := strings.Cut(c.AuthorID, "#")
	if strings.HasPrefix(session, "codex-") {
		return codexModel, nil
	}
	if runID, hosted := runnermodel.CommitReviewerRun(session); hosted {
		// Any caller can name itself so: only a review run of this task counts.
		r, err := e.Runs.Get(ctx, t.TenantID, runID)
		if errors.Is(err, runner.ErrRunNotFound) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("load the run of the review: %w", err)
		}
		if r.TaskID == t.ID && r.CommitReview != nil {
			return r.CommitReview.Model, nil
		}
		return "", nil
	}
	return e.Opinion.modelOf(ctx, c)
}
