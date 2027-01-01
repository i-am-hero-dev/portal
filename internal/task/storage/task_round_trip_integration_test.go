//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/filltest"
)

// filled is a task with every stored field set, of the tenant and not deleted.
func (s *TaskStorageSuite) filled(tenantID string) *model.Task {
	t := &model.Task{}
	filltest.Fill(t)
	t.TenantID, t.DeletedAt = tenantID, nil
	return t
}

// A save with an unknown end is recognised by the id that it left in writes.
func (s *TaskStorageSuite) TestUpdate_StoreGuardedRaisesWrites() {
	ctx := tenantCtx("tenant-writes")
	made := s.newTask("tenant-writes", "DEMO-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, made))
	ids := []bson.ObjectID{}
	for range 2 {
		t, err := s.store.FindByID(ctx, made.ID)
		s.Require().NoError(err)
		t.PendingRev = &t.Rev
		s.Require().NoError(task.StoreGuarded(ctx, s.store, t))
		stored, err := s.store.FindByID(ctx, made.ID)
		s.Require().NoError(err)
		s.Require().Len(stored.Writes, len(ids)+1)
		s.Equal(ids, stored.Writes[:len(ids)])
		ids = stored.Writes
	}
}

// A row of the subtask list is the whole task without what is named here.
func (s *TaskStorageSuite) TestFindSubtaskRows_EveryFieldOfARow() {
	ctx, parent := tenantCtx("tenant-row"), bson.NewObjectID()
	t := s.filled("tenant-row")
	t.ParentTaskID = &parent
	s.Require().NoError(s.store.Create(ctx, t))
	whole, err := s.store.FindByParentID(ctx, parent)
	s.Require().NoError(err)
	s.Require().Len(whole, 1)
	rows, err := s.store.FindSubtaskRows(ctx, parent)
	s.Require().NoError(err)

	want := whole[0]
	want.Description, want.SearchTokens, want.TagHistory, want.LinkHistory, want.ScenarioHistory = "", nil, nil, nil, nil
	want.VerdictHistory, want.ClaimLog, want.ClaimStarts, want.StartedReviews = nil, nil, nil, nil
	want.ReviewStarts, want.VerdictCommit, want.Links, want.References = nil, nil, nil, nil
	for i := range want.StatusHistory {
		c := &want.StatusHistory[i]
		*c = model.StatusChange{From: c.From, To: c.To, ChangedAt: c.ChangedAt}
	}
	for i := range want.Questions {
		q := &want.Questions[i]
		q.Text, q.Why, q.Recommended, q.Tried, q.Answer, q.Commits = "", "", "", "", "", nil
		q.Triage.Reason = ""
	}
	for i := range want.ProdChecks {
		want.ProdChecks[i].Excerpt = ""
	}
	for i := range want.Scenarios {
		c := &want.Scenarios[i]
		c.AuthorID, c.AuthorName, c.CreatedAt = "", "", time.Time{}
	}
	for i := range want.LastAnswers {
		a := &want.LastAnswers[i]
		a.Evidence, a.Note, a.Link, a.Attachments = "", "", "", nil
	}
	want.Tier.History = nil
	s.Equal([]*model.Task{want}, rows)
}

// The writes that set a list of fields leave the rest of a task as it was.
func (s *TaskStorageSuite) TestFieldWrites_LeaveTheRest() {
	ctx := tenantCtx("tenant-fields")
	t := s.filled("tenant-fields")
	t.Links, t.LinkHistory = nil, nil
	s.Require().NoError(s.store.Create(ctx, t))
	read := func() *model.Task {
		var got model.Task
		s.Require().NoError(s.ses.Collection("tasks").FindOne(ctx, bson.M{"_id": t.ID}).Decode(&got))
		return &got
	}
	at := t.CreatedAt.Truncate(time.Millisecond)

	before := read()
	s.Require().NoError(s.store.MarkStale(ctx, t.ID, at, 9))
	after := read()
	want := *before
	want.StaleAt, want.DaysSinceLastChange, want.Rev, want.UpdatedAt = &at, 9, after.Rev, after.UpdatedAt
	s.Equal(&want, after)

	before = after
	s.Require().NoError(s.store.ClearStale(ctx, t.ID))
	after = read()
	want = *before
	want.StaleAt, want.DaysSinceLastChange, want.Rev, want.UpdatedAt = nil, 0, after.Rev, after.UpdatedAt
	s.Equal(&want, after)

	before = after
	link, change := model.Link{}, model.LinkChange{}
	filltest.Fill(&link)
	filltest.Fill(&change)
	s.Require().NoError(s.store.AddLink(ctx, t.ID, link, change))
	after = read()
	want = *before
	want.Links, want.LinkHistory = []model.Link{link}, []model.LinkChange{change}
	want.Rev, want.UpdatedAt = after.Rev, after.UpdatedAt
	s.Equal(&want, after)

	before = after
	s.Require().NoError(s.store.SoftDelete(ctx, t.ID))
	after = read()
	s.Require().NotNil(after.DeletedAt)
	want = *before
	want.DeletedAt, want.Rev, want.UpdatedAt = after.DeletedAt, after.Rev, after.UpdatedAt
	s.Equal(&want, after)

	names, err := s.store.NamesByIDs(ctx, []bson.ObjectID{t.ID})
	s.Require().NoError(err)
	s.Empty(names)
	live := s.filled("tenant-fields")
	live.Key, live.Finding, live.FiledPoints = "DEMO-2", "", nil // one task for each finding
	s.Require().NoError(s.store.Create(ctx, live))
	named := []*model.Task{{ID: live.ID, Key: live.Key, ProjectID: live.ProjectID}}
	names, err = s.store.NamesByIDs(ctx, []bson.ObjectID{live.ID})
	s.Require().NoError(err)
	s.Equal(named, names)
	names, err = s.store.NamesByKeys(ctx, []string{live.Key})
	s.Require().NoError(err)
	s.Equal(named, names)
}
