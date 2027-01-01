//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
)

// A list names its parents and dependencies by key, also those that the filter leaves out
// or that are of another project, but never of a project that the caller does not see.
func (s *TaskStorageSuite) TestFindSummaries_KeysOfLinkedTasks() {
	const tid = "tenant-linked-keys"
	tasks, ctx := s.store, tenantCtx(tid)
	work, home := bson.NewObjectID(), bson.NewObjectID()
	add := func(project bson.ObjectID, key, status string, deps ...bson.ObjectID) *model.Task {
		tk := &model.Task{TenantID: tid, ProjectID: project, Key: key, Title: key, Status: status, DependsOn: deps}
		s.Require().NoError(tasks.Create(ctx, tk))
		return tk
	}
	leaf, other := add(work, "WORK-1", model.StatusInProgress), add(home, "HOME-1", model.StatusTodo)
	epic := add(work, "WORK-2", model.StatusTodo, leaf.ID, other.ID)

	filter := &task.SummaryFilter{ProjectIDs: []bson.ObjectID{work}, Status: model.StatusTodo}
	rows, keys, err := tasks.FindSummaries(ctx, filter)
	s.Require().NoError(err)
	s.Require().Len(rows, 1)
	s.Require().Equal(epic.ID, rows[0].ID)
	s.Require().Equal(map[bson.ObjectID]string{epic.ID: "WORK-2", leaf.ID: "WORK-1", other.ID: "HOME-1"}, keys)

	limited := areascope.With(ctx, &areascope.Scope{ProjectIDs: []bson.ObjectID{work}})
	_, keys, err = tasks.FindSummaries(limited, filter)
	s.Require().NoError(err)
	s.Require().Equal(map[bson.ObjectID]string{epic.ID: "WORK-2", leaf.ID: "WORK-1"}, keys)
}
