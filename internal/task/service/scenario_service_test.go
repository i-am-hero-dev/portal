package service

import (
	"context"
	"errors"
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
}

func (m *scenarioMem) SetScenarios(_ context.Context, _ bson.ObjectID, prevSeq int, list []model.Scenario, seq int, log []model.ScenarioChange) error {
	if m.t.ScenarioSeq != prevSeq {
		return errx.Conflict("changed meanwhile")
	}
	m.t.Scenarios, m.t.ScenarioSeq = list, seq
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
	prev := prodURLCheck
	prodURLCheck = func(_ context.Context, u string) error {
		if u == "https://internal.example/x" {
			return errors.New("resolves to a private address")
		}
		return nil
	}
	t.Cleanup(func() { prodURLCheck = prev })
	return svc, mem
}

const scenA = "Scenario: a\nThen it works"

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

func TestSetScenarios_ClaimHolderIsRefused(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Claim: &model.Claim{ActorID: "tok-1", ExpiresAt: utc.Now().Add(time.Hour)}}
	svc, _ := newScenarioFixture(t, tk)
	holder := actor.Set(testCtx(), actor.Actor{ID: "tok-1", Type: actor.TypeAgent, Name: "Claude"})
	_, err := svc.SetScenarios(holder, tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}})
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind())

	other := actor.Set(testCtx(), actor.Actor{ID: "tok-2", Type: actor.TypeAgent, Name: "Author"})
	_, err = svc.SetScenarios(other, tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}})
	require.NoError(t, err, "another agent (the author) may")
	_, err = svc.SetScenarios(testCtx(), tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}})
	require.NoError(t, err, "the owner may")
}

// release_task then edit, and a second token of the same agent, no longer
// get around the guard (HERO-263).
func TestSetScenarios_ClaimThisCycleIsRefusedAfterRelease(t *testing.T) {
	now := utc.Now()
	claimed := model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: "tok-1", ByType: "agent", ByName: "Claude", At: now.Add(-time.Hour)}
	released := model.ClaimEvent{Action: model.ClaimActionReleased, ByID: "tok-1", ByType: "agent", ByName: "Claude", At: now.Add(-time.Minute)}
	tk := &model.Task{ID: bson.NewObjectID(), ClaimLog: []model.ClaimEvent{claimed, released}}
	svc, _ := newScenarioFixture(t, tk)
	forbidden := func(err error) {
		t.Helper()
		var de *errx.Error
		require.ErrorAs(t, err, &de)
		require.Equal(t, errx.KindForbidden, de.Kind())
	}
	items := []task.ScenarioInput{{Text: scenA}}
	same := actor.Set(testCtx(), actor.Actor{ID: "tok-1", Type: actor.TypeAgent, Name: "Claude"})
	_, err := svc.SetScenarios(same, tk.ID.Hex(), items)
	forbidden(err)
	second := actor.Set(testCtx(), actor.Actor{ID: "tok-9", Type: actor.TypeAgent, Name: "Claude"})
	_, err = svc.SetScenarios(second, tk.ID.Hex(), items)
	forbidden(err)
	author := actor.Set(testCtx(), actor.Actor{ID: "tok-2", Type: actor.TypeAgent, Name: "Author"})
	_, err = svc.SetScenarios(author, tk.ID.Hex(), items)
	require.NoError(t, err, "an agent that never held the claim may")
	_, err = svc.SetScenarios(testCtx(), tk.ID.Hex(), items)
	require.NoError(t, err, "the owner may")

	// The agent moving the task to todo itself does not start a new cycle
	// (HERO-263 review: release → own move to todo → edit → claim).
	tk.StatusHistory = []model.StatusChange{{From: model.StatusInProgress, To: model.StatusTodo, ChangedAt: now.Add(-30 * time.Second), ActorType: "agent", ActorName: "Claude", ChangedBy: "tok-1"}}
	_, err = svc.SetScenarios(same, tk.ID.Hex(), items)
	forbidden(err)

	// A new cycle (a person moved the task back to todo after the claim) starts clean.
	tk.StatusHistory = append(tk.StatusHistory, model.StatusChange{From: model.StatusReview, To: model.StatusTodo, ChangedAt: now, ActorType: "user"})
	_, err = svc.SetScenarios(same, tk.ID.Hex(), []task.ScenarioInput{{Text: scenA}, {Text: "Scenario: c\nThen ok"}})
	require.NoError(t, err)
}

func TestSetScenarios_Refusals(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID()}
	svc, _ := newScenarioFixture(t, tk)
	for name, items := range map[string][]task.ScenarioInput{
		"no then":     {{Text: "Scenario: x"}},
		"unknown id":  {{ID: "S9", Text: scenA}},
		"private url": {{Text: "@prod\nScenario: up\nThen ok\nGET https://internal.example/x\nexpect status 200"}},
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
