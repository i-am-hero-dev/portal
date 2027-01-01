package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// Each task with questions gets the number of its open ones; a task with
// none gets no field; a second run changes no number.
func TestOpenQuestionsCount(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()

	answered := bson.D{{Key: "id", Value: "Q2"}, {Key: "answeredAt", Value: bson.NewDateTimeFromTime(bson.NewObjectID().Timestamp())}}
	mixed, allDone, none := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err := ses.Collection("tasks").InsertMany(ctx, []any{
		bson.D{{Key: "_id", Value: mixed}, {Key: "questions", Value: bson.A{openQ("Q1", ""), answered, openQ("Q3", "")}}},
		bson.D{{Key: "_id", Value: allDone}, {Key: "questions", Value: bson.A{answered}}},
		bson.D{{Key: "_id", Value: none}},
	})
	require.NoError(t, err)

	run := func() {
		require.NoError(t, migrations.OpenQuestionsCount(ses, zap.NewNop()).Up(ctx))
	}
	count := func(id bson.ObjectID) (int32, bool) {
		var doc struct {
			N *int32 `bson:"openQuestions"`
		}
		require.NoError(t, ses.Collection("tasks").FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&doc))
		if doc.N == nil {
			return 0, false
		}
		return *doc.N, true
	}
	for range 2 {
		run()
		n, ok := count(mixed)
		assert.True(t, ok)
		assert.EqualValues(t, 2, n)
		n, ok = count(allDone)
		assert.True(t, ok)
		assert.EqualValues(t, 0, n)
		_, ok = count(none)
		assert.False(t, ok, "a task without a questions array gets no field")
	}
}
