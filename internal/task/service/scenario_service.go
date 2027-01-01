package service

import (
	"cmp"
	"context"
	"fmt"

	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/answerby"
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
	return s.storeScenarios(ctx, store, p)
}

// storeScenarios writes a plan, unless the scenarios changed since it was made.
func (s *TaskService) storeScenarios(ctx context.Context, store scenarioStore, p *scenarioPlan) (*model.Task, error) {
	t, oid, list, seq, log := p.task, p.oid, p.list, p.seq, p.log
	if len(log) == 0 {
		return t, nil // nothing changed
	}
	err := store.SetScenarios(ctx, oid, t.ScenarioRev, list, seq, log)
	if err != nil && !maybeStored(err) {
		return nil, err
	}
	last := *t
	if err == nil {
		last.Scenarios, last.ScenarioSeq, last.ScenarioRev = list, seq, t.ScenarioRev+1
	}
	ctx = answerby.PastRequest(ctx) // the scenarios are stored, also when the caller is gone
	fresh, readErr := s.reread(ctx, &last)
	// Open pages show the new scenarios. With the old revision the owner's next verdict there
	// would be refused, and a retry finds nothing changed and tells nobody.
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), fresh, "scenarios", "report")
	if fresh.ScenarioRev != t.ScenarioRev {
		s.notifyContentChanged(ctx, fresh)
		s.refreshHostedGoal(ctx, fresh)
	}
	if err = cmp.Or(err, readErr); err != nil {
		return nil, err
	}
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
	return planOn(ctx, t, items)
}

// planOn builds the plan on the task as it was read: what it stores is based on
// that same read.
func planOn(ctx context.Context, t *model.Task, items []task.ScenarioInput) (*scenarioPlan, error) {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	now := utc.Now()
	list, seq, log, err := mergeScenarios(t, items, who, now)
	if err != nil {
		return nil, err
	}
	signScenarios(ctx, log)
	// The agent that held the claim this cycle is judged against these
	// scenarios: it may add to them but never change or remove one.
	if heldClaimThisCycle(t, who) {
		if err := onlyAdds(log); err != nil {
			return nil, err
		}
	}
	return &scenarioPlan{task: t, oid: t.ID, list: list, seq: seq, log: log}, nil
}

// mergeScenarios builds the new list from the old one and items, and the
// history entries for what changed.
func mergeScenarios(t *model.Task, items []task.ScenarioInput, who actor.Actor, now time.Time) ([]model.Scenario, int, []model.ScenarioChange, error) {
	by := whoName(who)
	during := sameSessionHeldClaim(t, who)
	old := map[string]model.Scenario{}
	for i := range t.Scenarios {
		old[t.Scenarios[i].ID] = t.Scenarios[i]
	}
	written := 0
	for _, in := range items {
		if sc := old[in.ID]; !sc.Decided() {
			written++
		}
	}
	if written > model.MaxScenarios {
		return nil, 0, nil, errx.Validation(fmt.Sprintf("at most %d scenarios per task", model.MaxScenarios))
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
		if sc := old[in.ID]; sc.Decided() && !seen[in.ID] {
			// The id alone keeps it: a long text comes back cut from the brief view.
			if in.Text != "" && model.SameLines(in.Text) != sc.Text {
				return nil, 0, nil, decidedStays(&sc)
			}
			seen[in.ID] = true
			list = append(list, sc)
			continue
		}
		p, err := model.ParseScenario(in.Text)
		if err != nil {
			return nil, 0, nil, errx.Validation(label + ": " + err.Error())
		}
		// DNS is resolved and checked by the worker at dial time.
		if p.URL != "" {
			if err := safehttp.ValidateWebhookURL(p.URL); err != nil {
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
			if sc.Decided() && who.Type != actor.TypeUser {
				return nil, 0, nil, decidedStays(sc)
			}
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
