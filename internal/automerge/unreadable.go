package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/reponame"
)

// ErrTypeUnreadable is the Temporal error type of a failure to read the PR,
// its repo or its checks from GitHub. Only this kind makes the workflow run
// ReportUnreadable: a failed Save, comment or merge call says nothing about
// the PR's diff and must never rewrite the verdict.
const ErrTypeUnreadable = "UnreadablePR"

// unreadable wraps a GitHub read failure as the typed, retryable error.
func unreadable(what string, err error) error {
	return temporal.NewApplicationErrorWithCause(what+": "+err.Error(), ErrTypeUnreadable, err)
}

// IsUnreadable reports whether err (as the workflow sees it, wrapped by the
// activity error) is a GitHub read failure.
func IsUnreadable(err error) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.Type() == ErrTypeUnreadable
}

// ReportUnreadable is what the workflow runs when the PR could not be read
// after all the retries (GitHub kept failing on the PR or its file list). With
// the tier gates on it records the actual tier as unavailable and comments
// once, so the task does not sit silent: nothing was merged, and a person can
// see why. With the gates off it does nothing, as before.
func (a *Activity) ReportUnreadable(ctx context.Context, in Input, why string) error {
	taskID, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" || in.PR <= 0 || !reponame.Valid(in.Repo) || !gitsha.Full(in.SHA) {
		return temporal.NewNonRetryableApplicationError("bad auto-merge input", "BadInput", err)
	}
	if a.Tiers == nil {
		return nil
	}
	in.Repo = strings.ToLower(in.Repo)
	ctx = systemCtx(ctx, in.TenantID)
	t, err := a.Tasks.Get(ctx, taskID)
	if err != nil {
		return fmt.Errorf("load task: %w", err)
	}
	on, err := a.Tiers.GatesOn(ctx, t)
	if err != nil || !on {
		return err
	}
	rec, err := a.record(ctx, t)
	if err != nil {
		return err
	}
	if a.supersededOrSettled(ctx, in, rec) {
		return nil
	}
	reason := truncate(why, maxReasonRunes) + "; " + tasktier.UnavailableMark
	if _, err = a.Tiers.JudgeMerge(ctx, t, tasktier.Diff{Unavailable: why}); err != nil {
		return fmt.Errorf("record unavailable tier: %w", err)
	}
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeNotMerged, Reason: reason, At: a.now()}
	return a.sayOnce(ctx, t, &entry, fmt.Sprintf("PR #%d not merged: %s", in.PR, reason))
}

// supersededOrSettled: the report comes after the retries, so the world may
// have moved on. It is skipped when any entry of this PR says the merge is
// under way or done (a failed read must not turn that into "not merged"),
// or when GitHub now shows the PR merged, closed, or at another head: the
// verdict then belongs to the newer event.
func (a *Activity) supersededOrSettled(ctx context.Context, in Input, rec *model.Delivery) bool {
	for i := range rec.AutoMerges {
		e := &rec.AutoMerges[i]
		if strings.EqualFold(e.Repo, in.Repo) && e.Number == in.PR &&
			(e.Outcome == model.AutoMergeMerged || e.Outcome == model.AutoMergeMerging) {
			return true
		}
	}
	repo, err := a.GitHub.Open(ctx, in.TenantID, in.Repo)
	if err != nil {
		return false // still unreadable: the report is true
	}
	pr, err := repo.PullRequest(ctx, in.PR)
	if err != nil {
		return false
	}
	return pr.Merged || !pr.Open || pr.HeadSHA != in.SHA
}
