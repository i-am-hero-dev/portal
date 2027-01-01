//go:build integration

package storage_test

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The sidebar counts read the slim working set. For 600 tasks in every state
// the counts, the project progress and the contexts equal those of the full
// documents, and no description or history is read.
func (s *TaskStorageSuite) TestWorkingSetSlim_CountsEqualFullSet() {
	const tid = "tenant-slim"
	ctx := tenantCtx(tid)
	now := utc.Now()
	past, future := now.Add(-48*time.Hour), now.Add(48*time.Hour)
	projects := []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()}
	parent := bson.NewObjectID()
	var blocker bson.ObjectID
	docs := make([]any, 0, 601)
	for i := range 600 {
		t := s.newTask(tid, fmt.Sprintf("SL-%d", i+1), projects[i%3])
		t.ID = bson.NewObjectID()
		t.CreatedAt = now.Add(-time.Duration(i) * time.Minute)
		t.Description = "a long description that the counts must not read"
		t.StatusHistory = []model.StatusChange{{From: "todo", To: "todo", ChangedBy: "system"}}
		switch i % 10 {
		case 1:
			t.Status, t.CompletedAt = "done", &now
		case 2:
			t.DueAt = &past
		case 3:
			t.DeferUntil = &future
		case 4:
			t.Flagged = true
		case 5:
			t.Tags = []model.TagPair{{Key: "home"}}
		case 6:
			t.Tags = []model.TagPair{{Key: "errands/hardware"}}
		case 7:
			t.ParentTaskID = &parent
		case 8:
			t.DependsOn = []bson.ObjectID{blocker}
		case 9:
			t.Status = "in_progress"
		}
		if i == 0 {
			blocker = t.ID
		}
		docs = append(docs, t)
	}
	_, err := s.ses.Collection("tasks").InsertMany(ctx, docs)
	s.Require().NoError(err)

	full, err := s.store.FindWorkingSet(ctx, now.Add(-time.Hour))
	s.Require().NoError(err)
	slim, err := s.store.FindWorkingSetSlim(ctx, now.Add(-time.Hour))
	s.Require().NoError(err)
	s.Require().Len(slim, len(full))
	for _, t := range slim {
		s.Empty(t.Description, "the slim read decodes no description")
		s.Empty(t.StatusHistory, "the slim read decodes no history")
	}

	a, b := gtd.NewIndex(full, nil, now), gtd.NewIndex(slim, nil, now)
	s.Equal(a.Counts(), b.Counts())
	s.Equal(a.ProjectProgress(), b.ProjectProgress())
	at, totalA := a.TopContexts(20)
	bt, totalB := b.TopContexts(20)
	s.Equal(at, bt)
	s.Equal(totalA, totalB)
	s.Positive(a.Counts()[gtd.ViewOverdue])
}

// FindVisibleIDs answers for a batch of ids in one query and leaves out
// deleted tasks and other tenants' tasks.
func (s *TaskStorageSuite) TestFindVisibleIDs() {
	ctx := tenantCtx("tenant-vis")
	pid := bson.NewObjectID()
	mine, gone := s.newTask("tenant-vis", "VI-1", pid), s.newTask("tenant-vis", "VI-2", pid)
	other := s.newTask("tenant-other-vis", "VI-3", pid)
	for _, t := range []*model.Task{mine, gone} {
		s.Require().NoError(s.store.Create(ctx, t))
	}
	s.Require().NoError(s.store.Create(tenantCtx("tenant-other-vis"), other))
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))

	got, err := s.store.FindVisibleIDs(ctx, []bson.ObjectID{mine.ID, gone.ID, other.ID})
	s.Require().NoError(err)
	s.Equal(map[bson.ObjectID]bool{mine.ID: true}, got)
}
