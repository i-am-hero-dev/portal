//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestSessionsHolding(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	store := storage.NewMongoStorage(ses)
	ctx, now := tenant.Set(context.Background(), "alice"), utc.Now()
	require.NoError(t, store.EnsureIndexes(ctx))
	add := func(id, caller string, at time.Time, closed bool) {
		u := &model.SessionUpdate{SessionID: id, TokenID: "tok", MCPCaller: caller, At: at}
		if closed {
			u.EndedAt, u.Closed = &at, true
		}
		require.NoError(t, store.ApplySession(ctx, u))
	}
	add("before-clear", "tok#7-100-5", now.Add(time.Minute), true) // its end is told late
	add("after-clear", "tok#7-100-5", now, false)
	add("codex-1", "", now.Add(-time.Hour), false)
	add("other", "tok#7-200-5", now, false)
	ids := func(c context.Context, sessions, actors []string) []string {
		got, err := store.SessionsHolding(c, sessions, actors)
		require.NoError(t, err)
		out := make([]string, len(got))
		for i := range got {
			out[i] = got[i].SessionID
		}
		return out
	}
	assert.Equal(t, []string{"after-clear", "before-clear"}, ids(ctx, nil, []string{"tok#7-100-5"}), "the open one first")
	assert.Equal(t, []string{"codex-1"}, ids(ctx, nil, []string{"tok#codex-1", "tok"}), "named by its own id")
	assert.Equal(t, []string{"other"}, ids(ctx, []string{"other", "gone"}, nil))
	assert.Empty(t, ids(ctx, nil, nil))
	assert.Empty(t, ids(ctx, nil, []string{"tok"}), "a token alone is no session")
	assert.Empty(t, ids(actor.WithOwner(ctx, "bob"), []string{"other"}, []string{"tok#7-100-5"}), "another member's are not named")
}
