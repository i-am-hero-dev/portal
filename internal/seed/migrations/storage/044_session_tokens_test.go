//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestSessionTokens(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_session_tokens_migration")
	ctx := context.Background()
	up := func() {
		t.Helper()
		require.NoError(t, migrations.SessionTokens(ses, zap.NewNop()).Up(ctx))
	}
	up() // an empty database

	at := time.Date(2026, 12, 1, 9, 10, 0, 0, time.UTC)
	doc := func(tenantID, session string, known bool) bson.M {
		return bson.M{"tenantID": tenantID, "ownerID": tenantID, "sessionID": session, "lastAt": at, "usageKnown": known,
			"usage": bson.A{bson.M{"at": at, "model": "claude-opus-5-6", "in": 100, "out": 20}}}
	}
	_, err := ses.Collection("agent_transcripts").InsertMany(ctx, []any{doc("alice", "s1", true), doc("bob", "s1", true), doc("alice", "s2", false), doc("alice", "s3", true)})
	require.NoError(t, err)
	_, err = ses.Collection("agent_sessions").InsertMany(ctx, []any{
		bson.M{"tenantID": "alice", "ownerID": "alice", "sessionID": "s1"},
		bson.M{"tenantID": "alice", "ownerID": "alice", "sessionID": "s2"},
		bson.M{"tenantID": "alice", "ownerID": "alice", "sessionID": "s3", "tokens": bson.M{"models": bson.A{bson.M{"model": "newer", "out": 7}}}},
	})
	require.NoError(t, err)
	up()
	up()

	store, alice := storage.NewMongoStorage(ses), tenant.Set(ctx, "alice")
	for id, want := range map[string]int64{"s1": 120, "s2": 0, "s3": 7} {
		s, err := store.FindSession(alice, id)
		require.NoError(t, err)
		assert.Equal(t, want, s.Tokens.Total(), id)
	}
}
