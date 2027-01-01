package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// EndMergeQuestions answers the open questions of the task that ask for the merge of one
// of these pull requests. Nobody decided anything, so they are moot; an answer the owner
// gave meanwhile stays. The event of the change ends the hold that waited for them. It can
// be repeated: while the task is on hold the event is published again, one may be lost.
func (s *TaskService) EndMergeQuestions(ctx context.Context, id bson.ObjectID, merged []task.MergedPull) error {
	st, err := s.questions()
	if err != nil {
		return err
	}
	t, err := s.storage.FindByID(ctx, id)
	if err != nil {
		return err
	}
	if t.Status == model.StatusCancelled {
		return nil // the cancel says what becomes of its questions
	}
	var asked bool
	var ended []model.Question
	for i := range t.Questions {
		q := t.Questions[i]
		p := mergedOf(q.MergePR, merged)
		if p == nil {
			continue
		}
		asked = true
		if !q.WaitsForOwner() {
			continue
		}
		now := utc.Now()
		q.Answer, q.AnsweredWith, q.AnsweredAt = "Pull request "+p.String()+" was merged", model.AnswerMoot, &now
		if p.SHA != "" {
			q.Answer += " as " + p.SHA[:min(8, len(p.SHA))]
		}
		q.Answer += "."
		var refused *errx.Error
		switch err = st.CloseMergeQuestion(ctx, id, q.ID, q.Answer, now); {
		case errors.As(err, &refused) && refused.Kind() == errx.KindConflict:
		case err != nil:
			return fmt.Errorf("end question %s of %s: %w", q.ID, t.Key, err)
		default:
			ended = append(ended, q)
		}
	}
	if len(ended) == 0 && (!asked || t.Status != model.StatusHold) {
		return nil
	}
	if t, err = s.storage.FindByID(ctx, id); err != nil {
		return err
	}
	s.publishAnswered(ctx, t, ended)
	return nil
}

func mergedOf(asked *model.PullRef, merged []task.MergedPull) *task.MergedPull {
	if asked == nil {
		return nil
	}
	for i := range merged {
		if p := &merged[i]; p.Number == asked.Number && strings.EqualFold(p.Repo, asked.Repo) {
			return p
		}
	}
	return nil
}
