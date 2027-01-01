package tierpredict_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
)

var proposal = []Part{
	{ID: "a", Title: "New button colour", Tier: "fix", Covers: "the button"},
	{ID: "b", Title: "CI cache key", Tier: "infra", Covers: "the workflow", After: []string{"a"}},
}

// proposedWithQuestion puts the rig into what an old proposal left behind: a
// proposed run with parts and an open split question on the task.
func (r *rig) proposedWithQuestion(t *testing.T) *Settler {
	t.Helper()
	r.runs.stored(r.in.TaskID, r.in.Gen).TenantID = "u1"
	ok, err := r.store.Move(r.ctx, r.in.TaskID, r.in.Gen, []string{StateRunning}, StateProposed, bson.D{{Key: "parts", Value: proposal}, {Key: "reason", Value: "UI and CI"}})
	require.NoError(t, err)
	require.True(t, ok)
	r.task.Questions = []taskmodel.Question{{ID: "Q1", Text: "Split it into subtasks?", Ref: taskmodel.SplitRefPrefix + r.in.Gen}}
	return &Settler{Tiers: r.p.Tiers, Tasks: r.tasks, Store: r.store, Log: zap.NewNop()}
}

func TestSettler_AppliesTheStrictestTierAndClosesTheQuestion(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	require.NoError(t, s.Run(r.ctx))
	require.NoError(t, s.Run(r.ctx), "a second pass changes nothing")

	assert.Equal(t, "infra", r.predicted())
	assert.Equal(t, StateApplied, r.state(t))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.False(t, tk.Questions[0].Open(), "the question left the owner's list")
	assert.Equal(t, taskmodel.AnswerMoot, tk.Questions[0].AnsweredWith)
	assert.Len(t, tk.Tier.History, 1, "written once")
	assert.Contains(t, tk.Tier.History[0].Reason, "took the strictest (infra)")
}

func TestSettler_ClosedTaskOnlyLosesItsQuestion(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Status = taskmodel.StatusDone
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, "", r.predicted())
	assert.Equal(t, StateDropped, r.state(t))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.False(t, tk.Questions[0].Open())
}

// An owner's tier wins: the proposal is not applied, its run is dropped with
// the reason and its question is closed.
func TestSettler_OwnerTierWinsAndTheRunIsNotMarkedApplied(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Tier = &tasktier.Values{Owner: "fix"}
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, StateDropped, r.state(t))
	run, _ := r.store.Get(r.ctx, r.in.TaskID, r.in.Gen)
	assert.Contains(t, run.Note, "owner decided")
	assert.Equal(t, "", r.predicted())
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.False(t, tk.Questions[0].Open())
}

// A part whose tier the set no longer has cannot be judged: no tier is
// predicted (gates hold on unknown) instead of one that may miss its gate.
func TestSettler_PartTierRemovedFromTheSetPredictsNothing(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.runs.stored(r.in.TaskID, r.in.Gen).Parts = []Part{{ID: "a", Title: "A", Tier: "fix"}, {ID: "b", Title: "B", Tier: "gone"}}
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, "", r.predicted())
	assert.Equal(t, StateApplied, r.state(t))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Contains(t, tk.Tier.History[0].Reason, "none is predicted")
}

// The shape seen on prod: the proposal already wrote its generation on the
// task when it cleared the tier, so the tier is empty and predictedGen is the
// run's. Settling must still store the tier and the history entry.
func TestSettler_WritesEvenWhenTheRunsGenerationIsAlreadyOnTheTask(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Tier = &tasktier.Values{PredictedGen: r.in.Gen}
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, "infra", r.predicted())
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	require.Len(t, tk.Tier.History, 1)
	assert.Contains(t, tk.Tier.History[0].Reason, "took the strictest (infra)")
	assert.Equal(t, StateApplied, r.state(t))
}

// A run the first version of settling marked applied without writing is done
// again once, and then carries a note so a later pass leaves it.
func TestSettler_RedoesARunThatWasMarkedAppliedWithoutAWrite(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Tier = &tasktier.Values{PredictedGen: r.in.Gen}
	run := r.runs.stored(r.in.TaskID, r.in.Gen)
	run.State, run.Model = StateApplied, "claude-haiku-5-5" // as left on prod: the predictor's model, no note
	require.NoError(t, s.Run(r.ctx))
	require.NoError(t, s.Run(r.ctx), "a second pass changes nothing")
	assert.Equal(t, "infra", r.predicted())
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Len(t, tk.Tier.History, 1, "written once")
	assert.Equal(t, StateApplied, r.state(t))
	assert.Equal(t, "settled by the system", r.runs.stored(r.in.TaskID, r.in.Gen).Note)
}

// A prediction that started after the proposal is the newer one: settling
// writes nothing, does not touch its mark, and the newer run still writes.
func TestSettler_NewerPredictionInFlightIsLeftAlone(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Tier = &tasktier.Values{PredictedGen: r.in.Gen, StartedGen: "9newer"}
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, StateDropped, r.state(t))
	assert.Equal(t, "a newer prediction started", r.runs.stored(r.in.TaskID, r.in.Gen).Note)
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Equal(t, "9newer", tk.Tier.StartedGen, "the newer run's mark is intact")
	assert.False(t, tk.Questions[0].Open())

	wrote, err := r.p.Tiers.RecordPredictedGen(r.ctx, tk, "9newer", "fix", "newer run")
	require.NoError(t, err)
	assert.True(t, wrote, "the newer run still writes")
}

// A crash after the write repeats settling under the same generation: one
// history entry, not two, and the run is not dropped as "newer".
func TestSettler_RepeatAfterACrashWritesOnce(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Tier = &tasktier.Values{PredictedGen: r.in.Gen}
	require.NoError(t, s.Run(r.ctx))
	r.runs.stored(r.in.TaskID, r.in.Gen).State = StateProposed // the move to applied was lost
	r.runs.stored(r.in.TaskID, r.in.Gen).Note = ""
	require.NoError(t, s.Run(r.ctx))
	tk, _ := r.tasks.GetByID(r.ctx, r.in.TaskID)
	assert.Len(t, tk.Tier.History, 1)
	assert.Equal(t, StateApplied, r.state(t))
}

// An applied run whose task has its tier (or moved on) is only noted as
// checked: nothing is written and a second pass lists nothing of it.
func TestSettler_AppliedRunWithATierIsOnlyNoted(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	r.task.Tier = &tasktier.Values{PredictedGen: r.in.Gen, Predicted: "fix"}
	run := r.runs.stored(r.in.TaskID, r.in.Gen)
	run.State, run.Model = StateApplied, "claude-haiku-5-5"
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, "fix", r.predicted(), "the tier is untouched")
	assert.Empty(t, r.task.Tier.History)
	assert.Equal(t, NoteChecked, run.Note)
}

func TestSettler_WaitsForTheTierFile(t *testing.T) {
	r := newRig(t, longText)
	s := r.proposedWithQuestion(t)
	tiers := r.tiers
	tiers.reading = true
	require.Error(t, s.Run(r.ctx))
	assert.Equal(t, StateProposed, r.state(t))
	assert.True(t, r.task.Questions[0].Open(), "the question stays")
	tiers.reading = false
	require.NoError(t, s.Run(r.ctx))
	assert.Equal(t, "infra", r.predicted())
}
