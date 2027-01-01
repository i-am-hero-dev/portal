package service

import (
	"context"
	"errors"
	"slices"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// maxAnswerTries is how often an answer is stored again because the scenarios changed
// between the read and the write.
const maxAnswerTries = 5

// answerWithScenario stores the answer that q carries with what it does to the scenarios
// of t, in the one write that store does. When only the scenarios changed meanwhile, it
// reads the task again: an answer of the owner is not lost to an edit of the list. It
// returns the task to go on with for the next answer.
func (s *TaskService) answerWithScenario(ctx context.Context, t *model.Task, q *model.Question, store func(*model.ScenarioWrite) error) (*model.Task, error) {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	for try := 1; ; try++ {
		if err := checkReplaces(t, q, who); err != nil {
			return t, err
		}
		w := signDecided(ctx, t.WithDecisions([]model.Question{*q}, who.ID, whoName(who), utc.Now()))
		err := store(w)
		if err == nil {
			if w == nil {
				return t, nil
			}
			next := *t
			next.Scenarios, next.ScenarioSeq, next.ScenarioRev = w.List, w.Seq, w.Rev+1
			return &next, nil
		}
		var de *errx.Error
		if w == nil || try == maxAnswerTries || !errors.As(err, &de) || de.Kind() != errx.KindConflict {
			return t, err
		}
		fresh, rerr := s.storage.FindByID(ctx, t.ID)
		if rerr != nil {
			return t, errors.Join(err, rerr) // still a refusal: nothing is stored
		}
		if now := fresh.Question(q.ID); now == nil || !now.Open() || now.InTriage() || fresh.ScenarioRev == t.ScenarioRev {
			return t, err // the question is the reason
		}
		t = fresh
	}
}

// checkReplaces refuses a question that replaces what was not decided and, once it has an
// answer, one that puts something else in place of what the owner said: an agreement of
// two models, or words from a chat that the agent wrote down whose work is held against it.
func checkReplaces(t *model.Task, q *model.Question, who actor.Actor) error {
	if q.Replaces == "" {
		return nil
	}
	old := t.Question(q.Replaces)
	if old == nil || old.AnsweredAt == nil {
		return errx.Validation("replaces: " + q.Replaces + " is no answered question of this task. Nothing was stored")
	}
	if q.AnsweredAt == nil || !t.OwnerDecidedOn(old) {
		return nil
	}
	const ask = ". Ask the owner on the task: a question with replaces and owner_hands (kind access), without answer. Nothing was stored"
	switch {
	case q.AnsweredWith == model.AnswerAgreed:
		return errx.Forbidden("the owner decided " + old.ID + ": two models do not change that" + ask)
	case q.AnsweredWith == model.AnswerChat && heldClaimThisCycle(t, who):
		return errx.Forbidden("the owner decided " + old.ID + " and you held this task's claim in this work cycle: you may not replace it in the owner's name" + ask)
	}
	return nil
}

// publishAnswered refreshes the open pages after an answer, and the goal of a session at
// work when it brought a scenario.
func (s *TaskService) publishAnswered(ctx context.Context, fresh *model.Task, answered []model.Question) {
	decided := slices.ContainsFunc(answered, func(q model.Question) bool { return q.OwnerDecided() }) //nolint:gocritic // a few answers
	// An answer that replaces another moves the revision of the scenarios also when it adds none
	// (model.Task.WithDecisions): a page that kept the old one could store no verdict.
	replaces := slices.ContainsFunc(answered, func(q model.Question) bool { return q.Replaces != "" && q.AnsweredAt != nil }) //nolint:gocritic // a few answers
	panels := []string{"questions"}
	if decided || replaces {
		panels = append(panels, "scenarios", "report")
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh, panels...)
	if decided {
		s.refreshHostedGoal(ctx, fresh)
	}
}
