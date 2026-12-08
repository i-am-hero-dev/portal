package contexts_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/contexts"
)

// TestOwner_RedescribeAndDelete: a new description is checked against the
// other contexts; a context on any task (finished too) is not deleted, an
// unused one is; the created hook runs once per successful Create.
func TestOwner_RedescribeAndDelete(t *testing.T) {
	ses, svc, _, ctx := setup(t)
	tasks := ses.Collection(contexts.TasksCollection)
	svc.WithTasks(tasks)
	var created, pushed []string
	svc.SetNotifier(func(tid string) { pushed = append(pushed, tid) })
	svc.OnCreated(func(_ context.Context, tid, name string) { created = append(created, tid+"/"+name) })

	_, err := svc.Create(ctx, "computer", "work at a computer with the dev tools")
	require.NoError(t, err)
	_, err = svc.Create(ctx, "phone", "calls made on the phone, away from a desk")
	require.NoError(t, err)
	_, err = svc.Create(ctx, "disk", "anything with the disks of the computer")
	require.Error(t, err)
	assert.Equal(t, []string{"t1/computer", "t1/phone"}, created, "the hook runs only after a successful create")

	_, err = svc.Redescribe(ctx, "phone", "short")
	require.ErrorContains(t, err, "10 to 500")
	_, err = svc.Redescribe(ctx, "phone", "now about the computer desk instead")
	require.ErrorContains(t, err, "computer (", "a rewrite that duplicates another context is refused")
	got, err := svc.Redescribe(ctx, "phone", "calls and messages on the phone")
	require.NoError(t, err)
	assert.Equal(t, "calls and messages on the phone", got.Description)
	_, err = svc.Redescribe(ctx, "computer", "work at a computer, any desk with a screen")
	require.NoError(t, err, "its own old description does not count as a duplicate")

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
	// create ×2, redescribe ×2, delete ×1: each change pushes to open pages.
	assert.Equal(t, []string{"t1", "t1", "t1", "t1", "t1"}, pushed)
}
