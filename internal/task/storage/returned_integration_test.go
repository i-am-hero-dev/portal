//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func (s *TaskStorageSuite) TestFindReturnedAnywhere() {
	const by = "review-unfixed"
	var want []bson.ObjectID
	for i, c := range []struct {
		status, by string
		found      bool
	}{
		{model.StatusInProgress, by, true},
		{model.StatusInProgress, "somebody", false},
		{model.StatusReview, by, false},
		{model.StatusTodo, by, false},
		{model.StatusTodo, by, true},
	} {
		tenantID := "returned-" + bson.NewObjectID().Hex()
		t := s.newTask(tenantID, "RT-1", bson.NewObjectID())
		t.Status, t.StatusHistory = c.status, []model.StatusChange{{To: c.status, ChangedBy: c.by, SentBackAt: "aaaaaaa1"}}
		if c.status == model.StatusTodo && c.found {
			t.StatusHistory[0].Reason = model.NobodyHoldsIt
		}
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t), i)
		if c.found {
			want = append(want, t.ID)
		}
	}
	got, err := s.store.FindReturnedAnywhere(by)(s.T().Context())
	s.Require().NoError(err)
	var ids []bson.ObjectID
	for _, t := range got {
		s.NotEmpty(t.TenantID)
		s.Require().Len(t.StatusHistory, 1)
		s.Equal("aaaaaaa1", t.StatusHistory[0].SentBackAt)
		ids = append(ids, t.ID)
	}
	s.Subset(ids, want)
	s.Len(ids, len(want))
}
