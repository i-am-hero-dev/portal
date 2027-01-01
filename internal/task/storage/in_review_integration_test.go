//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// The tasks in review of every tenant come with what tells who moved them there.
func (s *TaskStorageSuite) TestFindInReviewAnywhere() {
	var want []bson.ObjectID
	for tenantID, status := range map[string]string{"in-review-a": model.StatusReview, "in-review-b": model.StatusReview, "in-review-c": model.StatusTodo} {
		t := s.newTask(tenantID, "IR-1", bson.NewObjectID())
		t.Status, t.StatusHistory = status, []model.StatusChange{{To: status, ActorType: "agent"}}
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		if status == model.StatusReview {
			want = append(want, t.ID)
		}
	}
	got, err := s.store.FindInReviewAnywhere(s.T().Context())
	s.Require().NoError(err)
	var ids []bson.ObjectID
	for _, t := range got {
		if t.TenantID != "in-review-a" && t.TenantID != "in-review-b" && t.TenantID != "in-review-c" {
			continue // of another test
		}
		ids = append(ids, t.ID)
		s.NotEmpty(t.TenantID)
		s.Require().Len(t.StatusHistory, 1)
		s.Equal("agent", t.StatusHistory[0].ActorType)
		s.Equal(model.StatusReview, t.Status)
	}
	s.ElementsMatch(want, ids)
}
