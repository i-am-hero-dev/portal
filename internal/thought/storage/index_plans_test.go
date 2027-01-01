//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
)

// The inbox lists the tenant's thoughts newest first through one index,
// with no in-memory sort.
func (s *InboxSuite) TestIndexPlans_FindUnprocessed() {
	tid := "tenant-" + bson.NewObjectID().Hex()
	ses, store, ctx := s.ses, s.store, tenant.Set(context.Background(), tid)
	for _, text := range []string{"one", "two", "three"} {
		s.Require().NoError(store.Create(ctx, &model.Thought{TenantID: tid, Content: text, Status: model.StatusRaw}))
	}
	ops := mgtest.Profile(s.T(), ses.Collection("x").Database(), "thoughts", func() {
		got, err := store.FindUnprocessed(ctx, 50)
		s.Require().NoError(err)
		s.Require().Len(got, 3)
	})
	mgtest.RequireIndex(s.T(), ops, "tenantID: 1, createdAt: -1")
}
