//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/mg"
)

func (s *TaskStorageSuite) TestSubtaskSessionRefsLimitProjectionAndScope() {
	ctx := tenantCtx("tenant-session-refs")
	project := bson.NewObjectID()
	parent := bson.NewObjectID()
	makeTask := func(key string, order int) bson.ObjectID {
		t := s.newTask("tenant-session-refs", key, project)
		t.ParentTaskID, t.DependencyOrder = &parent, order
		t.Description = "only the key and ID belong in the session lookup"
		s.Require().NoError(s.store.Create(ctx, t))
		return t.ID
	}
	makeTask("DEMO-3", 3)
	first := makeTask("DEMO-1", 1)
	second := makeTask("DEMO-2", 2)

	measured, stats := mg.WithOpStats(ctx)
	refs, err := s.store.FindSubtaskSessionRefs(measured, parent, 2)
	s.Require().NoError(err)
	s.Require().Len(refs, 2)
	s.EqualValues(1, stats.Ops())
	s.Equal(first, refs[0].ID)
	s.Equal(second, refs[1].ID)
	s.Equal("DEMO-1", refs[0].Key)
	s.Empty(refs[0].Description)

	hidden := areascope.With(ctx, &areascope.Scope{ProjectIDs: []bson.ObjectID{bson.NewObjectID()}})
	refs, err = s.store.FindSubtaskSessionRefs(hidden, parent, 2)
	s.Require().NoError(err)
	s.Empty(refs)
	refs, err = s.store.FindSubtaskSessionRefs(tenantCtx("other"), parent, 2)
	s.Require().NoError(err)
	s.Empty(refs)
}
