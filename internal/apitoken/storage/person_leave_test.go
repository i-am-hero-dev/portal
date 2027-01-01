//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// Leaving a tenant revokes the person's keys there and nowhere else.
func TestRevokePerson(t *testing.T) {
	ses, ctx := dockermongo.OwnDatabase(t), context.Background()
	for _, row := range [][2]string{{"team", "bob"}, {"team", "alice"}, {"bob", "bob"}} {
		_, err := ses.Collection("api_tokens").InsertOne(ctx, bson.M{"tenantID": row[0], "userID": row[1], "tokenHash": row[0] + row[1]})
		require.NoError(t, err)
	}
	store := storage.NewMongoStorage(ses)
	n, err := store.RevokePerson(ctx, "team", "bob", utc.Now())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	live, err := ses.Collection("api_tokens").CountDocuments(ctx, bson.M{"revokedAt": nil})
	require.NoError(t, err)
	assert.EqualValues(t, 2, live)
	_, err = store.RevokePerson(ctx, "bob", "bob", utc.Now())
	require.Error(t, err, "a personal tenant is nobody's to leave")
}
