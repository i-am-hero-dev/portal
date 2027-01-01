package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// scenarioMem is mockStorage plus an in-memory SetScenarios over one task.
type scenarioMem struct {
	*mockStorage
	t *model.Task
	// beforeVerdict runs after the task was read, before the verdict is stored.
	beforeVerdict func(*model.Task)
}

func (m *scenarioMem) SetScenarios(_ context.Context, _ bson.ObjectID, prevRev int, list []model.Scenario, seq int, log []model.ScenarioChange) error {
	if m.t.ScenarioRev != prevRev {
		return errx.Conflict("changed meanwhile")
	}
	m.t.Scenarios, m.t.ScenarioSeq, m.t.ScenarioRev = list, seq, prevRev+1
	m.t.ScenarioHistory = append(m.t.ScenarioHistory, log...)
	return nil
}

func newScenarioFixture(t *testing.T, tk *model.Task) (*TaskService, *scenarioMem) {
	t.Helper()
	mem := &scenarioMem{mockStorage: &mockStorage{}, t: tk}
	mem.findByIDFn = func(context.Context, bson.ObjectID) (*model.Task, error) {
		cp := *mem.t
		return &cp, nil
	}
	svc, _ := newTestService(t, mem, &mockProjectStorage{})
	return svc, mem
}

const (
	scenA = "Scenario: a\nThen it works"
	scenB = "Scenario: b\nThen it shows"
	scenC = "Scenario: c\nThen it holds"
)

// requireForbidden: err is a 403 whose text contains want.
func requireForbidden(t *testing.T, err error, want string) {
	t.Helper()
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind())
	require.Contains(t, err.Error(), want)
}

func scenarioIDs(list []model.Scenario) []string {
	ids := make([]string, 0, len(list))
	for i := range list {
		ids = append(ids, list[i].ID)
	}
	return ids
}

func TestSetScenarios_AddEditRemoveWithHistory(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID()}
	svc, mem := newScenarioFixture(t, tk)
	ctx := testCtx()

	got, err := svc.SetScenarios(ctx, tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}, {Text: "@ui\nScenario: b\nThen it shows"}})
	require.NoError(t, err)
	require.Len(t, got.Scenarios, 2)
	require.Equal(t, "S1", got.Scenarios[0].ID)
	require.Equal(t, "ui", got.Scenarios[1].Tag)

	_, err = svc.SetScenarios(ctx, tk.ID.Hex(), []task.ScenarioInput{{ID: "S2", Text: "@ui\nScenario: b2\nThen it shows"}})
	require.NoError(t, err)
	_, err = svc.SetScenarios(ctx, tk.ID.Hex(), []task.ScenarioInput{{ID: "S2", Text: "@ui\nScenario: b2\nThen it shows"}, {Text: scenA}})
	require.NoError(t, err)
	require.Equal(t, "S3", mem.t.Scenarios[1].ID, "ids are never reused")
	actions := make([]string, 0, len(mem.t.ScenarioHistory))
	for _, c := range mem.t.ScenarioHistory {
		actions = append(actions, c.ID+" "+c.Action)
	}
	require.Equal(t, []string{"S1 added", "S2 added", "S2 edited", "S1 removed", "S3 added"}, actions)
	require.Equal(t, "Scenario: a\nThen it works", mem.t.ScenarioHistory[3].Before)
}

// The agent holding the claim may add scenarios but never change or remove
// one, and the refusal names what it would change.
func TestScenarioGuard_AddAllowedChangeRemoveRefused(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Claim: &model.Claim{ActorID: "tok-1", ExpiresAt: utc.Now().Add(time.Hour)}}
	svc, mem := newScenarioFixture(t, tk)
	_, err := svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}, {Text: scenB}})
	require.NoError(t, err, "the owner writes S1 and S2")

	holder := actor.Set(testCtx(), actor.Actor{ID: "tok-1", Type: actor.TypeAgent, Name: "Claude"})
	got, err := svc.SetScenarios(holder, tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: scenA}, {ID: "S2", Text: scenB}, {Text: scenC}})
	require.NoError(t, err, "adding keeps S1 and S2 as they are")
	require.Equal(t, []string{"S1", "S2", "S3"}, scenarioIDs(got.Scenarios))

	_, err = svc.SetScenarios(holder, tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: "Scenario: a\nThen anything"}, {ID: "S2", Text: scenB}, {ID: "S3", Text: scenC}})
	requireForbidden(t, err, "S1 would change")
	_, err = svc.SetScenarios(holder, tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: scenA}})
	requireForbidden(t, err, "S2, S3 would be removed")
	require.Equal(t, []string{"S1", "S2", "S3"}, scenarioIDs(mem.t.Scenarios), "a refused call stores nothing")

	other := actor.Set(testCtx(), actor.Actor{ID: "tok-2", Type: actor.TypeAgent, Name: "Author"})
	_, err = svc.SetScenarios(other, tk.ID.Hex(), []task.ScenarioInput{{ID: "S1", Text: "Scenario: a\nThen anything"}})
	require.NoError(t, err, "another agent (the author) may change and remove")
	_, err = svc.SetScenarios(testCtx(), tk.ID.Hex(), nil)
	require.NoError(t, err, "the owner may remove all")
}

// release_task then edit, a second token of the same agent, and the
// agent's own move to todo still do not let it change a scenario
// only a person moving the task to todo starts a new cycle.
func TestScenarioGuard_BypassesStayClosed(t *testing.T) {
	now := utc.Now()
	claimed := model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: "tok-1", ByType: "agent", ByName: "Claude", At: now.Add(-time.Hour)}
	released := model.ClaimEvent{Action: model.ClaimActionReleased, ByID: "tok-1", ByType: "agent", ByName: "Claude", At: now.Add(-time.Minute)}
	tk := &model.Task{
		ID: bson.NewObjectID(), ClaimLog: []model.ClaimEvent{claimed, released},
		Scenarios: []model.Scenario{{ID: "S1", Text: scenA, Tag: "manual"}}, ScenarioSeq: 1,
	}
	svc, _ := newScenarioFixture(t, tk)
	change := []task.ScenarioInput{{ID: "S1", Text: "Scenario: a\nThen anything"}}
	same := actor.Set(testCtx(), actor.Actor{ID: "tok-1", Type: actor.TypeAgent, Name: "Claude"})
	_, err := svc.SetScenarios(same, tk.ID.Hex(), change)
	requireForbidden(t, err, "S1 would change")
	second := actor.Set(testCtx(), actor.Actor{ID: "tok-9", Type: actor.TypeAgent, Name: "Claude"})
	_, err = svc.SetScenarios(second, tk.ID.Hex(), change)
	requireForbidden(t, err, "S1 would change")
	session := actor.Set(testCtx(), actor.Actor{ID: "tok-1#other-session", Type: actor.TypeAgent, Name: "Claude"})
	_, err = svc.SetScenarios(session, tk.ID.Hex(), change)
	requireForbidden(t, err, "S1 would change")

	// The agent moving the task to todo itself does not start a new cycle.
	tk.StatusHistory = []model.StatusChange{{From: model.StatusInProgress, To: model.StatusTodo, ChangedAt: now.Add(-30 * time.Second), ActorType: "agent", ActorName: "Claude", ChangedBy: "tok-1"}}
	_, err = svc.SetScenarios(same, tk.ID.Hex(), change)
	requireForbidden(t, err, "S1 would change")

	// A new cycle (a person moved the task back to todo after the claim) starts clean.
	tk.StatusHistory = append(tk.StatusHistory, model.StatusChange{From: model.StatusReview, To: model.StatusTodo, ChangedAt: now, ActorType: "user"})
	_, err = svc.SetScenarios(same, tk.ID.Hex(), change)
	require.NoError(t, err)
}

func TestSetScenarios_Refusals(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID()}
	svc, _ := newScenarioFixture(t, tk)
	for name, items := range map[string][]task.ScenarioInput{
		"no then":     {{Text: "Scenario: x"}},
		"unknown id":  {{ID: "S9", Text: scenA}},
		"private url": {{Text: "@prod\nScenario: up\nThen ok\nGET https://127.0.0.1/x\nexpect status 200"}},
	} {
		_, err := svc.SetScenarios(testCtx(), tk.ID.Hex(), items)
		var de *errx.Error
		require.ErrorAs(t, err, &de, name)
		require.Equal(t, errx.KindValidation, de.Kind(), name)
	}
	many := make([]task.ScenarioInput, model.MaxScenarios+1)
	for i := range many {
		many[i] = task.ScenarioInput{Text: scenA}
	}
	_, err := svc.SetScenarios(testCtx(), tk.ID.Hex(), many)
	require.ErrorContains(t, err, "at most")
}

func TestSetScenarios_ValidatesProdURLWithoutDNS(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID()}
	svc, _ := newScenarioFixture(t, tk)
	_, err := svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{
		{Text: "@prod\nScenario: up\nThen GET https://service.example.test/health\nexpect status 200"},
	})
	require.NoError(t, err)
}
