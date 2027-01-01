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
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// Only rules whose project is deleted or missing go, and the log says how many;
// an empty database and a second run remove nothing.
func TestRoutesOfDeletedProjects(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()
	core, logs := observer.New(zap.InfoLevel)
	run := func(projects, rules int) {
		t.Helper()
		require.NoError(t, migrations.RoutesOfDeletedProjects(ses, zap.New(core)).Up(ctx))
		got := logs.TakeAll()
		require.Len(t, got, 1)
		assert.Equal(t, map[string]any{"projects": int64(projects), "rules": int64(rules)}, got[0].ContextMap())
	}
	run(0, 0)

	gone, live, null, missing := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err := ses.Collection("projects").InsertMany(ctx, []any{
		bson.M{"_id": gone, "tenantID": "alice", "deletedAt": time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
		bson.M{"_id": live, "tenantID": "alice"}, bson.M{"_id": null, "tenantID": "alice", "deletedAt": nil},
	})
	require.NoError(t, err)
	_, err = ses.Collection("agent_routes").InsertMany(ctx, []any{
		bson.M{"_id": "gone repo", "tenantID": "alice", "projectID": gone, "kind": "git_remote"},
		bson.M{"_id": "gone folder", "tenantID": "alice", "projectID": gone, "kind": "cwd_prefix", "ownerID": "bob"},
		bson.M{"_id": "missing", "tenantID": "alice", "projectID": missing, "kind": "git_remote"},
		bson.M{"_id": "live", "tenantID": "alice", "projectID": live, "kind": "git_remote"},
		bson.M{"_id": "live, null", "tenantID": "alice", "projectID": null, "kind": "git_remote"},
	})
	require.NoError(t, err)
	run(2, 3)
	run(0, 0)

	var left []string
	require.NoError(t, ses.Collection("agent_routes").Distinct(ctx, "_id", bson.D{}).Decode(&left))
	assert.ElementsMatch(t, []string{"live", "live, null"}, left)
}
