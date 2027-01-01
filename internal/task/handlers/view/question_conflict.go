package view

import (
	"context"
	"fmt"
	"strings"

	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// Why a merge that was asked for cannot be accepted now.
const (
	noteConflicting = "conflicts with its base branch. An agent is resolving it; nothing to do now."
	noteUnreviewed  = "has no standing ok from a review of its newest version; nothing to do now."
	noteUnbuilt     = "has no passing build of its newest version yet; nothing to do now."
	noteBuildFailed = "has a failed build of its newest version; nothing to accept until one passes."
	noteClosed      = "was closed without a merge. Answer in your own words to end this question."
)

// conflicting: auto-merge found that the head p has now conflicts with its base.
func conflicting(rec *deliverymodel.Delivery, pr *deliverymodel.PR) bool {
	e := rec.FindAutoMerge(strings.ToLower(pr.Repo), pr.Number, pr.HeadSHA)
	return e != nil && e.Outcome == deliverymodel.AutoMergeConflict
}

// mergeBlocked is why the merge that q asks for cannot be accepted now, "" when it can.
// The head it has now needs its ok and a passing build, as it did to be asked about at all.
func (h *QuestionHandler) mergeBlocked(ctx context.Context, t *model.Task, q *model.Question) (string, error) {
	if q.MergePR == nil || h.deliveries == nil {
		return "", nil
	}
	rec, err := h.delivery(ctx, t.ID)
	if err != nil {
		return "", err
	}
	pr := rec.FindPR(q.MergePR.Repo, q.MergePR.Number)
	switch {
	case pr == nil || pr.State == deliverymodel.PRMerged: // the merge ends the question by itself
		return "", nil
	case pr.State != deliverymodel.PROpen:
		return noteClosed, nil
	case conflicting(rec, pr):
		return noteConflicting, nil
	}
	said, err := h.comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return "", fmt.Errorf("read the reviews: %w", err)
	}
	if release.OKStands(t.Key, pr.HeadSHA, said) != "" {
		return noteUnreviewed, nil
	}
	_, open := pr.BuildOpen()
	switch {
	case !open:
		return "", nil
	case pr.CI != nil && !pr.CI.Passed:
		return noteBuildFailed, nil
	}
	return noteUnbuilt, nil
}

// markBlocked marks the open questions that ask for a merge which cannot be accepted now.
func (h *QuestionHandler) markBlocked(ctx context.Context, t *model.Task, d *views.QuestionsData) {
	for i := range d.Open {
		note, err := h.mergeBlocked(ctx, t, &d.Open[i])
		if err != nil { // the button is shown, and the click looks again
			logctx.L(ctx, h.log).Warn("merge of a question", zap.String("task", t.Key), zap.Error(err))
			return
		}
		if note != "" {
			d.Blocked[d.Open[i].ID] = note
		}
	}
}

// refuseBlocked refuses ACCEPT from a page that was shown before the merge got blocked.
func (h *QuestionHandler) refuseBlocked(ctx context.Context, t *model.Task, qid string) error {
	q := t.Question(qid)
	if q == nil {
		return nil
	}
	note, err := h.mergeBlocked(ctx, t, q)
	if err != nil {
		return err
	}
	if note != "" {
		return errx.Conflict("the pull request " + note)
	}
	return nil
}
