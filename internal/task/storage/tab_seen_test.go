//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// One record per task and tab, moved by each look, and per tenant.
func (s *TaskStorageSuite) TestTabSeen_MarkAndRead() {
	store := storage.NewTabSeenMongoStorage(s.ses)
	s.Require().NoError(store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "t-seen")
	other := tenant.Set(context.Background(), "t-other")
	id := bson.NewObjectID()

	at, err := store.SeenAt(ctx, id, "room")
	s.Require().NoError(err)
	s.True(at.IsZero(), "never seen")

	t1 := utc.Now().Truncate(time.Millisecond)
	s.Require().NoError(store.MarkSeen(ctx, id, "room", t1))
	t2 := t1.Add(time.Minute)
	s.Require().NoError(store.MarkSeen(ctx, id, "room", t2))
	at, err = store.SeenAt(ctx, id, "room")
	s.Require().NoError(err)
	s.True(at.Equal(t2))

	at, err = store.SeenAt(ctx, id, "comments")
	s.Require().NoError(err)
	s.True(at.IsZero(), "tabs are separate")
	at, err = store.SeenAt(other, id, "room")
	s.Require().NoError(err)
	s.True(at.IsZero(), "tenants are separate")
}
