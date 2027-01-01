package automerge

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// builtAgain judges a head with builds asked for by hand: the runs that they replace
// say nothing any more. A new run that is not there yet, or not over, is waited for.
func (a *Activity) builtAgain(ctx context.Context, t *taskmodel.Task, in Input, f *Facts) (*Decision, error) {
	if len(f.Built) > 0 && f.runs.err != nil { // the old red run cannot be told apart
		d := f.unreadable("the runs of the head cannot be read, so the build asked for by hand cannot be told: " + truncate(f.runs.err.Error()))
		return &d, nil
	}
	for i := range f.Built {
		if stop, err := a.followBuild(ctx, t, in, f, &f.Built[i]); stop != nil || err != nil {
			return stop, err
		}
	}
	return nil, nil
}

// followBuild keeps and says what GitHub shows of one build. The history has a line only
// for a label that GitHub took or a run that it lists.
func (a *Activity) followBuild(ctx context.Context, t *taskmodel.Task, in Input, f *Facts, b *model.HandBuild) (*Decision, error) {
	if b.State == model.BuildEnded {
		return nil, nil
	}
	if !b.LabelledAt.IsZero() {
		if err := a.sayAsked(ctx, t, b); err != nil {
			return nil, err
		}
	}
	next := f.runs.ownRun(b)
	switch {
	case next != nil:
	case b.State == model.BuildRunning: // seen and left out of the list: it may come back
		if b.Followed(a.now()) {
			return &Decision{Action: ActionWait, Reason: buildRunsWait}, nil
		}
		return nil, nil
	case a.now().Before(b.ListedBy()):
		return &Decision{Action: ActionWait, Reason: buildAskedWait}, nil
	default: // the attempt is given back: GitHub started nothing for the label
		return nil, a.moveBuild(ctx, t, in, b.ID, func(d *model.Delivery) error {
			return d.GiveBackBuild(b.ID, "no run started in time")
		})
	}
	if err := a.comment(ctx, t, buildKey(b, "run"), fmt.Sprintf("Asked by %s: build commit %s again; GitHub lists the new run %s", b.AskedBy(), short(b.SHA), runURL(b.Repo, next.ID))); err != nil {
		return nil, err
	}
	if next.Status != "completed" {
		var err error
		if b.Unconfirmed() {
			err = a.moveBuild(ctx, t, in, b.ID, func(d *model.Delivery) error { return d.RunBuild(b.ID, next.ID) })
		}
		return &Decision{Action: ActionWait, Reason: buildRunsWait}, err
	}
	return nil, a.moveBuild(ctx, t, in, b.ID, func(d *model.Delivery) error { return d.EndBuild(b.ID, next.ID, next.Conclusion, a.now()) })
}

// moveBuild writes on the record that has the entry; one that another look moved stays.
func (a *Activity) moveBuild(ctx context.Context, t *taskmodel.Task, in Input, id bson.ObjectID, move func(*model.Delivery) error) error {
	_, all, err := a.ofPR(ctx, t, in)
	if err != nil {
		return err
	}
	for i := range all {
		if slices.ContainsFunc(all[i].Builds, func(b model.HandBuild) bool { return b.ID == id }) { //nolint:gocritic // a handful
			_, _, err = delivery.Change(context.WithoutCancel(ctx), a.Records, &all[i], func(rec *model.Delivery) bool { return move(rec) == nil })
			return err
		}
	}
	return nil
}

// withoutBuiltAgain leaves out the checks of the runs that a build of the owner replaced.
func (f *Facts) withoutBuiltAgain(checks []Check) []Check {
	return slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { //nolint:gocritic // at most MaxChecks small rows
		run := f.runs.of(&c)
		return run != nil && slices.ContainsFunc(f.Built, func(b model.HandBuild) bool { //nolint:gocritic // a handful
			// Once seen, the replacement stands also when a listing leaves it out.
			return run.Workflow == b.Workflow && run.ID <= b.Run && (b.NewRun != 0 || f.runs.after(run) != nil)
		})
	})
}

func startedBuilds(all []model.Delivery, in Input) []model.HandBuild {
	return slices.DeleteFunc(model.Builds(all, in.Repo, in.PR, in.SHA), func(b model.HandBuild) bool { return !b.Tried() }) //nolint:gocritic // a handful
}

// judgeHead is what the pull request and its checks say, before the gates of a merge.
func (a *Activity) judgeHead(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, rec *model.Delivery, f *Facts, pr *PRState, checks []Check, total int) (Decision, error) {
	stop, err := a.builtAgain(ctx, t, in, f) // keeps what GitHub shows of the builds
	if err != nil {
		return Decision{}, err
	}
	// The pull request comes before any wait for a build: on a conflict GitHub starts no check.
	if d, bad := judgePull(f, pr); bad {
		return d, nil
	}
	if stop != nil {
		return *stop, nil
	}
	if d := a.builtUnlisted(f, pr, checks); d != nil {
		return *d, nil
	}
	return a.judgeRed(ctx, repo, in, rec, f, pr, checks, EvaluateRemote(f, pr, checks, total)), nil
}

// builtUnlisted: a run that was seen replaced the red one, and no check of the label is
// listed. That is no head without a build: the label is not put on for it.
func (a *Activity) builtUnlisted(f *Facts, pr *PRState, checks []Check) *Decision {
	var seen *model.HandBuild
	for i := range f.Built {
		if f.Built[i].NewRun != 0 {
			seen = &f.Built[i]
		}
	}
	if seen == nil || slices.ContainsFunc(f.withoutBuiltAgain(checks), func(c Check) bool { return c.AppID == GitHubActionsAppID && c.Name == pr.CI.Check }) { //nolint:gocritic // at most MaxChecks small rows
		return nil
	}
	if seen.Followed(a.now()) {
		return &Decision{Action: ActionWait, Reason: buildUnlistedWait}
	}
	return &Decision{Action: ActionBlock, Reason: buildUnlistedWait + " after 2 hours. Look at its run on GitHub, then " + byHand(pr.CI.Label)}
}
