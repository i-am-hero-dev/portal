package migrations_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// TestDemoTenant_IsIdempotentAndLeavesOthersAlone: the migration can run
// twice (an environment re-seeded by hand) and never touches another tenant.
func TestDemoTenant_IsIdempotentAndLeavesOthersAlone(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_demo_tenant")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	_, err = ses.Collection("tasks").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "real-user"}, {Key: "title", Value: "mine"}})
	require.NoError(t, err)

	m := migrations.DemoTenant(ses)
	assert.Equal(t, 27, m.Version)
	require.NoError(t, m.Up(ctx))
	tasks, err := ses.Collection("tasks").CountDocuments(ctx, bson.D{{Key: "tenantID", Value: demomode.UserID}})
	require.NoError(t, err)
	require.Positive(t, tasks)

	require.NoError(t, m.Up(ctx))
	again, err := ses.Collection("tasks").CountDocuments(ctx, bson.D{{Key: "tenantID", Value: demomode.UserID}})
	require.NoError(t, err)
	assert.Equal(t, tasks, again, "a second run does not duplicate the content")
	users, err := ses.Collection("users").CountDocuments(ctx, bson.D{{Key: "email", Value: demomode.Email}})
	require.NoError(t, err)
	assert.EqualValues(t, 1, users)
	mine, err := ses.Collection("tasks").CountDocuments(ctx, bson.D{{Key: "tenantID", Value: "real-user"}})
	require.NoError(t, err)
	assert.EqualValues(t, 1, mine, "another tenant's task is untouched")
}
