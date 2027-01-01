package service

import (
	"context"
	"fmt"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// limiter writes the question of the limit.
var limiter = actor.Actor{ID: taskmodel.ReviewLimitAuthor, Type: actor.TypeAgent, Name: "iamhero"}

// withinRounds refuses a review of a task that was sent back too often today, and
// asks the models once per back how to go on. *reaction.NotNow: a review that a
// tier asked for waits for the decision, or until the backs are a day old.
func (s *CommitReviews) withinRounds(ctx context.Context, t *taskmodel.Task, comments []*taskmodel.Comment) error {
	if t.WorkStatus() == taskmodel.StatusDone {
		return nil // nobody is sent back, and a release may still need its review
	}
	backs, ask := t.LimitedBacks(comments, t.Prompts().Agreed(comments, t.Questions), s.Now())
	if backs == nil {
		return nil
	}
	if ask == nil {
		c, err := s.Decide(actor.Set(ctx, limiter), t.ID, backs[len(backs)-1].ID, limitQuestion(t, comments, backs, s.Now()))
		if err != nil {
			return fmt.Errorf("ask how the reviews of %s go on: %w", t.Key, err)
		}
		ask = c
	}
	record := "that comment and the answer"
	who := "Codex answer it (start_review with kind decision)"
	if by, held := t.Prompts()[ask.ID.Hex()]; held && by == "" {
		who = "one model write a decision comment that names " + ask.ID.Hex() + " and another one answer that (a person holds the task on it, so the word of one is not enough)"
		record = "the comments of the two models"
	} else if t.AnswerOf(ask) == taskmodel.ModelClaude {
		who = "a session of Claude answer it (Codex holds the task on it)"
	}
	no := errx.Conflict(fmt.Sprintf("the reviews sent %s back %d times in the last 24 hours, so no further one starts before a decision. "+
		"It is asked in comment %[3]s of type decision: have %[4]s, then record what was decided with ask_owner, "+
		"with %[5]s in positions. A decision in other words counts when one of its comments names %[3]s. Then one more review can start",
		t.Key, len(backs), ask.ID.Hex(), who, record))
	return &reaction.NotNow{Why: no.Error(), Err: no}
}

// LimitOfBacks is withinRounds for the reviews that a Claude run does.
func (s *CommitReviews) LimitOfBacks(ctx context.Context, t *taskmodel.Task) error {
	comments, err := s.Comments.FindByTaskID(ctx, t.ID)
	if err != nil {
		return fmt.Errorf("load the comments of %s: %w", t.Key, err)
	}
	return s.withinRounds(ctx, t, comments)
}
