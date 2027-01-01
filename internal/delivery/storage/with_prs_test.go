//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_WithPRs(t *testing.T) {
	store := openStore(t)
	want := map[string]bson.ObjectID{"alice": bson.NewObjectID(), "bob": bson.NewObjectID()}
	for who, id := range want {
		ctx := tenant.Set(t.Context(), who)
		require.NoError(t, store.Save(ctx, &model.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: []model.PR{{Repo: "acme/app", Number: 4, State: model.PROpen, Branch: "hero/DEMO-2"}}}))
		require.NoError(t, store.Save(ctx, &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-3"}))
	}
	got, err := store.WithPRsAnywhere(t.Context())
	require.NoError(t, err)
	require.Len(t, got, 2, "of every tenant, only with a pull request")
	for i := range got {
		assert.Equal(t, want[got[i].TenantID], got[i].TaskID)
		assert.True(t, got[i].StrayPR(&got[i].PRs[0]))
	}
}
