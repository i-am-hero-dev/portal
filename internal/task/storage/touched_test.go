//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/utc"
)

func (s *TaskStorageSuite) TestTouchedSince() {
	from := utc.Now().Add(-time.Hour)
	parent, project := bson.NewObjectID(), bson.NewObjectID()
	want := map[bson.ObjectID]string{}
	for i, tenantID := range []string{"tenant-touched-a", "tenant-touched-b", "tenant-touched-a"} {
		t := s.newTask(tenantID, []string{"TA-1", "TB-1", "TA-2"}[i], project)
		t.ParentTaskID = &parent
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		want[t.ID] = tenantID
		switch i {
		case 1:
			s.Require().NoError(s.store.SoftDelete(tenantCtx(tenantID), t.ID))
		case 2: // long ago
			_, err := s.ses.Collection("tasks").UpdateByID(s.T().Context(), t.ID, bson.M{"$set": bson.M{"updatedAt": from.Add(-time.Hour)}})
			s.Require().NoError(err)
			delete(want, t.ID)
		}
	}
	all, err := s.store.TouchedSince(s.T().Context(), from)
	s.Require().NoError(err)
	got := map[bson.ObjectID]string{}
	for _, t := range all {
		if t.ParentTaskID != nil && *t.ParentTaskID == parent {
			got[t.ID] = t.TenantID
		}
	}
	s.Equal(want, got, "of every tenant, the deleted one too")
}
