package contexts_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/tenant"
)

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

// TestMerge_RetagsTenantOnly: merge disk into computer retags the tenant's
// tasks without a second computer, leaves other tenants alone, deletes disk.
func TestMerge_RetagsTenantOnly(t *testing.T) {
	ses, svc, _, ctx := setup(t)
	tasks := ses.Collection(contexts.TasksCollection)
	svc.WithTasks(tasks)
	_, err := svc.Create(ctx, "computer", "work at a computer with the dev tools")
	require.NoError(t, err)
	person := tenant.Set(context.Background(), "t1")
	require.NoError(t, svc.Ensure(person, "disk"))

	a, b, other := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	ins := func(id bson.ObjectID, tid string, keys ...string) {
		tags := make(bson.A, 0, len(keys))
		for _, k := range keys {
			tags = append(tags, bson.D{{Key: "key", Value: k}})
		}
		_, ierr := tasks.InsertOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tid}, {Key: "tags", Value: tags}})
		require.NoError(t, ierr)
	}
	ins(a, "t1", "disk")
	ins(b, "t1", "disk", "computer")
	ins(other, "t2", "disk")

	_, err = svc.Merge(ctx, "t1", "disk", "nope")
	require.Error(t, err, "into must exist")
	n, err := svc.Merge(ctx, "t1", "disk", "computer")
	require.NoError(t, err)
	assert.Equal(t, int64(2), n)

	assert.Equal(t, []string{"computer"}, keys(t, tasks, a))
	assert.Equal(t, []string{"computer"}, keys(t, tasks, b), "no duplicate computer")
	assert.Equal(t, []string{"disk"}, keys(t, tasks, other), "other tenant untouched")
	ok, err := svc.Exists(ctx, "disk")
	require.NoError(t, err)
	assert.False(t, ok)
}

// TestContextCleanup_Migration: version 30 stays registered but changes
// nothing: its tag lists were the hosted instance's own data (HERO-321).
func TestContextCleanup_Migration(t *testing.T) {
	ses, _, _, ctx := setup(t)
	tasks := ses.Collection(contexts.TasksCollection)
	id := bson.NewObjectID()
	_, err := tasks.InsertOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: "t1"}, {Key: "tags", Value: bson.A{
		bson.D{{Key: "key", Value: "seo"}}, bson.D{{Key: "key", Value: "disk"}}, bson.D{{Key: "key", Value: "music"}},
	}}})
	require.NoError(t, err)

	m := migrations.ContextCleanup(ses)
	assert.Equal(t, 30, m.Version)
	require.NoError(t, m.Up(ctx))

	assert.ElementsMatch(t, []string{"seo", "disk", "music"}, keys(t, tasks, id), "a self-hosted database keeps its tags")
}
