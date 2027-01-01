//go:build integration

package storage_test

import (
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
)

// The tasks that check one task: every state, but no deleted ones, no other
// tenant's, and none outside the caller's areas.
func (s *TaskStorageSuite) TestFindChecks() {
	ctx := tenantCtx("tenant-checks")
	work, home, build := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	due := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	add := func(tenantID, key, status string, project, target bson.ObjectID) *model.Task {
		t := s.newTask(tenantID, key, project)
		t.Status, t.DueAt = status, &due
		t.Links = []model.Link{{Kind: model.LinkChecks, URL: "X-1", Key: model.ChecksKey(target)}}
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		return t
	}
	add("tenant-checks", "CK-1", model.StatusTodo, work, build)
	add("tenant-checks", "CK-2", model.StatusCancelled, work, build)
	add("tenant-checks", "CK-3", model.StatusTodo, home, build)
	add("tenant-checks", "CK-4", model.StatusTodo, work, bson.NewObjectID())
	add("tenant-checks-2", "CK-5", model.StatusTodo, work, build)
	gone := add("tenant-checks", "CK-6", model.StatusTodo, work, build)
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))

	got, err := s.store.FindChecks(ctx, build, 50)
	s.Require().NoError(err)
	s.Require().Len(got, 3)
	s.Equal([]string{"CK-3", "CK-2", "CK-1"}, checkKeys(got), "newest first")
	s.Require().NotNil(got[0].DueAt)

	got, err = s.store.FindChecks(areascope.With(ctx, &areascope.Scope{ProjectIDs: []bson.ObjectID{work}}), build, 50)
	s.Require().NoError(err)
	s.Len(got, 2, "the check in another area is not shown")
}

// A long history of closed checks does not hide an old one that is still open.
func (s *TaskStorageSuite) TestFindChecks_ClosedOnesHideNoOpenOne() {
	ctx, build := tenantCtx("tenant-checks-many"), bson.NewObjectID()
	add := func(key, status string) {
		t := s.newTask("tenant-checks-many", key, bson.NewObjectID())
		t.Status, t.Links = status, []model.Link{{Kind: model.LinkChecks, URL: "X-1", Key: model.ChecksKey(build)}}
		s.Require().NoError(s.store.Create(ctx, t))
	}
	add("CK-1", model.StatusTodo)
	for i := range 4 {
		add("CK-"+strconv.Itoa(i+2), model.StatusDone)
	}
	got, err := s.store.FindChecks(ctx, build, 3)
	s.Require().NoError(err)
	s.Equal([]string{"CK-5", "CK-4", "CK-3", "CK-1"}, checkKeys(got))
}

// The ids of the scenarios are of the task that was checked before.
func (s *TaskStorageSuite) TestMoveCheck_DropsTheScenarios() {
	ctx, from, to := tenantCtx("tenant-checks-move"), bson.NewObjectID(), bson.NewObjectID()
	t := s.newTask("tenant-checks-move", "CM-1", bson.NewObjectID())
	t.Links = []model.Link{{Kind: model.LinkChecks, Title: "a week", URL: "X-1", Key: model.ChecksKey(from), Scenarios: []string{"S1"}}}
	s.Require().NoError(s.store.Create(ctx, t))
	got, err := s.store.FindChecks(ctx, from, 1)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal([]string{"S1"}, got[0].CheckedScenarios(from))
	moved, err := s.store.MoveCheck(ctx, t.ID, model.ChecksKey(from), model.Link{URL: "X-2", Key: model.ChecksKey(to)}, []model.LinkChange{{Label: "X-2"}})
	s.Require().NoError(err)
	s.True(moved)
	got, err = s.store.FindChecks(ctx, to, 1)
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Empty(got[0].CheckedScenarios(to))
	s.Equal("a week", got[0].Links[0].Title)
}

func checkKeys(ts []*model.Task) []string {
	out := make([]string, 0, len(ts))
	for _, t := range ts {
		out = append(out, t.Key)
	}
	return out
}
