package service

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

func (m *scenarioMem) SetVerdict(_ context.Context, _ bson.ObjectID, id string, v *model.ScenarioVerdict, log model.ScenarioChange) error {
	m.t.Verdicts = slices.DeleteFunc(slices.Clone(m.t.Verdicts), func(x model.ScenarioVerdict) bool { return x.ID == id })
	if v != nil {
		m.t.Verdicts = append(m.t.Verdicts, *v)
	}
	m.t.ScenarioHistory = append(m.t.ScenarioHistory, log)
	return nil
}

func TestSetVerdict_OwnerJudgesTasksInReview(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview,
		Scenarios:   []model.Scenario{{ID: "S1"}, {ID: "S2"}},
		LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "ui"}}}
	svc, mem := newScenarioFixture(t, tk)
	ctx := testCtx()

	got, err := svc.SetVerdict(ctx, tk.ID.Hex(), "S1", model.VerdictAccepted, "looks right")
	require.NoError(t, err)
	require.Equal(t, "pass/ui", got.VerdictOf("S1").Claimed, "what the agent claimed is kept")
	_, err = svc.SetVerdict(ctx, tk.ID.Hex(), "S1", model.VerdictRejected, "wrong at 390px")
	require.NoError(t, err)
	require.Len(t, mem.t.Verdicts, 1, "one verdict per scenario")
	require.Equal(t, model.VerdictRejected, mem.t.Verdicts[0].Verdict)
	require.Equal(t, []string{"accepted", "rejected"}, []string{mem.t.ScenarioHistory[0].Action, mem.t.ScenarioHistory[1].Action})

	agent := actor.Set(ctx, actor.Actor{ID: "tok", Type: actor.TypeAgent, Name: "Claude"})
	_, err = svc.SetVerdict(agent, tk.ID.Hex(), "S2", model.VerdictAccepted, "")
	var de *errx.Error
	require.ErrorAs(t, err, &de)
	require.Equal(t, errx.KindForbidden, de.Kind(), "an agent cannot accept its own work")

	_, err = svc.SetVerdict(ctx, tk.ID.Hex(), "S9", model.VerdictAccepted, "")
	require.ErrorContains(t, err, "no scenario S9")
	mem.t.Status = model.StatusInProgress
	_, err = svc.SetVerdict(ctx, tk.ID.Hex(), "S2", model.VerdictAccepted, "")
	require.ErrorContains(t, err, "in review or done")
}

func TestSetVerdict_MachineOverriddenClaimStaysOutOfCalibration(t *testing.T) {
	ciText := "@ci\nScenario: tests\n  Then green\n  And check: build"
	tk := &model.Task{ID: bson.NewObjectID(), Status: model.StatusReview,
		Scenarios:   []model.Scenario{{ID: "S1", Tag: "ci", Text: ciText}},
		CIChecks:    []model.CICheck{{ScenarioID: "S1", Name: "build", Pass: false}},
		LastAnswers: []model.ScenarioResult{{ID: "S1", Result: "pass", EvidenceKind: "reasoning", Confidence: 95}}}
	svc, _ := newScenarioFixture(t, tk)
	got, err := svc.SetVerdict(testCtx(), tk.ID.Hex(), "S1", model.VerdictRejected, "")
	require.NoError(t, err)
	require.Empty(t, got.VerdictOf("S1").Claimed, "GitHub overrode the agent: its claim is not judged")
}
