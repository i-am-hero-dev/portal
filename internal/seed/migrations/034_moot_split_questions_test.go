package migrations_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func openQ(id, ref string) bson.D {
	return bson.D{{Key: "id", Value: id}, {Key: "text", Value: "q"}, {Key: "ref", Value: ref}, {Key: "answeredAt", Value: nil}}
}

// A split offer left open on a done task and on a task with subtasks is closed
// as moot; the offer on a live task without subtasks, and every question the
// owner asked (no split ref), stay open; a second run changes nothing.
func TestMootSplitQuestions_OnlyTheOffersThatAreVoid(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_moot_split")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))

	done, parent, live := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{
		bson.D{{Key: "_id", Value: done}, {Key: "status", Value: "done"}, {Key: "questions", Value: bson.A{openQ("Q1", "tiersplit:g1"), openQ("Q2", "")}}},
		bson.D{{Key: "_id", Value: parent}, {Key: "status", Value: "in_progress"}, {Key: "questions", Value: bson.A{openQ("Q1", "tiersplit:g2")}}},
		bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "status", Value: "todo"}, {Key: "parentTaskID", Value: parent}},
		bson.D{{Key: "_id", Value: live}, {Key: "status", Value: "todo"}, {Key: "questions", Value: bson.A{openQ("Q1", "tiersplit:g3")}}},
	})
	require.NoError(t, err)

	m := migrations.MootSplitQuestions(ses, zap.NewNop())
	require.NoError(t, m.Up(ctx))
	require.NoError(t, m.Up(ctx))

	state := func(id bson.ObjectID, qid string) (answeredWith string, open bool) {
		var doc struct {
			Questions []struct {
				ID           string `bson:"id"`
				AnsweredWith string `bson:"answeredWith"`
				AnsweredAt   any    `bson:"answeredAt"`
			} `bson:"questions"`
		}
		require.NoError(t, ses.Collection("tasks").FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&doc))
		for _, q := range doc.Questions {
			if q.ID == qid {
				return q.AnsweredWith, q.AnsweredAt == nil
			}
		}
		t.Fatalf("question %s not found", qid)
		return "", false
	}
	with, open := state(done, "Q1")
	require.Equal(t, "moot", with)
	require.False(t, open)
	_, open = state(done, "Q2")
	require.True(t, open, "the owner's question is not touched")
	with, open = state(parent, "Q1")
	require.Equal(t, "moot", with)
	require.False(t, open)
	_, open = state(live, "Q1")
	require.True(t, open, "a live task without subtasks keeps its offer")
}
