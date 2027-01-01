//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func setup(t *testing.T) (*mg.Session, *contexts.Service, context.Context) {
	t.Helper()
	ses := dockermongo.SharedSession(t, "test_contexts")
	ctx := context.Background()
	store := contexts.NewStore(ses.Collection(contexts.Collection))
	require.NoError(t, store.EnsureIndexes(ctx))
	svc, err := contexts.NewService(store, zap.NewNop())
	require.NoError(t, err)
	agent := actor.Set(tenant.Set(ctx, "t1"), actor.Actor{ID: "tok", Type: actor.TypeAgent})
	return ses, svc, agent
}

// keys returns a task's tags as "key" or "key:value".
func keys(t *testing.T, tasks *mongo.Collection, id bson.ObjectID) []string {
	t.Helper()
	var doc struct {
		Tags []struct{ Key, Value string } `bson:"tags"`
	}
	require.NoError(t, tasks.FindOne(context.Background(), bson.D{{Key: "_id", Value: id}}).Decode(&doc))
	out := []string{}
	for _, tg := range doc.Tags {
		if tg.Value != "" {
			out = append(out, tg.Key+":"+tg.Value)
		} else {
			out = append(out, tg.Key)
		}
	}
	return out
}

// rev returns the write counter of a task.
func rev(t *testing.T, tasks *mongo.Collection, id bson.ObjectID) int64 {
	t.Helper()
	var doc struct {
		Rev int64 `bson:"rev"`
	}
	require.NoError(t, tasks.FindOne(context.Background(), bson.D{{Key: "_id", Value: id}}).Decode(&doc))
	return doc.Rev
}
