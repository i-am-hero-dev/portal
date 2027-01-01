//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/utc"
)

// The read for a task's standing keeps what says which questions and scenarios
// are open, leaves the texts, and stays inside the caller's areas.
func (s *TaskStorageSuite) TestFindStandingFields() {
	const tid = "tenant-standing"
	ctx, work, home, now := tenantCtx(tid), bson.NewObjectID(), bson.NewObjectID(), utc.Now()
	t := s.newTask(tid, "ST-1", work)
	t.Description = "a long text"
	t.Questions = []model.Question{{ID: "Q1", Text: "Which one?"}, {ID: "Q2", Text: "When?", AnsweredAt: &now}}
	t.Scenarios = []model.Scenario{
		{ID: "S1", Tag: "test", Text: "@test"},
		{ID: "S2", Tag: "manual", Text: "@manual"},
		{ID: "S3", Tag: "manual", Text: "@manual"},
		{ID: "S4", Tag: "manual", Text: "@manual"},
		{ID: "S5", Tag: "prod", Text: "@prod\nThen GET https://example.com/\nAnd expect status 200"},
	}
	t.LastAnswers = []model.ScenarioResult{{ID: "S2", Result: "pass"}, {ID: "S3", Result: "not_run"}}
	t.Verdicts = []model.ScenarioVerdict{{ID: "S4", Verdict: model.VerdictAccepted}}
	s.Require().NoError(s.store.Create(ctx, t))
	hidden := s.newTask(tid, "ST-2", home)
	s.Require().NoError(s.store.Create(ctx, hidden))

	limited := areascope.With(ctx, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work}})
	got, err := s.store.FindStandingFields(limited, []bson.ObjectID{t.ID, hidden.ID})
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(1, got[0].OpenQuestions())
	s.Equal([]string{"S3", "S5"}, got[0].UnansweredByHand())
	s.False(got[0].UpdatedAt.IsZero())
	s.Empty(got[0].Description)
}
