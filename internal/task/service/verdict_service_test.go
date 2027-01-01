package service

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

func (m *scenarioMem) SetVerdict(_ context.Context, _ bson.ObjectID, revs model.ScenarioRevs, id string, v *model.ScenarioVerdict, log model.ScenarioChange) error {
	if f := m.beforeVerdict; f != nil {
		f(m.t)
	}
	if revs != m.t.ScenarioRevs() {
		return task.ErrAnswersChanged
	}
	m.t.Verdicts = slices.DeleteFunc(slices.Clone(m.t.Verdicts), func(x model.ScenarioVerdict) bool { return x.ID == id })
	if v != nil {
		m.t.Verdicts = append(m.t.Verdicts, *v)
	}
	m.t.ScenarioHistory = append(m.t.ScenarioHistory, log)
	return nil
}

// What the owner judges changes before the verdict is stored: the answers, the text or a check.
func TestSetVerdict_TheScenariosChangedMeanwhile(t *testing.T) {
	for name, change := range map[string]func(t *model.Task){
		"answers deleted":  func(t *model.Task) { t.LastAnswers, t.AnswersRev = nil, t.AnswersRev+1 },
		"answers replaced": func(t *model.Task) { t.LastAnswers[0].Result, t.AnswersRev = "fail", t.AnswersRev+1 },
		"text edited":      func(t *model.Task) { t.Scenarios[0].Text, t.ScenarioRev = "other", t.ScenarioRev+1 },
		"checked":          func(t *model.Task) { t.ChecksRev++ },
	} {
		tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, Scenarios: []model.Scenario{{ID: "S1"}},
			LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass"}}}
		svc, mem := newScenarioFixture(t, tk)
		mem.beforeVerdict = change
		_, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), model.ScenarioRevs{}, "S1", model.VerdictAccepted, "")
		require.ErrorIs(t, err, task.ErrVerdictOutdated, name)
		require.Empty(t, mem.t.Verdicts, name)
		require.Empty(t, mem.t.ScenarioHistory, name)
	}
}

// The page showed something else than the task has when the verdict comes in.
func TestSetVerdict_OnAnOlderPage(t *testing.T) {
	now := model.ScenarioRevs{Answers: 3, Scenarios: 2, Checks: 1}
	for _, verdict := range []string{model.VerdictAccepted, model.VerdictRejected, ""} {
		for _, seen := range []model.ScenarioRevs{{}, {Answers: 2, Scenarios: 2, Checks: 1}, {Answers: 4, Scenarios: 2, Checks: 1},
			{Answers: 3, Scenarios: 1, Checks: 1}, {Answers: 3, Scenarios: 2}, {Answers: 2, Scenarios: 3, Checks: 1}} {
			tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview, Scenarios: []model.Scenario{{ID: "S1"}},
				AnswersRev: now.Answers, ScenarioRev: now.Scenarios, ChecksRev: now.Checks,
				Verdicts: []model.ScenarioVerdict{{ID: "S1", Verdict: model.VerdictRejected, Note: "before"}}}
			svc, mem := newScenarioFixture(t, tk)
			_, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), seen, "S1", verdict, "")
			require.ErrorIs(t, err, task.ErrVerdictOutdated, seen.String())
			require.Equal(t, "before", mem.t.Verdicts[0].Note)
			require.Empty(t, mem.t.ScenarioHistory)
			_, err = svc.SetVerdict(testCtx(), tk.ID.Hex(), now, "S1", verdict, "")
			require.NoError(t, err, "what the task has now")
		}
	}
}

func TestSetVerdict_OwnerJudgesTasksInReview(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview,
		Scenarios:   []model.Scenario{{ID: "S1"}, {ID: "S2"}},
		LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "ui"}}}
	svc, mem := newScenarioFixture(t, tk)
	ctx := testCtx()

	got, err := svc.SetVerdict(ctx, tk.ID.Hex(), model.ScenarioRevs{}, "S1", model.VerdictAccepted, "looks right")
	require.NoError(t, err)
	require.Equal(t, "pass/ui", got.VerdictOf("S1").Claimed, "what the agent claimed is kept")
	_, err = svc.SetVerdict(ctx, tk.ID.Hex(), model.ScenarioRevs{}, "S1", model.VerdictRejected, "wrong at 390px")
	require.NoError(t, err)
	require.Len(t, mem.t.Verdicts, 1, "one verdict per scenario")
	require.Equal(t, model.VerdictRejected, mem.t.Verdicts[0].Verdict)
	require.Equal(t, []string{"accepted", "rejected"}, []string{mem.t.ScenarioHistory[0].Action, mem.t.ScenarioHistory[1].Action})

	agent := actor.Set(ctx, actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	_, err = svc.SetVerdict(agent, tk.ID.Hex(), model.ScenarioRevs{}, "S2", model.VerdictAccepted, "")
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind(), "an agent cannot accept its own work")

	_, err = svc.SetVerdict(ctx, tk.ID.Hex(), model.ScenarioRevs{}, "S9", model.VerdictAccepted, "")
	require.ErrorContains(t, err, "no scenario S9")
	mem.t.Status = model.StatusInProgress
	_, err = svc.SetVerdict(ctx, tk.ID.Hex(), model.ScenarioRevs{}, "S2", model.VerdictAccepted, "")
	require.ErrorContains(t, err, "in review or done")
}

func TestSetVerdict_MachineOverriddenClaimStaysOutOfCalibration(t *testing.T) {
	ciText := "@ci\nScenario: tests\n  Then green\n  And check: build"
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview,
		Scenarios:   []model.Scenario{{ID: "S1", Tag: "ci", Text: ciText}},
		CIChecks:    []model.CICheck{{ScenarioID: "S1", Name: "build", Pass: false}},
		LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "reasoning", Confidence: 95}}}
	svc, _ := newScenarioFixture(t, tk)
	got, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), model.ScenarioRevs{}, "S1", model.VerdictRejected, "")
	require.NoError(t, err)
	require.Empty(t, got.VerdictOf("S1").Claimed, "GitHub overrode the agent: its claim is not judged")
}
