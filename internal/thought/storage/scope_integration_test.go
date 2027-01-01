//go:build integration

package storage_test

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// A token limited to areas may add to the inbox but reads nothing of it: the
// items have no area, so it would see the owner's notes of every one.
func (s *InboxSuite) TestAreaScope_InboxIsWriteOnly() {
	tid := "tenant-" + bson.NewObjectID().Hex()
	store := s.store
	base := tenant.Set(context.Background(), tid)
	ctx := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}})

	note := &model.Thought{TenantID: tid, Content: "from work", Status: model.StatusRaw}
	s.Require().NoError(store.Create(ctx, note))

	_, err := store.FindUnprocessed(ctx, 50)
	s.Equal(403, errx.HTTPStatus(err))
	_, err = store.FindByID(ctx, note.ID)
	s.Equal(403, errx.HTTPStatus(err))
	all, err := store.FindUnprocessed(base, 50)
	s.Require().NoError(err)
	s.Len(all, 1)
}
