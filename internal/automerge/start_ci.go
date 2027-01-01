package automerge

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// A repo with .iamhero/ci.yaml runs its checks only when a label is put on the pull
// request, and iamhero does that once the reviews let the head merge, also under a hold,
// which stops only the merge. So the checks run once, on the commit about to be merged.

const (
	// ciStartWait is why nothing is merged yet: the label is on, the run is not seen.
	ciStartWait = "the checks were asked for and have not started yet"
	// ciPutWait: this look put the label on, so the time for its run begins.
	ciPutWait = "the checks were asked for just now"
	// ciLookWait: another look or a cleanup has the label, or something changed while this
	// one was at it. The next look judges all of it anew.
	ciLookWait = "the pull request changed just before its checks were started"
	// labelWait: GitHub failed at the label, so no event brings the next look.
	labelWait = "GitHub did not change the label that starts the checks"
)

// errLabelCall: GitHub failed at a change of the label, for now or for good.
var errLabelCall = errors.New("change the label of the checks")

// withoutSkippedCI leaves out the skipped runs of the check that the label starts:
// GitHub makes one for every other label that is put on the pull request.
func (p *PRState) withoutSkippedCI(checks []Check) []Check {
	if !p.CI.ByLabel() {
		return checks
	}
	return slices.DeleteFunc(slices.Clone(checks), func(c Check) bool { //nolint:gocritic // as above
		return c.Name == p.CI.Check && c.Status == "completed" && c.Conclusion == "skipped"
	})
}

// beforeCI judges a head that has all but the checks that the label starts. What GitHub
// says of the merge does not count yet: it can want those very checks.
func beforeCI(pr *PRState) Decision {
	switch {
	case pr.Draft:
		return Decision{Action: ActionBlock, pull: true, Reason: "the PR is a draft"}
	case pr.computing(): // on a conflict GitHub starts nothing
		return Decision{Action: ActionWait, pull: true, Reason: mergeableWait}
	}
	return Decision{Action: ActionStartCI}
}

// labelled: the label is on the pull request. GitHub does not tell large and small
// letters of a label apart.
func (p *PRState) labelled() bool {
	return slices.ContainsFunc(p.Labels, func(l string) bool { return strings.EqualFold(l, p.CI.Label) })
}

// startCI puts the label on for a head that a review accepted. Everything it goes by is
// read again under the lease of the label: two looks, or a look and the cleanup after a
// push, would else act on what the other one has just changed, and start a second run.
func (a *Activity) startCI(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, f *Facts, ci prpolicy.CI, reviews string) (Result, error) {
	d := Decision{Action: ActionWait, Reason: ciLookWait}
	_, err := a.withLabel(ctx, t, in.Repo, in.PR, func(ctx context.Context, lease bson.ObjectID) (err error) {
		d, err = a.startLocked(ctx, repo, in, t, f, ci, reviews, lease)
		return err
	})
	if errors.Is(err, ErrLabelRefused) {
		d, err = Decision{Action: ActionBlock, Reason: fmt.Sprintf("its checks cannot be started: %s. When that is put right, take the label %s off if it is on, and put it on by hand", truncate(err.Error()), ci.Label)}, nil
	}
	if errors.Is(err, errLabelCall) {
		logctx.L(ctx, a.Log).Warn("automerge: the checks are not started yet", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
		d, err = Decision{Action: ActionWait, Reason: labelWait}, nil
		if in.LastTry {
			d = Decision{Action: ActionBlock, Reason: labelWait + ". Take the label " + ci.Label + " off if it is on, and put it on by hand"}
		}
	}
	if err != nil {
		return Result{}, err
	}
	if d.Action == ActionWait {
		return Result{Action: ActionWait, Reason: d.Reason}, nil
	}
	d.reviews = reviews
	return a.settle(ctx, in, t, d)
}

// startLocked holds the lease. The label is recorded before it is put on, and once more
// when GitHub answered, so a try that ended in between is gone on with, not counted anew.
func (a *Activity) startLocked(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, f *Facts, ci prpolicy.CI, reviews string, lease bson.ObjectID) (Decision, error) {
	wait := Decision{Action: ActionWait, Reason: ciLookWait}
	pr, may, err := mayStart(ctx, repo, in, f, ci)
	if err != nil || !may {
		return wait, err
	}
	rec, err := a.record(ctx, t)
	if err != nil {
		return wait, err
	}
	labelled := pr.labelled()
	if _, early := rec.MayAskCI(in.Repo, in.PR, in.SHA, labelled, a.now()); errors.Is(early, model.ErrAskedJustNow) {
		return Decision{Action: ActionWait, Reason: ciStartWait}, nil
	} else if early != nil {
		if rec.CIAskOf(in.Repo, in.PR).Again {
			return Decision{Action: ActionFail, Blocker: true, needsOK: true, Reason: fmt.Sprintf("ci did not start: the label %s was put on it twice, and its check %s did not come", ci.Label, ci.Check),
				Fix: fmt.Sprintf("switch its workflow on if it is off, then take the label %s off and put it on by hand", ci.Label)}, nil
		}
		return Decision{Action: ActionBlock, needsOK: true, Reason: fmt.Sprintf("the label %s was put on it, but its check %s has not started. If its workflow is switched off, switch it on, then take the label off and put it on again", ci.Label, ci.Check)}, nil
	}
	if err = a.markCritical(ctx, repo, in.PR, t.ID, &pr, ci.Label); err != nil {
		return wait, err
	}
	if labelled { // only a label that is added starts a run
		if err = repo.Unlabel(ctx, in.PR, ci.Label); err != nil {
			return wait, fmt.Errorf("%w: take the old one off: %w", errLabelCall, err)
		}
	}
	asked, err := a.changeAsk(ctx, t, func(rec *model.Delivery, at time.Time) error {
		return rec.AskCI(in.Repo, in.PR, in.SHA, labelled, lease, at)
	})
	if err != nil || !asked {
		return wait, err
	}
	// The last look before the run: it is of the head of this moment, which needs the ok.
	if _, may, err = mayStart(ctx, repo, in, f, ci); err != nil || !may {
		return wait, err
	}
	if now, verr := a.Reviews.Version(ctx, t.ID); verr != nil {
		return wait, fmt.Errorf("read the version of the reviews: %w", verr)
	} else if now != reviews {
		return Decision{Action: ActionWait, Reason: verdictWait}, nil
	}
	if err = repo.Label(ctx, in.PR, ci.Label); err != nil {
		return wait, fmt.Errorf("%w: put it on: %w", errLabelCall, err)
	}
	logctx.L(ctx, a.Log).Info("automerge: the checks are started", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.String("sha", short(in.SHA)))
	_, err = a.changeAsk(ctx, t, func(rec *model.Delivery, at time.Time) error { return rec.LabelPut(in.Repo, in.PR, in.SHA, lease, at) })
	return Decision{Action: ActionWait, Reason: ciPutWait}, err
}

// mayStart reads the pull request and its checks and judges them by the same rules as the
// look that came here: a push, a draft, a conflict or a check that turned red or pending
// meanwhile starts nothing, and neither does the run when it has come.
func mayStart(ctx context.Context, repo Repo, in Input, f *Facts, ci prpolicy.CI) (PRState, bool, error) {
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return pr, false, unreadable("read PR before its checks start", err)
	}
	pr.CI = ci
	checks, total, err := repo.CheckRuns(ctx, in.SHA)
	if err != nil {
		return pr, false, unreadable("read the checks before they start", err)
	}
	return pr, EvaluateRemote(f, &pr, checks, total).Action == ActionStartCI, nil
}

// changeAsk saves what step does to the ask for the checks. done is false when step was
// refused: another look has taken the lease over, and says what comes next.
func (a *Activity) changeAsk(ctx context.Context, t *taskmodel.Task, step func(rec *model.Delivery, at time.Time) error) (done bool, err error) {
	at := a.now()
	var refused error // of the last run of the function
	_, done, err = delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) bool {
		refused = step(rec, at)
		return refused == nil
	})
	if refused != nil {
		logctx.L(ctx, a.Log).Warn("automerge: the ask for the checks is not recorded", zap.String("task", t.Key), zap.NamedError("why", refused))
	}
	return done, err
}
