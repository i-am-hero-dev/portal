//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/contexts"
)

// TestOwner_RedescribeAndDelete: a new description is stored; a context on
// any task (finished too) is counted and not deleted, an unused one is.
func TestOwner_RedescribeAndDelete(t *testing.T) {
	ses, svc, ctx := setup(t)
	tasks := ses.Collection(contexts.TasksCollection)
	svc.WithTasks(tasks)
	_, err := svc.Create(ctx, "computer", "work at a computer with the dev tools")
	require.NoError(t, err)
	_, err = svc.Create(ctx, "phone", "calls made on the phone, away from a desk")
	require.NoError(t, err)
	_, err = svc.Redescribe(ctx, "phone", "calls and messages on the phone")
	require.NoError(t, err)
	all, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, "calls and messages on the phone", all[1].Description)

	_, err = tasks.InsertOne(ctx, bson.D{{Key: "tenantID", Value: "t1"}, {Key: "status", Value: "done"}, {Key: "tags", Value: bson.A{bson.D{{Key: "key", Value: "phone"}}}}})
	require.NoError(t, err)
	require.ErrorContains(t, svc.Delete(ctx, "phone"), "is on 1 task (", "singular")
	uses, err := svc.Uses(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), uses["phone"], "finished tasks count: the page hides Delete")
	assert.Zero(t, uses["computer"])
	require.NoError(t, svc.Delete(ctx, "computer"))
	ok, err := svc.Exists(ctx, "computer")
	require.NoError(t, err)
	assert.False(t, ok)
	require.Error(t, svc.Delete(ctx, "computer"), "gone")
}
