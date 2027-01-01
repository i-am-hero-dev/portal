//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// The read for lists gives the same tasks as the full one, less the long texts
// and histories; neither decodes the search words.
func (s *TaskStorageSuite) TestWorkingSetForLists_OnlyLongFieldsAreMissing() {
	const tid = "tenant-lists"
	ctx := tenantCtx(tid)
	now := utc.Now()
	parent, who := bson.NewObjectID(), "alice"
	t := s.newTask(tid, "LI-1", bson.NewObjectID())
	t.Description = "a long text"
	t.ParentTaskID, t.DependsOn, t.AssigneeID = &parent, []bson.ObjectID{parent}, &who
	t.DueAt, t.DeferUntil, t.Flagged = &now, &now, true
	t.Tags = []model.TagPair{{Key: "home"}}
	t.Claim = &model.Claim{ActorName: "agent alpha", ActorType: "agent"}
	t.Repeat = &model.RepeatState{}
	t.Tier = &tasktier.Values{Predicted: "small", History: []tasktier.Change{{Kind: "predicted"}}}
	t.Scenarios = []model.Scenario{{ID: "S1", Text: "a check", Tag: "prod", AuthorName: "alice", CreatedAt: now}}
	t.LastAnswers = []model.ScenarioResult{{ID: "S1", Result: "pass", Evidence: "a long output", Note: "a note", Link: "https://example.com", Attachments: []string{"a1"}}}
	t.Verdicts = []model.ScenarioVerdict{{ID: "S1", Verdict: "accepted"}}
	t.ProdChecks = []model.ProdCheck{{ScenarioID: "S1", Excerpt: "a long body"}}
	t.CIChecks = []model.CICheck{{ScenarioID: "S1", Name: "build"}}
	t.StatusHistory = []model.StatusChange{{From: "todo", To: "todo"}}
	t.TagHistory = []model.TagChange{{Key: "home"}}
	t.LinkHistory = []model.LinkChange{{}}
	t.ScenarioHistory = []model.ScenarioChange{{ID: "S1"}}
	t.VerdictHistory = []model.ScenarioVerdict{{ID: "S1"}}
	t.ClaimLog = []model.ClaimEvent{{Action: "claimed"}}
	t.ClaimStarts = []model.ClaimStart{{ByID: "tok"}}
	t.Questions = []model.Question{{ID: "Q1", Text: "which one?"}}
	t.Links = []model.Link{{URL: "https://example.com"}}
	t.References = []model.Reference{{}}
	t.SearchTokens = []string{"word"}
	t.ID = bson.NewObjectID()
	_, err := s.ses.Collection("tasks").InsertOne(ctx, t)
	s.Require().NoError(err)

	full, err := s.store.FindWorkingSet(ctx, now.Add(-time.Hour))
	s.Require().NoError(err)
	lists, err := s.store.FindWorkingSetForLists(ctx, now.Add(-time.Hour), model.ListNeeds{})
	s.Require().NoError(err)
	s.Require().Len(full, 1)
	s.Require().Len(lists, 1)
	s.Empty(full[0].SearchTokens)
	s.Equal("a long text", full[0].Description)
	s.Len(full[0].Questions, 1)

	want := *full[0]
	want.Description = ""
	want.StatusHistory, want.TagHistory, want.LinkHistory, want.ScenarioHistory = nil, nil, nil, nil
	want.VerdictHistory, want.ClaimLog, want.ClaimStarts, want.Links, want.References = nil, nil, nil, nil, nil
	want.Questions[0].Text = "" // the rest tells whether it holds the task
	want.Tier.History, want.ProdChecks[0].Excerpt = nil, ""
	want.Scenarios[0].AuthorName, want.Scenarios[0].CreatedAt = "", time.Time{}
	a := &want.LastAnswers[0]
	a.Evidence, a.Note, a.Link, a.Attachments = "", "", "", nil
	s.Equal(&want, lists[0])

	want.Description = "a long text"
	for _, closedRows := range []bool{false, true} {
		lists, err = s.store.FindWorkingSetForLists(ctx, now.Add(-time.Hour), model.ListNeeds{ClosedRows: closedRows, Description: true})
		s.Require().NoError(err)
		s.Require().Len(lists, 1)
		s.Equal(&want, lists[0], "a search adds the description and nothing else")
	}
}

// A list of open tasks gets the same set of tasks, the closed ones good only
// to count and to name a parent; a list that shows them gets their titles.
func (s *TaskStorageSuite) TestWorkingSetForLists_ClosedTasks() {
	const tid = "tenant-lists-closed"
	ctx := tenantCtx(tid)
	now := utc.Now()
	recent, old := now.Add(-time.Minute), now.Add(-48*time.Hour)
	add := func(key, status string, completed, deleted *time.Time) {
		t := s.newTask(tid, key, bson.NewObjectID())
		t.ID, t.Title, t.Status, t.CompletedAt, t.DeletedAt = bson.NewObjectID(), "title of "+key, status, completed, deleted
		_, err := s.ses.Collection("tasks").InsertOne(ctx, t)
		s.Require().NoError(err)
	}
	for i, status := range []string{model.StatusTodo, model.StatusDone} {
		other := s.newTask("tenant-lists-other", fmt.Sprintf("LO-%d", i), bson.NewObjectID())
		other.ID, other.Status, other.CompletedAt = bson.NewObjectID(), status, &recent
		_, err := s.ses.Collection("tasks").InsertOne(ctx, other)
		s.Require().NoError(err)
	}
	add("LC-1", model.StatusTodo, nil, nil)
	add("LC-2", model.StatusDone, &recent, nil)
	add("LC-3", model.StatusDone, &old, nil)
	add("LC-4", model.StatusCancelled, nil, nil)
	add("LC-5", model.StatusInProgress, &old, nil)
	add("LC-6", model.StatusTodo, nil, &recent)
	add("LC-7", model.StatusDone, &recent, &recent)

	titles := func(closedRows bool) map[string]string {
		got, err := s.store.FindWorkingSetForLists(ctx, now.Add(-time.Hour), model.ListNeeds{ClosedRows: closedRows})
		s.Require().NoError(err)
		m := map[string]string{}
		for _, t := range got {
			m[t.Key] = t.Title
		}
		s.Len(m, len(got), "no task twice")
		return m
	}
	s.Equal(map[string]string{"LC-1": "title of LC-1", "LC-2": "", "LC-5": "title of LC-5"}, titles(false))
	s.Equal(map[string]string{"LC-1": "title of LC-1", "LC-2": "title of LC-2", "LC-5": "title of LC-5"}, titles(true))
}

// Open and closed tasks share one limit, and the newest are kept.
func (s *TaskStorageSuite) TestWorkingSetForLists_LimitCoversBothParts() {
	const tid, limit, extra = "tenant-lists-limit", 5000, 10
	ctx := tenantCtx(tid)
	now := utc.Now()
	docs := make([]any, 0, limit+extra)
	for i := range limit + extra {
		t := s.newTask(tid, fmt.Sprintf("LL-%d", i), bson.NewObjectID())
		t.ID, t.CreatedAt = bson.NewObjectID(), now.Add(-time.Duration(i)*time.Second)
		if i%2 == 1 {
			t.Status, t.CompletedAt = model.StatusDone, &now
		}
		docs = append(docs, t)
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)
	got, err := s.store.FindWorkingSetForLists(ctx, now.Add(-time.Hour), model.ListNeeds{})
	s.Require().NoError(err)
	s.Len(got, limit)
	for _, t := range got {
		s.False(t.CreatedAt.Before(now.Add(-limit*time.Second)), "%s is one of the oldest", t.Key)
	}
}
