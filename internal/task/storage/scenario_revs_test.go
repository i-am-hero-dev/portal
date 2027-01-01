//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// The owner's verdict is stored only while the task has what it is about: the answers, the
// texts and the machine checks. A task that never had a revision counts as 0.
func (s *TaskStorageSuite) TestVerdicts_OnlyOnWhatWasRead() {
	ctx := tenantCtx("tenant-onread")
	t := s.newTask("tenant-onread", "ONR-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	read := func() *model.Task {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got
	}
	judge := func(revs model.ScenarioRevs) error {
		return s.store.SetVerdict(ctx, t.ID, revs, "S1", &model.ScenarioVerdict{ID: "S1", Verdict: model.VerdictAccepted}, model.ScenarioChange{ID: "S1"})
	}
	s.Require().NoError(judge(model.ScenarioRevs{}))
	for _, other := range []model.ScenarioRevs{{Answers: 1}, {Scenarios: 1}, {Checks: 1}} {
		s.ErrorIs(judge(other), task.ErrAnswersChanged)
	}
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	text := func(v string) func(*model.Task) error {
		return func(now *model.Task) error {
			return s.store.SetScenarios(ctx, t.ID, now.ScenarioRev, []model.Scenario{{ID: "S1", Text: v}}, 1, nil)
		}
	}
	for _, step := range []struct {
		name  string
		write func(now *model.Task) error
	}{
		{"answers", func(now *model.Task) error {
			return s.store.ReplaceLastAnswers(ctx, t.ID, now.AnswersRev, &model.AnswersStep{})
		}},
		{"text", text("new")},
		{"text as before", text("")},
		{"prod check", func(*model.Task) error {
			return s.store.SetProdChecks(ctx, t.ID, []model.ProdCheck{{ScenarioID: "S1", At: at}})
		}},
		{"first ci check", func(*model.Task) error {
			return s.store.UpsertCICheck(ctx, t.ID, model.CICheck{ScenarioID: "S1", Name: "build", Pass: true, At: at})
		}},
		{"next ci check", func(*model.Task) error {
			return s.store.UpsertCICheck(ctx, t.ID, model.CICheck{ScenarioID: "S1", Name: "build", At: at.Add(time.Minute)})
		}},
	} {
		before := read()
		s.Require().NoError(step.write(before), step.name)
		s.ErrorIs(judge(before.ScenarioRevs()), task.ErrAnswersChanged, step.name)
		s.Equal(len(before.ScenarioHistory), len(read().ScenarioHistory), step.name)
		s.Require().NoError(judge(read().ScenarioRevs()), step.name)
	}
}

// Only a stored check moves the revision: GitHub sends a run twice, and an older one late.
func (s *TaskStorageSuite) TestChecks_MoveTheirRevision() {
	ctx := tenantCtx("tenant-checks")
	t := s.newTask("tenant-checks", "CHK-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		at   time.Time
		want int
	}{{at, 1}, {at, 1}, {at.Add(-time.Hour), 1}, {at.Add(time.Hour), 2}} {
		s.Require().NoError(s.store.UpsertCICheck(ctx, t.ID, model.CICheck{ScenarioID: "S1", Name: "build", At: step.at}))
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		s.Equal(step.want, got.ChecksRev, step.at.String())
	}
}
