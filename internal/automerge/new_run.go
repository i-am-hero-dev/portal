package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"iamhero.dev/internal/delivery"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// GitHub runs a job again on the commit of its first try. For a pull request that is the
// merge with the base branch as it was then, workflow file included. So a check that a
// label starts gets its second run by the label: a new run, on the merge as it is now.

// byHand is what a person does to have the check run once more.
func byHand(label string) string {
	if label == "" {
		return "run it again on GitHub"
	}
	return "take the label " + label + " off the pull request and put it on again"
}

// newRun puts the label of try on anew. Under the lease of the label all is read again: a
// push takes the label off, another look or a person may have started the run.
func (a *Activity) newRun(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, try *model.Rerun, reviews string) (stop *Decision, err error) {
	stop = &Decision{Action: ActionWait, Reason: ciLookWait} // while another has the label
	_, err = a.withLabel(ctx, t, in.Repo, in.PR, func(ctx context.Context, lease bson.ObjectID) (err error) {
		stop, err = a.newRunLocked(ctx, repo, in, t, try, reviews, lease)
		return err
	})
	return stop, err
}

func (a *Activity) newRunLocked(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, try *model.Rerun, reviews string, lease bson.ObjectID) (*Decision, error) {
	stop, err := a.beforeNewRun(ctx, repo, in, t, try, reviews, lease)
	if stop != nil {
		return stop, err
	}
	// Only a label that is added starts a run. One that is not there is no error.
	if err = repo.Unlabel(ctx, in.PR, try.Label); err != nil {
		if errors.Is(err, ErrLabelRefused) {
			return nil, fmt.Errorf("%w: %w", ErrRerunRefused, err)
		}
		return nil, fmt.Errorf("%w: take the label off: %w", ErrRerunNotAsked, err)
	}
	// The last look before the run.
	if stop, err = a.beforeNewRun(ctx, repo, in, t, try, reviews, lease); stop != nil {
		return stop, err
	}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err == nil {
		err = a.markCritical(ctx, repo, in.PR, t.ID, &pr, try.Label)
	}
	if err != nil { // the new run would wait for the wrong runner
		return nil, fmt.Errorf("%w: %w", ErrRerunNotAsked, err)
	}
	switch err = repo.Label(ctx, in.PR, try.Label); {
	case errors.Is(err, ErrLabelRefused):
		return nil, fmt.Errorf("%w: %w", ErrRerunRefused, err)
	case errors.Is(err, ErrLabelNotAsked):
		return nil, fmt.Errorf("%w: %w", ErrRerunNotAsked, err)
	}
	return nil, err
}

// beforeNewRun says what keeps the new run back now, nil = nothing: also a run that is
// there already, by a call whose answer was lost or by a person. An error always comes with
// a stop. The head is recorded here, so that the cleanup after a late push event leaves its
// label.
func (a *Activity) beforeNewRun(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, try *model.Rerun, reviews string, lease bson.ObjectID) (stop *Decision, err error) {
	runs, err := repo.WorkflowRuns(ctx, in.SHA)
	if err != nil {
		return &Decision{}, unreadable("read the runs before a check runs again", err)
	}
	listed := slices.ContainsFunc(runs, func(r WorkflowRun) bool { return r.ID == try.Run && r.only(in.PR) }) //nolint:gocritic // a handful
	_, all, err := a.ofPR(ctx, t, in)
	if err != nil {
		return &Decision{}, err
	}
	// The runs that a build of the owner replaced are no second run of try.
	built := startedBuilds(all, in)
	other := func(r WorkflowRun) bool { return r.other(try) && !replaced(built, &r) } //nolint:gocritic // as above
	if !listed || slices.ContainsFunc(runs, other) || a.handRunComes(all, in, try, runs) {
		return &Decision{Action: ActionWait, Reason: ciLookWait}, nil
	}
	if stop, err = a.changedBefore(ctx, repo, in, t, try, reviews); err != nil {
		return &Decision{}, err
	}
	if stop != nil {
		return stop, nil // of another head too: what is recorded for that one stays
	}
	at, refused := a.now(), error(nil)
	_, _, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		refused = rec.AskCIFirst(in.Repo, in.PR, in.SHA, lease, at)
		return refused == nil
	})
	switch {
	case err != nil:
		return &Decision{}, err
	case refused == nil, errors.Is(refused, model.ErrUnchanged): // written, or asked for already
		return nil, nil
	}
	logctx.L(ctx, a.Log).Warn("automerge: the first ask for the checks is not recorded", zap.String("task", t.Key), zap.NamedError("why", refused))
	return &Decision{Action: ActionWait, Reason: ciLookWait}, nil // another has the label now
}
