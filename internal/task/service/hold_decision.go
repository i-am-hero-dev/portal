package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

var _ task.Decisions = (*CommentServiceImpl)(nil)

// decisionReader is the storage query behind Decisions.
type decisionReader interface {
	FindDecisions(ctx context.Context, taskIDs []bson.ObjectID) ([]*model.Comment, error)
}

// Decisions implements task.Decisions.
func (s *CommentServiceImpl) Decisions(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID][]*model.Comment, error) {
	st, ok := s.storage.(decisionReader)
	if !ok || len(taskIDs) == 0 {
		return nil, nil
	}
	list, err := st.FindDecisions(ctx, taskIDs)
	if err != nil {
		return nil, err
	}
	out := map[bson.ObjectID][]*model.Comment{}
	for _, c := range list {
		out[c.TaskID] = append(out[c.TaskID], c)
	}
	return out, nil
}

// decided are the tasks put on hold for a decision comment that is answered. Without such
// a hold nothing is read.
func (s *CommentServiceImpl) decided(ctx context.Context, tasks []*model.Task) (map[bson.ObjectID]bool, error) {
	var ids []bson.ObjectID
	for _, t := range tasks {
		if _, ok := t.HeldBy.DecisionComment(); ok {
			ids = append(ids, t.ID)
		}
	}
	said, err := s.Decisions(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the decisions that tasks wait for: %w", err)
	}
	out := map[bson.ObjectID]bool{}
	for _, t := range tasks {
		if id, ok := t.HeldBy.DecisionComment(); ok {
			out[t.ID] = !model.DecisionWaits(said[t.ID], t.Questions, id.Hex(), t.HeldBy.By)
		}
	}
	return out, nil
}

// agentActs reports whether an agent, not a person, makes the change.
func agentActs(ctx context.Context) bool {
	return actor.FromContext(ctx, tenant.Get(ctx)).Type == actor.TypeAgent
}

// tieToDecision makes a hold put by hand end with an answer: kind decision names what is open,
// a person's plain hold without a date gets the newest open decision or question, if there is one.
// An answer between this read and the write ends the hold when the same request settles it.
func (s *TaskService) tieToDecision(ctx context.Context, t *model.Task, r *model.HeldReason) error {
	if r.Kind != model.HeldDecision && (agentActs(ctx) || r.Until != nil) {
		return nil // an agent says what it waits for, and a date ends the hold by itself
	}
	var said []*model.Comment
	if d, ok := s.holds.(task.Decisions); ok {
		all, err := d.Decisions(ctx, []bson.ObjectID{t.ID})
		if err != nil {
			return fmt.Errorf("read the decisions of the task: %w", err)
		}
		said = all[t.ID]
	}
	author := ""
	if a := actor.FromContext(ctx, tenant.Get(ctx)); a.Type == actor.TypeAgent {
		author = model.CommentModel(&model.Comment{AuthorID: a.ID, AuthorName: a.Name})
	}
	if r.Kind == model.HeldDecision {
		if id, ok := r.DecisionComment(); ok && !t.PromptAnswered(said, id) && model.DecisionToHoldFor(said, t.Questions, id.Hex(), author) != nil {
			r.Ref, r.By = id.Hex(), author
			return nil
		}
		if t.QuestionOpen(r.Ref) {
			return nil
		}
		return task.ErrHoldDecision
	}
	asked := t.NewestOpenQuestion()
	if c := model.DecisionOf(said, t.Questions, author); c != nil && t.NewerThanQuestion(c, asked) {
		r.Kind, r.Ref, r.By = model.HeldDecision, c.ID.Hex(), author
	} else if asked != "" {
		r.Kind, r.Ref = model.HeldDecision, asked
	}
	return nil
}
