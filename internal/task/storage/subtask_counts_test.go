//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Counts are exact over all subtasks (old finished ones included), skip
// deleted tasks, stay inside the tenant, and project steps ignore subtasks.
func (s *TaskStorageSuite) TestCountSubtasksAndProjectSteps() {
	const tenant = "tenant-counts"
	ctx := tenantCtx(tenant)
	proj := bson.NewObjectID()
	mk := func(key, status string, parent *bson.ObjectID) *model.Task {
		t := s.newTask(tenant, key, proj)
		t.Status, t.ParentTaskID = status, parent
		s.Require().NoError(s.store.Create(ctx, t))
		return t
	}
	parent := mk("CNT-1", model.StatusTodo, nil)
	mk("CNT-2", model.StatusDone, nil)
	mk("CNT-3", model.StatusDone, &parent.ID)
	mk("CNT-4", model.StatusTodo, &parent.ID)
	gone := mk("CNT-5", model.StatusDone, &parent.ID)
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))
	lone := mk("CNT-6", model.StatusTodo, nil)
	mk("CNT-7", model.StatusCancelled, &parent.ID)

	subs, err := s.store.CountSubtasks(ctx, []bson.ObjectID{parent.ID, lone.ID})
	s.Require().NoError(err)
	s.Equal(map[string]model.SubtaskCount{parent.ID.Hex(): {Done: 1, Total: 2}}, subs, "deleted and cancelled subtasks skipped, task without subtasks absent")

	steps, err := s.store.CountProjectSteps(ctx, []bson.ObjectID{proj})
	s.Require().NoError(err)
	s.Equal(model.SubtaskCount{Done: 1, Total: 3}, steps[proj.Hex()], "top-level tasks only")

	other, err := s.store.CountSubtasks(tenantCtx("other"), []bson.ObjectID{parent.ID})
	s.Require().NoError(err)
	s.Empty(other, "other tenant sees nothing")

	empty, err := s.store.CountSubtasks(ctx, nil)
	s.Require().NoError(err)
	s.Empty(empty)
}

// Subtasks count, deleted tasks and other tenants do not; a task on hold counts
// for the status it goes back to.
func (s *TaskStorageSuite) TestCountWorkStatuses() {
	const tenant = "tenant-work-statuses"
	ctx := tenantCtx(tenant)
	proj := bson.NewObjectID()
	mk := func(key, status, heldFrom string, parent *bson.ObjectID) *model.Task {
		t := s.newTask(tenant, key, proj)
		t.Status, t.HeldFrom, t.ParentTaskID = status, heldFrom, parent
		s.Require().NoError(s.store.Create(ctx, t))
		return t
	}
	parent := mk("CWS-1", model.StatusTodo, "", nil)
	mk("CWS-2", "waiting", "", &parent.ID)
	mk("CWS-3", model.StatusHold, "waiting", nil)
	mk("CWS-4", model.StatusCancelled, "", nil)
	gone := mk("CWS-5", model.StatusReview, "", nil)
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))

	got, err := s.store.CountWorkStatuses(ctx, proj)
	s.Require().NoError(err)
	s.Equal(map[string]int{model.StatusTodo: 1, "waiting": 2, model.StatusCancelled: 1}, got)

	other, err := s.store.CountWorkStatuses(tenantCtx("other"), proj)
	s.Require().NoError(err)
	s.Empty(other)
}
