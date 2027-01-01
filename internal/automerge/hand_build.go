package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prpolicy"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// The owner can ask for one more build of a head with an ok whose build ended red. The hub
// only writes the wish; a look reads GitHub and starts it by the label.

const (
	// buildAskedWait: the run that the label starts for the owner is not listed yet.
	buildAskedWait = "the build that was asked for by hand has not started yet"
	buildRunsWait  = "the build that was asked for by hand goes on"
	// buildUnlistedWait: its run was seen, and now neither it nor a check is listed.
	buildUnlistedWait = "GitHub does not list the build that was asked for by hand"
	// clockSkew is how far the clock of GitHub may be behind.
	clockSkew = time.Minute
)

// serveBuild starts the build that was asked for on the head, nil = none was waiting. It
// also loads the taken ones into f, whatever the checks say: GitHub may list the new run only.
func (a *Activity) serveBuild(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, f *Facts, pr *PRState) (*Decision, error) {
	if !pr.Open || !pr.CI.ByLabel() {
		return nil, nil
	}
	_, all, err := a.ofPR(ctx, t, in)
	if err != nil {
		return nil, err
	}
	if err = a.dropBuilds(ctx, t, all, in, pr); err != nil {
		return nil, err
	}
	f.Built = startedBuilds(all, in)
	at, b := a.askedBuild(all, in)
	if b == nil || pr.HeadSHA != in.SHA {
		return nil, nil
	}
	stop := &Decision{Action: ActionWait, Reason: buildAskedWait}
	_, err = a.withLabel(ctx, t, in.Repo, in.PR, func(ctx context.Context, lease bson.ObjectID) error {
		return a.startBuild(ctx, repo, in, t, all, at, *b, pr.CI, lease)
	})
	return stop, err
}

// dropBuilds refuses the wishes of another head: no look may start them.
func (a *Activity) dropBuilds(ctx context.Context, t *taskmodel.Task, all []model.Delivery, in Input, pr *PRState) error {
	for i := range all {
		for j := range all[i].Builds {
			b := &all[i].Builds[j]
			if b.State != model.BuildAsked || b.Number != in.PR || !strings.EqualFold(b.Repo, in.Repo) {
				continue
			}
			if b.SHA == pr.HeadSHA {
				continue
			}
			if err := a.refuseBuild(ctx, t, &all[i], *b, "the pull request got a new commit"); err != nil {
				return err
			}
			b.State = model.BuildRefused
		}
	}
	return nil
}

// refuseBuild also tells a key that asked why: only the owner sees the task page.
func (a *Activity) refuseBuild(ctx context.Context, t *taskmodel.Task, at *model.Delivery, b model.HandBuild, why string) error {
	_, took, err := delivery.Change(context.WithoutCancel(ctx), a.Records, at, func(rec *model.Delivery) bool { return rec.RefuseBuild(b.ID, why) == nil })
	if err != nil || !took || b.Asker == "" {
		return err
	}
	return a.comment(context.WithoutCancel(ctx), t, buildKey(&b, "refused"), fmt.Sprintf("PR #%d: %s asked to build commit %s again. Not started: %s.", b.Number, b.AskedBy(), short(b.SHA), why))
}

func (a *Activity) askedBuild(all []model.Delivery, in Input) (*model.Delivery, *model.HandBuild) {
	for i := range all {
		for j := range all[i].Builds {
			b := &all[i].Builds[j]
			if b.Waits(a.now()) && b.Number == in.PR && b.SHA == in.SHA && strings.EqualFold(b.Repo, in.Repo) {
				return &all[i], b
			}
		}
	}
	return nil, nil
}

// startBuild takes the entry and then the label off and on. What is known not to have
// started is refused and not counted; a lost answer leaves it started, so no label twice.
func (a *Activity) startBuild(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, all []model.Delivery, at *model.Delivery, b model.HandBuild, ci prpolicy.CI, lease bson.ObjectID) error {
	refuse := func(why string) error { return a.refuseBuild(ctx, t, at, b, why) }
	// refused keeps GitHub's own words for the log: the page says what to do.
	refused := func(why string, err error) error {
		logctx.L(ctx, a.Log).Warn("automerge: a build is not started", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
		return refuse(why)
	}
	run, why, err := a.buildToReplace(ctx, repo, in, t, all, ci)
	if err != nil {
		return err
	}
	if why != "" {
		return refuse(why)
	}
	_, took, err := delivery.Change(ctx, a.Records, at, func(rec *model.Delivery) bool {
		return rec.TakeBuild(b.ID, run.Workflow, run.ID, run.Conclusion, a.now()) == nil
	})
	if err != nil || !took {
		return err
	}
	// The head is recorded, so that the cleanup after a late push event leaves its label.
	if _, _, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		return rec.AskCIFirst(in.Repo, in.PR, in.SHA, lease, a.now()) == nil
	}); err != nil {
		return errors.Join(refuse("iamhero could not record the request, try again"), err)
	}
	if err = repo.Unlabel(ctx, in.PR, ci.Label); err != nil {
		return refused("GitHub did not take the label "+ci.Label+" off. Check what the GitHub App of iamhero may do on the repo", err)
	}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err == nil {
		err = a.markCritical(ctx, repo, in.PR, t.ID, &pr, ci.Label)
	}
	if err != nil || pr.HeadSHA != in.SHA {
		return refuse("the pull request could not be read again, or got a new commit; the label " + ci.Label + " is off")
	}
	b.Run, b.Workflow, b.Ended = run.ID, run.Workflow, run.Conclusion
	switch err = repo.Label(ctx, in.PR, ci.Label); {
	case errors.Is(err, ErrLabelRefused), errors.Is(err, ErrLabelNotAsked):
		return refused("GitHub did not take the label "+ci.Label+". Check what the GitHub App of iamhero may do on the repo", err)
	case err != nil: // GitHub may have it: it stays reserved until a run shows or the time for one is over
		logctx.L(ctx, a.Log).Warn("automerge: no answer to the label of a build", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
		return nil
	}
	logctx.L(ctx, a.Log).Info("automerge: a build asked for by hand is asked of GitHub", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.String("by", b.ByID))
	b.LabelledAt = a.now()
	if _, _, err = delivery.Change(context.WithoutCancel(ctx), a.Records, at, func(rec *model.Delivery) bool { return rec.ConfirmBuild(b.ID, b.LabelledAt) == nil }); err != nil {
		return err
	}
	return a.sayAsked(ctx, t, &b)
}

// sayAsked is the line of the history. The look after one that stopped says it too.
func (a *Activity) sayAsked(ctx context.Context, t *taskmodel.Task, b *model.HandBuild) error {
	return a.comment(ctx, t, buildKey(b, "asked"), fmt.Sprintf("PR #%d: %s asked to build commit %s again. The run %s had ended %s; its label is put on anew.", b.Number, b.AskedBy(), short(b.SHA), runURL(b.Repo, b.Run), b.Ended))
}
