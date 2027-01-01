package storage_test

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
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	proj := func(tenantID, key, area string, age int) bson.D {
		return bson.D{{Key: "tenantID", Value: tenantID}, {Key: "key", Value: key}, {Key: "area", Value: area}, {Key: "createdAt", Value: t0.Add(time.Duration(age) * time.Hour)}}
	}
	_, err := ses.Collection("projects").InsertMany(ctx, []any{
		// u1: GARAGE is used twice, the agent's "garage" once.
		proj("u1", "HERO", "GARAGE", 1), proj("u1", "DEMO", "GARAGE", 2), proj("u1", "BLOG", "garage", 0),
		proj("u1", "DOCS", "acme", 3), proj("u1", "SHOP", "acme", 4),
		proj("u1", "LOOSE", "", 5),
		// u2: a tie, the oldest project decides ("Home").
		proj("u2", "A", "home", 5), proj("u2", "B", "Home", 1),
		// u3 keeps its own "GARAGE": tenants never merge.
		proj("u3", "C", "GARAGE", 1),
	})
	require.NoError(t, err)
	_, err = ses.Collection("api_tokens").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "u1"}, {Key: "areas", Value: bson.A{"garage", "Garden"}}},
		bson.D{{Key: "tenantID", Value: "u1"}, {Key: "areas", Value: bson.A{"GARAGE", "garage"}}},
	})
	require.NoError(t, err)
	_, err = ses.Collection("oauthCodes").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "u1"}, {Key: "areas", Value: bson.A{"Acme"}}})
	require.NoError(t, err)
	_, err = ses.Collection("users").InsertMany(ctx, []any{
		bson.D{{Key: "tenantID", Value: "u1"}, {Key: "preferences", Value: bson.D{{Key: "focusArea", Value: "Garage"}}}},
		bson.D{{Key: "tenantID", Value: "u2"}, {Key: "preferences", Value: bson.D{{Key: "focusArea", Value: "HOME"}}}},
	})
	require.NoError(t, err)

	m := migrations.AreaCase(ses)
	require.NoError(t, m.Up(ctx))

	assert.ElementsMatch(t, []string{"GARAGE", "GARAGE", "GARAGE", "acme", "acme", ""}, areasOf(t, ses, "projects", bson.D{{Key: "tenantID", Value: "u1"}}))
	assert.ElementsMatch(t, []string{"Home", "Home"}, areasOf(t, ses, "projects", bson.D{{Key: "tenantID", Value: "u2"}}))
	assert.Equal(t, []string{"GARAGE"}, areasOf(t, ses, "projects", bson.D{{Key: "tenantID", Value: "u3"}}))

	tokens := areasOf(t, ses, "api_tokens", bson.D{})
	assert.ElementsMatch(t, []string{"", "GARAGE", "Garden", "", "GARAGE"}, tokens, "token areas follow, equal names collapse, unknown areas stay")
	assert.Equal(t, []string{"", "acme"}, areasOf(t, ses, "oauthCodes", bson.D{}))

	var u1, u2 struct {
		Preferences struct {
			FocusArea string `bson:"focusArea"`
		} `bson:"preferences"`
	}
	require.NoError(t, ses.Collection("users").FindOne(ctx, bson.D{{Key: "tenantID", Value: "u1"}}).Decode(&u1))
	require.NoError(t, ses.Collection("users").FindOne(ctx, bson.D{{Key: "tenantID", Value: "u2"}}).Decode(&u2))
	assert.Equal(t, "GARAGE", u1.Preferences.FocusArea)
	assert.Equal(t, "Home", u2.Preferences.FocusArea)

	// Idempotent: a second run finds nothing to change.
	before := areasOf(t, ses, "projects", bson.D{})
	require.NoError(t, m.Up(ctx))
	assert.ElementsMatch(t, before, areasOf(t, ses, "projects", bson.D{}))
}
