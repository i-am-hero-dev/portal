package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/task/model"
)

// UpsertCICheck mirrors the Mongo storage on the in-memory task.
func (m *scenarioMem) UpsertCICheck(_ context.Context, _ bson.ObjectID, c model.CICheck) error { //nolint:gocritic // matches the ciStore interface
	for i := range m.t.CIChecks {
		if m.t.CIChecks[i].ScenarioID == c.ScenarioID {
			m.t.CIChecks[i] = c
			return nil
		}
	}
	m.t.CIChecks = append(m.t.CIChecks, c)
	return nil
}

func TestRecordCheckRun_StoresPassFailAndPublishesOnce(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "HERO-5", Scenarios: []model.Scenario{
		{ID: "S1", Tag: "ci", Text: "@ci\nScenario: tests\nThen green\ncheck: test"},
		{ID: "S2", Tag: "ci", Text: "@ci\nScenario: lint\nThen green\ncheck: lint"},
		{ID: "S3", Tag: "manual", Text: "Scenario: m\nThen y"},
	}}
	svc, mem := newScenarioFixture(t, tk)
	pub := &mockPublisher{}
	svc.publisher = pub
	ctx := testCtx()
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	run := delivery.CheckRun{Name: "test", SHA: "a", Conclusion: "success", URL: "https://github.com/o/r/runs/1", At: at}

	require.NoError(t, svc.RecordCheckRun(ctx, tk.ID, run))
	require.Len(t, mem.t.CIChecks, 1)
	require.Equal(t, "S1", mem.t.CIChecks[0].ScenarioID)
	require.True(t, mem.t.CIChecks[0].Pass)
	require.Len(t, pub.published, 1, "open pages are told")
	require.Equal(t, "task.updated", pub.published[0].EventType)

	require.NoError(t, svc.RecordCheckRun(ctx, tk.ID, run))
	require.Len(t, pub.published, 1, "a re-delivery stores and publishes nothing")

	run.Name, run.Conclusion = "lint", "failure"
	run.At = at.Add(time.Minute)
	require.NoError(t, svc.RecordCheckRun(ctx, tk.ID, run))
	require.Len(t, mem.t.CIChecks, 2)
	require.False(t, mem.t.CIChecks[1].Pass)

	run.Name, run.Conclusion = "test", "skipped"
	run.At = at.Add(time.Hour)
	require.NoError(t, svc.RecordCheckRun(ctx, tk.ID, run))
	require.True(t, mem.t.CIChecks[0].Pass, "a skipped run says nothing")
	run.Name, run.Conclusion = "other", "success"
	require.NoError(t, svc.RecordCheckRun(ctx, tk.ID, run))
	require.Len(t, mem.t.CIChecks, 2, "no scenario names this check")
	require.Len(t, pub.published, 2)
}
