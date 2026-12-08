package migrations_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func areasOf(t *testing.T, ses *mg.Session, coll string, filter bson.D) []string {
	t.Helper()
	cur, err := ses.Collection(coll).Find(context.Background(), filter)
	require.NoError(t, err)
	var docs []struct {
		Key   string   `bson:"key"`
		Area  string   `bson:"area"`
		Areas []string `bson:"areas"`
	}
	require.NoError(t, cur.All(context.Background(), &docs))
	var out []string
	for _, d := range docs {
		out = append(out, d.Area)
		out = append(out, d.Areas...)
	}
	return out
}

// Case variants of one area are merged per tenant into the most used
// spelling (tie: the oldest project); tokens, oauth codes and the profile
// focus follow. A second run changes nothing.
func TestAreaCase_MergesVariantsAndFollowsReferences(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_area_case")
	require.NoError(t, ses.Connect(context.Background()))
	ctx := context.Background()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	proj := func(tenantID, key, area string, age int) bson.D {
		return bson.D{{Key: "tenantID", Value: tenantID}, {Key: "key", Value: key}, {Key: "area", Value: area}, {Key: "createdAt", Value: t0.Add(time.Duration(age) * time.Hour)}}
	}
	_, err = ses.Collection("projects").InsertMany(ctx, []any{
		// u1: SOFTHOBBY is used twice, the agent's "softhobby" once.
		proj("u1", "HERO", "SOFTHOBBY", 1), proj("u1", "AGENT", "SOFTHOBBY", 2), proj("u1", "XF", "softhobby", 0),
		proj("u1", "BS", "acme", 3), proj("u1", "PAD", "acme", 4),
		proj("u1", "LOOSE", "", 5),
		// u2: a tie, the oldest project decides ("Home").
		proj("u2", "A", "home", 5), proj("u2", "B", "Home", 1),
		// u3 keeps its own "SOFTHOBBY": tenants never merge.
		proj("u3", "C", "SOFTHOBBY", 1),
	})
	require.NoError(t, err)
	_, err = ses.Collection("api_tokens").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "u1"}, {Key: "areas", Value: bson.A{"softhobby", "Garden"}}},
		bson.D{{Key: "tenantID", Value: "u1"}, {Key: "areas", Value: bson.A{"SOFTHOBBY", "softhobby"}}},
	})
	require.NoError(t, err)
	_, err = ses.Collection("oauthCodes").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "u1"}, {Key: "areas", Value: bson.A{"Acme"}}})
	require.NoError(t, err)
	_, err = ses.Collection("users").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "u1"}, {Key: "preferences", Value: bson.D{{Key: "focusArea", Value: "Softhobby"}}}},
		bson.D{{Key: "tenantID", Value: "u2"}, {Key: "preferences", Value: bson.D{{Key: "focusArea", Value: "HOME"}}}},
	})
	require.NoError(t, err)

	m := migrations.AreaCase(ses)
	require.NoError(t, m.Up(ctx))

	assert.ElementsMatch(t, []string{"SOFTHOBBY", "SOFTHOBBY", "SOFTHOBBY", "acme", "acme", ""}, areasOf(t, ses, "projects", bson.D{{Key: "tenantID", Value: "u1"}}))
	assert.ElementsMatch(t, []string{"Home", "Home"}, areasOf(t, ses, "projects", bson.D{{Key: "tenantID", Value: "u2"}}))
	assert.Equal(t, []string{"SOFTHOBBY"}, areasOf(t, ses, "projects", bson.D{{Key: "tenantID", Value: "u3"}}))

	tokens := areasOf(t, ses, "api_tokens", bson.D{})
	assert.ElementsMatch(t, []string{"", "SOFTHOBBY", "Garden", "", "SOFTHOBBY"}, tokens, "token areas follow, equal names collapse, unknown areas stay")
	assert.Equal(t, []string{"", "acme"}, areasOf(t, ses, "oauthCodes", bson.D{}))

	var u1, u2 struct {
		Preferences struct {
			FocusArea string `bson:"focusArea"`
		} `bson:"preferences"`
	}
	require.NoError(t, ses.Collection("users").FindOne(ctx, bson.D{{Key: "tenantID", Value: "u1"}}).Decode(&u1))
	require.NoError(t, ses.Collection("users").FindOne(ctx, bson.D{{Key: "tenantID", Value: "u2"}}).Decode(&u2))
	assert.Equal(t, "SOFTHOBBY", u1.Preferences.FocusArea)
	assert.Equal(t, "Home", u2.Preferences.FocusArea)

	// Idempotent: a second run finds nothing to change.
	before := areasOf(t, ses, "projects", bson.D{})
	require.NoError(t, m.Up(ctx))
	assert.ElementsMatch(t, before, areasOf(t, ses, "projects", bson.D{}))
}
