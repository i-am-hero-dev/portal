//go:build integration

package storage_test

import (
	"sync"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func (s *TaskStorageSuite) TestCreate_And_FindByID() {
	ctx := tenantCtx("tenant-a")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-a", "HERO-1", projectID)

	s.Require().NoError(s.store.Create(ctx, t))
	s.False(t.ID.IsZero())
	s.False(t.CreatedAt.IsZero())

	found, err := s.store.FindByID(ctx, t.ID)
	s.NoError(err)
	s.Equal("HERO-1", found.Key)
	s.Equal("Task HERO-1", found.Title)
	s.Equal("tenant-a", found.TenantID)
}

func (s *TaskStorageSuite) TestFindByKey() {
	ctx := tenantCtx("tenant-key")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-key", "TEST-42", projectID)

	s.Require().NoError(s.store.Create(ctx, t))

	found, err := s.store.FindByKey(ctx, "TEST-42")
	s.NoError(err)
	s.Equal("TEST-42", found.Key)
}

func (s *TaskStorageSuite) TestFindByProjectID() {
	ctx := tenantCtx("tenant-proj")
	projectA := bson.NewObjectID()
	projectB := bson.NewObjectID()

	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-proj", "A-1", projectA)))
	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-proj", "B-1", projectB)))

	tasks, err := s.store.FindByProjectID(ctx, projectA)
	s.NoError(err)
	s.Len(tasks, 1)
	s.Equal("A-1", tasks[0].Key)
}

func (s *TaskStorageSuite) TestSoftDelete_ExcludesFromList() {
	ctx := tenantCtx("tenant-del")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-del", "DEL-1", projectID)

	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.SoftDelete(ctx, t.ID))

	tasks, err := s.store.FindByProjectID(ctx, projectID)
	s.NoError(err)
	s.Empty(tasks)

	// FindByID also excludes deleted.
	_, err = s.store.FindByID(ctx, t.ID)
	s.ErrorIs(err, task.ErrTaskNotFound)
}

func (s *TaskStorageSuite) TestUpdate() {
	ctx := tenantCtx("tenant-upd")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-upd", "UPD-1", projectID)

	s.Require().NoError(s.store.Create(ctx, t))

	t.Title = "Updated title"
	t.Description = "New description"
	s.NoError(s.store.Update(ctx, t))

	found, err := s.store.FindByID(ctx, t.ID)
	s.NoError(err)
	s.Equal("Updated title", found.Title)
	s.Equal("New description", found.Description)
}

func (s *TaskStorageSuite) TestUpdate_TypePriorityAssignee() {
	ctx := tenantCtx("tenant-upd-fields")
	projectID := bson.NewObjectID()
	t := s.newTask("tenant-upd-fields", "TPF-1", projectID)

	s.Require().NoError(s.store.Create(ctx, t))

	assigneeID := "user-abc"
	t.Type = "bug"
	t.Priority = "high"
	t.AssigneeID = &assigneeID
	s.Require().NoError(s.store.Update(ctx, t))

	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("bug", found.Type)
	s.Equal("high", found.Priority)
	s.Require().NotNil(found.AssigneeID)
	s.Equal("user-abc", *found.AssigneeID)
}

func (s *TaskStorageSuite) TestNextNumber_Atomicity() {
	ctx := tenantCtx("tenant-counter")
	projectID := bson.NewObjectID()

	const goroutines = 10
	results := make([]int64, goroutines)
	var wg sync.WaitGroup
	wg.Add(goroutines)

	for i := range goroutines {
		go func(idx int) {
			defer wg.Done()
			num, err := s.store.NextNumber(ctx, projectID)
			s.NoError(err)
			results[idx] = num
		}(i)
	}
	wg.Wait()

	// All numbers should be unique and in range [1, goroutines].
	seen := make(map[int64]bool)
	for _, n := range results {
		s.False(seen[n], "duplicate number: %d", n)
		s.GreaterOrEqual(n, int64(1))
		s.LessOrEqual(n, int64(goroutines))
		seen[n] = true
	}
	s.Len(seen, goroutines)
}

func (s *TaskStorageSuite) TestCrossTenantIsolation() {
	ctxA := tenantCtx("tenant-iso-a")
	ctxB := tenantCtx("tenant-iso-b")
	projectID := bson.NewObjectID()

	t := s.newTask("tenant-iso-a", "ISO-1", projectID)
	s.Require().NoError(s.store.Create(ctxA, t))

	// Tenant B cannot see tenant A's task.
	_, err := s.store.FindByID(ctxB, t.ID)
	s.ErrorIs(err, task.ErrTaskNotFound)

	_, err = s.store.FindByKey(ctxB, "ISO-1")
	s.ErrorIs(err, task.ErrTaskNotFound)

	tasks, err := s.store.FindByProjectID(ctxB, projectID)
	s.NoError(err)
	s.Empty(tasks)
}

func (s *TaskStorageSuite) TestDuplicateKey_ReturnsConflict() {
	ctx := tenantCtx("tenant-dup")
	projectID := bson.NewObjectID()

	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-dup", "DUP-1", projectID)))

	err := s.store.Create(ctx, s.newTask("tenant-dup", "DUP-1", projectID))
	s.Error(err)

	var domainErr *errx.Error
	s.ErrorAs(err, &domainErr)
	s.Equal(errx.KindConflict, domainErr.Kind())
}

func (s *TaskStorageSuite) TestSoftDelete_NonExistentID() {
	ctx := tenantCtx("tenant-del-ne")
	err := s.store.SoftDelete(ctx, bson.NewObjectID())
	s.ErrorIs(err, task.ErrTaskNotFound)
}

func (s *TaskStorageSuite) TestUpdate_NonExistentID() {
	ctx := tenantCtx("tenant-upd-ne")
	t := &model.Task{
		ID:       bson.NewObjectID(),
		TenantID: "tenant-upd-ne",
		Title:    "Ghost",
	}
	err := s.store.Update(ctx, t)
	s.ErrorIs(err, task.ErrTaskNotFound)
}

func (s *TaskStorageSuite) TestUpdate_LinksRoundTrip() {
	ctx := tenantCtx("tenant-links")
	t := s.newTask("tenant-links", "LNK-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))

	t.Links = []model.Link{
		{Kind: model.LinkTranscript, Title: "Standup", URL: "obsidian://open?vault=v&file=m", Note: "read first"},
		{Kind: model.LinkPR, URL: "https://github.com/a/b/pull/7"},
	}
	s.Require().NoError(s.store.Update(ctx, t))
	found, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(t.Links, found.Links)

	found.Links = nil
	s.Require().NoError(s.store.Update(ctx, found))
	again, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(again.Links, "a cleared list reads back empty")
}
