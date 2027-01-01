package view

import (
	"context"
	"errors"
	"slices"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

type mergeQuestions interface {
	EndMergeQuestions(ctx context.Context, id bson.ObjectID, merged []task.MergedPull) error
}

// WithDeliveries lets the block know that the pull request of a question is merged.
func (h *QuestionHandler) WithDeliveries(recs DeliveryReader) *QuestionHandler {
	h.deliveries = recs
	return h
}

// merged is the merge of p as GitHub told it, nil when it is not merged.
func (h *QuestionHandler) merged(ctx context.Context, taskID bson.ObjectID, p *model.PullRef) (*task.MergedPull, error) {
	if p == nil || h.deliveries == nil {
		return nil, nil
	}
	rec, err := h.delivery(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return mergedIn(rec, p), nil
}

// delivery is an empty record for a task that GitHub told nothing about.
func (h *QuestionHandler) delivery(ctx context.Context, taskID bson.ObjectID) (*deliverymodel.Delivery, error) {
	rec, err := h.deliveries.Get(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return &deliverymodel.Delivery{}, nil
	}
	return rec, err
}

func mergedIn(rec *deliverymodel.Delivery, p *model.PullRef) *task.MergedPull {
	pr := rec.FindPR(p.Repo, p.Number)
	if pr == nil || pr.State != deliverymodel.PRMerged {
		return nil
	}
	return &task.MergedPull{PullRef: *p, SHA: pr.MergeSHA}
}

// hideMerged marks the closed questions whose ASK ME AGAIN would be refused for a merged
// pull request. The record is read once, and only when such a button could be there.
func (h *QuestionHandler) hideMerged(ctx context.Context, t *model.Task, d *views.QuestionsData) {
	could := func(q *model.Question) bool { return q.MergePR != nil && q.ClosedBy() != "" && d.Again[q.ID] == "" }
	if h.deliveries == nil || d.Closed || !slices.ContainsFunc(d.Moot, func(q model.Question) bool { return could(&q) }) { //nolint:gocritic // a few questions
		return
	}
	rec, err := h.delivery(ctx, t.ID)
	if err != nil { // the button is shown, and the click looks again
		logctx.L(ctx, h.log).Warn("delivery for the questions", zap.String("task", t.Key), zap.Error(err))
		return
	}
	for i := range d.Moot {
		if q := &d.Moot[i]; could(q) {
			d.Merged[q.ID] = mergedIn(rec, q.MergePR) != nil
		}
	}
}

// again asks the owner's question anew, unless what it asks to merge is merged.
func (h *QuestionHandler) again(c fiber.Ctx) error {
	ctx, id, qid := c.Context(), c.Params("id"), c.Params("qid")
	t, err := h.tasks.GetByID(ctx, id)
	if err != nil {
		return err
	}
	var asked *model.PullRef
	if q := t.Question(qid); q != nil {
		asked = q.MergePR
	}
	p, err := h.merged(ctx, t.ID, asked)
	if err != nil {
		return err
	}
	if p != nil {
		return errx.Conflict("the pull request is merged")
	}
	fresh, err := h.desk.AskAgain(ctx, id, qid)
	if err != nil {
		// The question may be stored all the same: the reply of the write or the reread was lost.
		h.mergedMeanwhile(context.WithoutCancel(ctx), t, asked)
		return err
	}
	return h.render(c, h.mergedMeanwhile(context.WithoutCancel(ctx), fresh, asked))
}

// mergedMeanwhile ends the new question when the merge came between the look and the write:
// its own look was before the question was there. It returns the task as it is then.
func (h *QuestionHandler) mergedMeanwhile(ctx context.Context, t *model.Task, asked *model.PullRef) *model.Task {
	desk, ok := h.desk.(mergeQuestions)
	p, err := h.merged(ctx, t.ID, asked)
	if ok && p != nil {
		if err = desk.EndMergeQuestions(ctx, t.ID, []task.MergedPull{*p}); err == nil {
			var fresh *model.Task
			if fresh, err = h.tasks.GetByID(ctx, t.ID.Hex()); err == nil {
				return fresh
			}
		}
	}
	if err != nil { // the question is stored, and the daily look ends it
		logctx.L(ctx, h.log).Warn("not known whether the pull request of a question asked again is merged", zap.String("task", t.Key), zap.Error(err))
	}
	return t
}
