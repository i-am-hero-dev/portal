//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
)

// A dependency that the caller may not see is not read, so it holds nothing back for them.
func (s *TaskStorageSuite) TestFindTaskStates_LeavesOutWhatTheCallerMayNotSee() {
	ctx, seen, hidden := tenantCtx("tenant-states"), bson.NewObjectID(), bson.NewObjectID()
	mine, other := s.newTask("tenant-states", "ST-1", seen), s.newTask("tenant-states", "ST-2", hidden)
	s.Require().NoError(s.store.Create(ctx, mine))
	s.Require().NoError(s.store.Create(ctx, other))

	got, err := s.store.FindTaskStates(areascope.With(ctx, &areascope.Scope{ProjectIDs: []bson.ObjectID{seen}}), nil, []bson.ObjectID{mine.ID, other.ID})
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(mine.ID, got[0].ID)
}
