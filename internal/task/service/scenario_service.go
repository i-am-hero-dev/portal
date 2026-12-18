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
	SetScenarios(ctx context.Context, taskID bson.ObjectID, prevRev int, list []model.Scenario, seq int, log []model.ScenarioChange) error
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
// agent that held the task's claim in this work cycle may only add: the
// scenarios are what its work is checked against, so it must not change or
// remove one.
func (s *TaskService) SetScenarios(ctx context.Context, taskID string, items []task.ScenarioInput) (*model.Task, error) {
	store, ok := s.storage.(scenarioStore)
	if !ok {
		return nil, fmt.Errorf("this storage cannot keep scenarios")
	}
	p, err := s.planScenarios(ctx, taskID, items)
	if err != nil {
		return nil, err
	}
	t, oid, list, seq, log := p.task, p.oid, p.list, p.seq, p.log
	if len(log) == 0 {
		return t, nil // nothing changed
	}
	if err = store.SetScenarios(ctx, oid, t.ScenarioRev, list, seq, log); err != nil {
		return nil, err
	}
	fresh, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh) // open pages show the new scenarios
	return fresh, nil
}

// CheckScenarios runs every check SetScenarios runs (task, claim rule,
// texts, ids) and stores nothing. update_task calls it before it writes any
// field, so a refused scenario list leaves the whole task as it was.
func (s *TaskService) CheckScenarios(ctx context.Context, taskID string, items []task.ScenarioInput) error {
	_, err := s.planScenarios(ctx, taskID, items)
	return err
}

// scenarioPlan is a new scenario list with its history entries, built but
// not stored.
type scenarioPlan struct {
	task *model.Task
	oid  bson.ObjectID
	list []model.Scenario
	seq  int
	log  []model.ScenarioChange
}

// planScenarios loads the task and builds the new scenario list and its
// history entries without storing them.
func (s *TaskService) planScenarios(ctx context.Context, taskID string, items []task.ScenarioInput) (*scenarioPlan, error) {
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
	list, seq, log, err := mergeScenarios(ctx, t, items, who, now)
	if err != nil {
		return nil, err
	}
	// The agent that held the claim this cycle is judged against these
	// scenarios: it may add to them but never change or remove one.
	if heldClaimThisCycle(t, who, now) {
		if err := onlyAdds(log); err != nil {
			return nil, err
		}
	}
	return &scenarioPlan{task: t, oid: oid, list: list, seq: seq, log: log}, nil
}

// mergeScenarios builds the new list from the old one and items, and the
// history entries for what changed.
func mergeScenarios(ctx context.Context, t *model.Task, items []task.ScenarioInput, who actor.Actor, now time.Time) ([]model.Scenario, int, []model.ScenarioChange, error) {
	if len(items) > model.MaxScenarios {
		return nil, 0, nil, errx.Validation(fmt.Sprintf("at most %d scenarios per task", model.MaxScenarios))
	}
	by := whoName(who)
	during := sameSessionHeldClaim(t, who, now)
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
			sc := model.Scenario{ID: fmt.Sprintf("S%d", seq), Text: in.Text, Tag: p.Tag, AuthorID: who.ID, AuthorName: by, CreatedAt: now, UpdatedAt: now, AddedDuringWork: during}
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
			if who.Type == actor.TypeUser {
				sc.AddedDuringWork = false // the owner rewrote it: it is theirs now
			}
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
	// The system (a background job) is named too: "you" would claim the owner wrote it.
	if (a.Type == actor.TypeAgent || a.Type == actor.TypeSystem) && a.Name != "" {
		return a.Name
	}
	return "you"
}
