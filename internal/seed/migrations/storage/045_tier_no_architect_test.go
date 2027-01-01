//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func TestTierNoArchitect(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()
	old := tasktier.Builtin()
	for i := range old {
		old[i].NoArchitect = false
	}
	edited := old.Clone()
	edited[0].Describe = "Our own words."
	_, err := ses.Collection("task_tier_user").InsertMany(ctx, []any{
		bson.M{"tenantID": "copy", "tiers": old}, bson.M{"tenantID": "edited", "tiers": edited},
	})
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, migrations.TierNoArchitect(ses, zap.NewNop()).Up(ctx))
	}

	read := func(tenant string) string {
		var row tasktier.UserRow
		require.NoError(t, ses.Collection("task_tier_user").FindOne(ctx, bson.D{{Key: "tenantID", Value: tenant}}).Decode(&row))
		return row.Tiers.Version()
	}
	assert.Equal(t, tasktier.Builtin().Version(), read("copy"))
	assert.Equal(t, edited.Version(), read("edited"), "the owner's words stay")
}

// The owner saves another set after the migration has read the old one.
func TestTierNoArchitect_AnEditMeanwhile(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()
	old := tasktier.Builtin()
	for i := range old {
		old[i].NoArchitect = false
	}
	edited := old.Clone()
	edited[0].Describe = "Our own words."
	sets := ses.Collection("task_tier_user")
	_, err := sets.InsertOne(ctx, bson.M{"tenantID": "copy", "tiers": old})
	require.NoError(t, err)
	require.NoError(t, migrations.TierNoArchitect(afterFind(t, ses, func() {
		_, uerr := sets.UpdateOne(ctx, bson.D{{Key: "tenantID", Value: "copy"}}, bson.D{{Key: "$set", Value: bson.D{{Key: "tiers", Value: edited}}}})
		require.NoError(t, uerr)
	}), zap.NewNop()).Up(ctx))
	var row tasktier.UserRow
	require.NoError(t, sets.FindOne(ctx, bson.D{}).Decode(&row))
	assert.Equal(t, edited.Version(), row.Tiers.Version())
}

func TestFirstHandOut(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := context.Background()
	moved := func(to string) bson.A { return bson.A{bson.M{"from": "todo", "to": to}} }
	kept := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	_, err := ses.Collection("tasks").InsertMany(ctx, []any{
		bson.M{"_id": "new", "status": "todo"}, bson.M{"_id": "parked", "status": "someday", "statusHistory": moved("someday")},
		bson.M{"_id": "worked", "status": "todo", "statusHistory": moved("in_progress")}, bson.M{"_id": "reviewed", "status": "review"}, bson.M{"_id": "assigned", "status": "todo", "assignment": bson.M{"sessionID": "s1"}},
		bson.M{"_id": "known", "status": "review", "firstHandOut": bson.M{"at": kept}},
	})
	require.NoError(t, err)
	require.NoError(t, migrations.FirstHandOut(ses, zap.NewNop()).Up(ctx))
	for id, want := range map[string]bool{"new": false, "parked": false, "worked": true, "reviewed": true, "assigned": true, "known": true} {
		var row struct {
			First *struct {
				At time.Time `bson:"at"`
			} `bson:"firstHandOut"`
		}
		require.NoError(t, ses.Collection("tasks").FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&row))
		assert.Equal(t, want, row.First != nil, id)
		if id == "known" {
			assert.True(t, row.First.At.Equal(kept))
		}
	}
}

// afterFind is a session on the database of ses that calls do once, after a find.
func afterFind(t *testing.T, ses *mg.Session, do func()) *mg.Session {
	t.Helper()
	var once sync.Once
	client, err := mongo.Connect(options.Client().ApplyURI(dockermongo.SharedURI(t)).SetMonitor(&event.CommandMonitor{
		Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if e.CommandName == "find" {
				once.Do(do)
			}
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, client.Disconnect(context.Background())) })
	return mg.NewSessionFromClient(client, ses.Collection("x").Database().Name())
}
