//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/admin/service"
	"iamhero.dev/internal/admin/storage"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func insert(t *testing.T, ses *mg.Session, coll string, docs ...bson.D) {
	t.Helper()
	for _, d := range docs {
		_, err := ses.Collection(coll).InsertOne(context.Background(), d)
		require.NoError(t, err)
	}
}

// The counts span every account, and leave out the demo account, deleted
// users, revoked runners and tokens, and per-run tokens.
func TestSummary_CountsAllAccounts(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_admin")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	now := utc.Now()
	old := now.Add(-30 * 24 * time.Hour)
	recent := now.Add(-2 * time.Hour)
	// Two real accounts (one new and active, one old and idle), a deleted one and the demo.
	insert(t, ses, "users",
		bson.D{{Key: "tenantID", Value: "a"}, {Key: "createdAt", Value: recent}, {Key: "lastSeenAt", Value: recent}},
		bson.D{{Key: "tenantID", Value: "b"}, {Key: "createdAt", Value: old}, {Key: "lastSeenAt", Value: old}},
		bson.D{{Key: "tenantID", Value: "c"}, {Key: "createdAt", Value: recent}, {Key: "deletedAt", Value: recent}},
		bson.D{{Key: "tenantID", Value: demomode.UserID}, {Key: "createdAt", Value: recent}, {Key: "lastSeenAt", Value: recent}},
	)
	insert(t, ses, "agent_runs",
		bson.D{{Key: "tenantID", Value: "a"}, {Key: "createdAt", Value: recent}},
		bson.D{{Key: "tenantID", Value: "b"}, {Key: "createdAt", Value: recent}},
		bson.D{{Key: "tenantID", Value: "b"}, {Key: "createdAt", Value: old}},
		bson.D{{Key: "tenantID", Value: demomode.UserID}, {Key: "createdAt", Value: recent}},
	)
	insert(t, ses, "runners",
		bson.D{{Key: "tenantID", Value: "a"}},
		bson.D{{Key: "tenantID", Value: "b"}},
		bson.D{{Key: "tenantID", Value: "b"}, {Key: "revokedAt", Value: recent}},
	)
	insert(t, ses, "api_tokens",
		bson.D{{Key: "tenantID", Value: "a"}},
		bson.D{{Key: "tenantID", Value: "b"}},
		bson.D{{Key: "tenantID", Value: "b"}, {Key: "revokedAt", Value: recent}},
		bson.D{{Key: "tenantID", Value: "b"}, {Key: "runID", Value: "r1"}},
	)
	insert(t, ses, "attachments",
		bson.D{{Key: "tenantID", Value: "a"}},
		bson.D{{Key: "tenantID", Value: "b"}},
		bson.D{{Key: "tenantID", Value: demomode.UserID}},
	)

	svc, err := service.New(storage.New(ses))
	require.NoError(t, err)
	got, err := svc.Summary(context.Background())
	require.NoError(t, err)

	require.EqualValues(t, 2, got.Users)
	require.EqualValues(t, 1, got.NewUsers7d)
	require.EqualValues(t, 1, got.Active7d)
	require.EqualValues(t, 2, got.Runs7d)
	require.EqualValues(t, 2, got.Runners)
	require.EqualValues(t, 2, got.Tokens)
	require.EqualValues(t, 2, got.Attachments)
}
