//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
)

// An area-limited token must not see, change or delete tasks of projects
// outside its areas; they behave exactly like missing tasks.
func (s *TaskStorageSuite) TestAreaScope_HidesTasksOfOtherProjects() {
	base := tenantCtx("tenant-scope")
	work, home := bson.NewObjectID(), bson.NewObjectID()
	w := s.newTask("tenant-scope", "WORK-1", work)
	h := s.newTask("tenant-scope", "HOME-1", home)
	s.Require().NoError(s.store.Create(base, w))
	s.Require().NoError(s.store.Create(base, h))

	ctx := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work}})

	got, err := s.store.FindByID(ctx, w.ID)
	s.Require().NoError(err)
	s.Equal("WORK-1", got.Key)

	_, err = s.store.FindByID(ctx, h.ID)
	s.Error(err, "home task by id")
	_, err = s.store.FindByKey(ctx, "HOME-1")
	s.Error(err, "home task by key")

	list, err := s.store.FindByProjectID(ctx, home)
	s.Require().NoError(err)
	s.Empty(list, "listing the home project returns nothing")

	set, err := s.store.FindWorkingSet(ctx, h.CreatedAt.AddDate(-1, 0, 0))
	s.Require().NoError(err)
	for _, t := range set {
		s.NotEqual("HOME-1", t.Key, "working set (Today/Next) leaks a home task")
	}

	h.Title = "changed by a work agent"
	s.Error(s.store.Update(ctx, h), "update of a home task")
	s.Error(s.store.SoftDelete(ctx, h.ID), "delete of a home task")

	// Unlimited request still sees everything, untouched.
	got, err = s.store.FindByID(base, h.ID)
	s.Require().NoError(err)
	s.Equal("Task HOME-1", got.Title)
}

// The counter is not scoped: an area-limited token creating a task in its
// own project gets the next number.
func (s *TaskStorageSuite) TestAreaScope_NextNumberWorks() {
	base := tenantCtx("tenant-scope-n")
	work := bson.NewObjectID()
	ctx := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}, ProjectIDs: []bson.ObjectID{work}})
	n1, err := s.store.NextNumber(ctx, work)
	s.Require().NoError(err)
	n2, err := s.store.NextNumber(ctx, work)
	s.Require().NoError(err)
	s.Equal(n1+1, n2)
}
