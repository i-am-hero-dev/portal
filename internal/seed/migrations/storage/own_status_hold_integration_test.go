//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func workflowWith(status string) bson.D {
	return bson.D{
		{Key: "statuses", Value: bson.A{"queued", status, "done"}},
		{Key: "transitions", Value: bson.D{{Key: "queued", Value: bson.A{status}}, {Key: status, Value: bson.A{"done"}}}},
	}
}

func everything(t *testing.T, ses *mg.Session) map[string][]bson.M {
	t.Helper()
	all := map[string][]bson.M{}
	for _, name := range []string{"projects", "tasks"} {
		cur, err := ses.Collection(name).Find(context.Background(), bson.D{})
		require.NoError(t, err)
		var rows []bson.M
		require.NoError(t, cur.All(context.Background(), &rows))
		all[name] = rows
	}
	return all
}

// The update stops before it changes anything, and goes on after a person has
// renamed the status. The old hub may save the old workflow over that rename at
// any time: then the update stops again.
func TestNoOwnStatusHold(t *testing.T) {
	ses, ctx := dockermongo.OwnDatabase(t), context.Background()
	add := func(key, status string, deleted any) bson.ObjectID {
		id := bson.NewObjectID()
		_, err := ses.Collection("projects").InsertOne(ctx, bson.M{"_id": id, "tenantID": "acme", "key": key, "deletedAt": deleted,
			"settings": bson.M{"statusWorkflow": workflowWith(status)}})
		require.NoError(t, err)
		_, err = ses.Collection("tasks").InsertOne(ctx, bson.M{"tenantID": "acme", "projectID": id, "status": "queued"})
		require.NoError(t, err)
		return id
	}
	set := func(id bson.ObjectID, status string) {
		_, err := ses.Collection("projects").UpdateByID(ctx, id, bson.M{"$set": bson.M{"settings.statusWorkflow": workflowWith(status)}})
		require.NoError(t, err)
	}
	ran, migrated := 0, 0
	update := func() error {
		runner := seed.NewRunner(zap.NewNop(), ses.Collection("migrations"))
		runner.Register(seed.Migration{Version: 1, Description: "an earlier one", Up: func(context.Context) error {
			ran++
			return nil
		}})
		runner.Require(migrations.NoOwnStatusHold(ses))
		return runner.Run(ctx)
	}
	own, second := add("DEMO", "hold", nil), add("SHOP", "hold", nil)
	add("TOY", "on_hold", nil)
	gone := add("GONE", "hold", utc.Now())
	_, err := ses.Collection("projects").InsertOne(ctx, bson.M{"key": "PLAIN"}) // the default workflow
	require.NoError(t, err)

	stops := func(named, notNamed []string) {
		t.Helper()
		before := everything(t, ses)
		refused := update()
		require.Error(t, refused)
		for _, key := range named {
			assert.Contains(t, refused.Error(), key)
		}
		for _, key := range notNamed {
			assert.NotContains(t, refused.Error(), key)
		}
		assert.Equal(t, before, everything(t, ses), "nothing is changed")
		assert.Equal(t, migrated, ran, "no migration ran")
	}
	stops([]string{"DEMO", own.Hex(), "SHOP", second.Hex()}, []string{"TOY", "GONE", "PLAIN"})

	set(own, "paused")
	stops([]string{"SHOP"}, []string{"DEMO"})
	set(second, "paused")
	set(own, "hold") // the old hub saves the workflow it read before the rename
	stops([]string{"DEMO"}, []string{"SHOP"})

	set(own, "paused")
	// A subtask left in hold: the old hub does not count it when a status goes.
	left, err := ses.Collection("tasks").InsertOne(ctx, bson.M{"tenantID": "acme", "projectID": own, "parentTaskID": second, "key": "DEMO-7", "status": "hold"})
	require.NoError(t, err)
	stops([]string{"DEMO-7"}, []string{"SHOP"})
	_, err = ses.Collection("tasks").UpdateByID(ctx, left.InsertedID, bson.M{"$set": bson.M{"status": "paused"}})
	require.NoError(t, err)

	// Of a deleted project, deleted itself, or on the built-in hold.
	_, err = ses.Collection("tasks").InsertMany(ctx, []any{
		bson.M{"projectID": gone, "status": "hold"},
		bson.M{"projectID": own, "status": "hold", "deletedAt": utc.Now()},
		bson.M{"projectID": own, "key": "DEMO-8", "status": "hold", "heldFrom": "queued"},
	})
	require.NoError(t, err)
	before := everything(t, ses)
	require.NoError(t, update())
	assert.Equal(t, 1, ran)
	assert.Equal(t, before, everything(t, ses))

	// The new hub did not start after that. The old one saves the old workflow, and
	// a task of the new one that was saved there has an empty heldFrom.
	migrated = 1
	set(own, "hold")
	stops([]string{"DEMO"}, []string{"SHOP"})
	set(own, "paused")
	_, err = ses.Collection("tasks").UpdateByID(ctx, left.InsertedID, bson.M{"$set": bson.M{"status": "hold", "heldFrom": ""}})
	require.NoError(t, err)
	stops([]string{"DEMO-7"}, []string{"SHOP", "DEMO-8"})
	_, err = ses.Collection("tasks").UpdateByID(ctx, left.InsertedID, bson.M{"$set": bson.M{"status": "paused"}})
	require.NoError(t, err)
	require.NoError(t, update())
	assert.Equal(t, 1, ran)
}
