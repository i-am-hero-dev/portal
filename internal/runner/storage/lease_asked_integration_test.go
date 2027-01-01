//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestExpectedToTake(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_lease_asked")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	ctx := context.Background()
	st := storage.NewMongoStorage(ses)
	at := time.Date(2026, 12, 29, 3, 36, 0, 0, time.UTC)
	add := func(tenantID, owner, name string) bson.ObjectID {
		r := &model.Runner{TenantID: tenantID, OwnerID: owner, Name: name, TokenHash: name, CreatedAt: at}
		require.NoError(t, st.Create(tenant.Set(ctx, tenantID), r))
		return r.ID
	}
	expected := func(r *model.Run) string {
		rn, ferr := st.ExpectedToTake(ctx, r)
		require.NoError(t, ferr)
		if rn == nil {
			return ""
		}
		return rn.Name
	}
	studio, laptop := add("alice", "", "studio"), add("alice", "alice", "laptop")
	bobs, elsewhere := add("alice", "bob", "bobs"), add("carol", "carol", "elsewhere")
	require.NoError(t, st.AskedForWork(ctx, studio, at.Add(time.Minute)))
	require.NoError(t, st.AskedForWork(ctx, studio, at), "stored later, asked before")
	require.NoError(t, st.AskedForWork(ctx, laptop, at))
	require.NoError(t, st.AskedForWork(ctx, bobs, at.Add(time.Hour)))
	require.NoError(t, st.AskedForWork(ctx, elsewhere, at.Add(time.Hour)))

	run := &model.Run{TenantID: "alice"}
	rn, err := st.ExpectedToTake(ctx, run)
	require.NoError(t, err)
	assert.Equal(t, "studio", rn.Name, "the last of this person's machines in this tenant")
	assert.True(t, rn.LastLeaseAt.Equal(at.Add(time.Minute)), "an older time does not replace it")
	assert.Equal(t, "bobs", expected(&model.Run{TenantID: "alice", OwnerID: "bob"}))
	assert.Equal(t, "laptop", expected(&model.Run{TenantID: "alice", PinnedRunnerID: &laptop}))
	assert.Empty(t, expected(&model.Run{TenantID: "alice", PinnedRunnerID: &elsewhere}), "a machine of another tenant is not named")
	assert.Empty(t, expected(&model.Run{TenantID: "dave"}))

	require.NoError(t, st.Revoke(tenant.Set(ctx, "alice"), studio, at))
	require.NoError(t, st.AskedForWork(ctx, studio, at.Add(time.Hour)))
	assert.Equal(t, "laptop", expected(run), "a revoked one takes nothing")
	rn, err = st.ExpectedToTake(ctx, &model.Run{TenantID: "alice", PinnedRunnerID: &studio})
	require.NoError(t, err)
	assert.NotNil(t, rn.RevokedAt, "its own machine is named also when it was revoked")
	assert.True(t, rn.LastLeaseAt.Equal(at.Add(time.Minute)))
}
