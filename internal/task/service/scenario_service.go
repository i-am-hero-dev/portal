package service

import (
	"context"
	"fmt"

	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/safehttp"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ task.ScenarioEditor = (*TaskService)(nil)

// scenarioStore is the storage write for scenarios; the Mongo storage has
// it (kept off task.Storage so its mocks stay as they are).
type scenarioStore interface {
	SetScenarios(ctx context.Context, taskID bson.ObjectID, prevSeq int, list []model.Scenario, seq int, log []model.ScenarioChange) error
}

// answersStore keeps the latest report's answers on the task (HERO-141).
type answersStore interface {
	SetLastAnswers(ctx context.Context, taskID bson.ObjectID, answers []model.ScenarioResult, by string) error
}

// RecordAnswers stores a report's scenario answers on its task, so lists
// can score it. A storage without it records nothing.
func (s *TaskService) RecordAnswers(ctx context.Context, taskID string, answers []model.ScenarioResult) error {
	store, ok := s.storage.(answersStore)
	if !ok {
		return nil
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return task.ErrTaskNotFound
	}
	// The sender is kept so the owner's verdicts can be counted per agent.
	by := ""
	if who := actor.FromContext(ctx, tenant.MustGet(ctx)); who.Type == actor.TypeAgent {
		by = who.Name
	}
	return store.SetLastAnswers(ctx, oid, answers, by)
}

// prodURLCheck checks a @prod URL resolves to a public address; tests
// replace it (no DNS in unit tests).
var prodURLCheck = safehttp.ResolvesPublic

// SetScenarios replaces the task's scenarios (see task.ScenarioEditor). The
// agent that held the task's claim in this work cycle is refused: the scenarios are what its
// work is checked against, so it must not rewrite them.
func (s *TaskService) SetScenarios(ctx context.Context, taskID string, items []task.ScenarioInput) (*model.Task, error) {
	store, ok := s.storage.(scenarioStore)
	if !ok {
		return nil, fmt.Errorf("this storage cannot keep scenarios")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	now := utc.Now()
	if heldClaimThisCycle(t, who, now) {
		return nil, errx.Forbidden("you held this task's claim in this work cycle: its scenarios are what your work is checked against, so only the owner or their author can change them")
	}
	list, seq, log, err := mergeScenarios(ctx, t, items, who, now)
	if err != nil {
		return nil, err
	}
	if len(log) == 0 {
		return t, nil // nothing changed
	}
	if err = store.SetScenarios(ctx, oid, t.ScenarioSeq, list, seq, log); err != nil {
		return nil, err
	}
	fresh, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh) // open pages show the new scenarios
	return fresh, nil
}

// mergeScenarios builds the new list from the old one and items, and the
// history entries for what changed.
func mergeScenarios(ctx context.Context, t *model.Task, items []task.ScenarioInput, who actor.Actor, now time.Time) ([]model.Scenario, int, []model.ScenarioChange, error) {
	if len(items) > model.MaxScenarios {
		return nil, 0, nil, errx.Validation(fmt.Sprintf("at most %d scenarios per task", model.MaxScenarios))
	}
	by := whoName(who)
	old := map[string]model.Scenario{}
	for i := range t.Scenarios {
		old[t.Scenarios[i].ID] = t.Scenarios[i]
	}
	seq := t.ScenarioSeq
	seen := map[string]bool{}
	var list []model.Scenario
	var log []model.ScenarioChange
	newN := 0
	for _, in := range items {
		label := in.ID // what the error names: the id, or "new scenario N"
		if in.ID == "" {
			newN++
			label = fmt.Sprintf("new scenario %d", newN)
		}
		p, err := model.ParseScenario(in.Text)
		if err != nil {
			return nil, 0, nil, errx.Validation(label + ": " + err.Error())
		}
		if p.URL != "" {
			if err := prodURLCheck(ctx, p.URL); err != nil {
				return nil, 0, nil, errx.Validation(label + ": the @prod URL is refused: " + err.Error())
			}
		}
		if in.ID == "" {
			seq++
			sc := model.Scenario{ID: fmt.Sprintf("S%d", seq), Text: in.Text, Tag: p.Tag, AuthorID: who.ID, AuthorName: by, CreatedAt: now, UpdatedAt: now}
			list = append(list, sc)
			log = append(log, model.ScenarioChange{ID: sc.ID, Action: model.ScenarioAdded, After: in.Text, By: by, At: now})
			continue
		}
		sc, ok := old[in.ID]
		if !ok || seen[in.ID] {
			return nil, 0, nil, errx.Validation(fmt.Sprintf("unknown or repeated scenario id %q", in.ID))
		}
		seen[in.ID] = true
		if sc.Text != in.Text {
			log = append(log, model.ScenarioChange{ID: sc.ID, Action: model.ScenarioEdited, Before: sc.Text, After: in.Text, By: by, At: now})
			sc.Text, sc.Tag, sc.UpdatedAt = in.Text, p.Tag, now
		}
		list = append(list, sc)
	}
	for i := range t.Scenarios {
		if sc := &t.Scenarios[i]; !seen[sc.ID] {
			log = append(log, model.ScenarioChange{ID: sc.ID, Action: model.ScenarioRemoved, Before: sc.Text, By: by, At: now})
		}
	}
	return list, seq, log, nil
}

// whoName is the history name of an actor: the agent's name, else "you".
func whoName(a actor.Actor) string {
	if a.Type == actor.TypeAgent && a.Name != "" {
		return a.Name
	}
	return "you"
}
