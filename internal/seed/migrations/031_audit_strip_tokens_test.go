package migrations_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// TestAuditStripTokens: provider tokens leave both snapshots, the rest stays,
// and a second run is harmless (HERO-354).
func TestAuditStripTokens(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_audit_strip")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))

	user := bson.D{{Key: "name", Value: "a"}, {Key: "authProviders", Value: bson.A{
		bson.D{{Key: "type", Value: "github"}, {Key: "accessToken", Value: "v1:k1:x"}, {Key: "refreshToken", Value: "v1:k1:y"}},
	}}}
	_, err = ses.Collection("audit_logs").InsertOne(ctx, bson.D{{Key: "from", Value: user}, {Key: "to", Value: user}})
	require.NoError(t, err)

	m := migrations.AuditStripTokens(ses)
	require.NoError(t, m.Up(ctx))
	require.NoError(t, m.Up(ctx))

	var doc struct {
		From struct {
			Name string   `bson:"name"`
			P    []bson.M `bson:"authProviders"`
		} `bson:"from"`
		To struct {
			P []bson.M `bson:"authProviders"`
		} `bson:"to"`
	}
	require.NoError(t, ses.Collection("audit_logs").FindOne(ctx, bson.D{}).Decode(&doc))
	assert.Equal(t, "a", doc.From.Name)
	for _, p := range append(doc.From.P, doc.To.P...) {
		assert.Equal(t, "github", p["type"])
		assert.NotContains(t, p, "accessToken")
		assert.NotContains(t, p, "refreshToken")
	}
}
