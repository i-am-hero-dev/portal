package repofile_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// gone answers that the task is not there, once the delete has happened.
func gone(t *testing.T, deleted *bool) func(context.Context, bson.ObjectID) (*model.Task, error) {
	t.Helper()
	return func(context.Context, bson.ObjectID) (*model.Task, error) {
		require.True(t, *deleted, "the look comes after the delete")
		return nil, task.ErrTaskNotFound
	}
}

func tenantOf(ctx context.Context) context.Context { return tenant.Set(ctx, "alice") }

// What a start that fails calls. The outcome on the database is in the storage package.

func TestStarter_ProjectDeletedDuringAStartThatFails(t *testing.T) {
	deleted := false
	d := noTemporal(t, func() { deleted = true })
	look := d.tasks.EXPECT().FindByID(mock.Anything, d.id).RunAndReturn(gone(t, &deleted)).Once()
	mock.InOrder(d.forgets("a.svg"), d.signal, d.notes("a.svg"), look, d.drops())
	require.ErrorContains(t, d.start.OnLinkFiles(d.ctx, d.id, []string{key("a.svg")}), "temporal is down")
}

func TestStarter_TaskDeletedWhileNoReadStarts(t *testing.T) {
	ctx, end := context.WithCancel(context.Background())
	d := noTemporal(t, end)
	look := d.tasks.EXPECT().FindByID(mock.Anything, d.id).Return(nil, task.ErrTaskNotFound).Once()
	mock.InOrder(d.signal, look, d.drops())
	require.ErrorContains(t, d.start.OnLinkFiles(tenantOf(ctx), d.id, nil), "temporal is down")
}

func TestStarter_LastLinkRemovedWhileNoReadStarts(t *testing.T) {
	d := noTemporal(t, nil)
	mock.InOrder(d.signal, d.looks(), d.drops(), d.looks())
	require.ErrorContains(t, d.start.OnLinkFiles(d.ctx, d.id, nil), "temporal is down")
}

func TestStarter_LinkAddedAgainDuringTheDrop(t *testing.T) {
	d := noTemporal(t, nil)
	mock.InOrder(d.signal, d.looks(), d.drops(link("a.txt")), d.looks(), d.notes("a.txt"))
	require.ErrorContains(t, d.start.OnLinkFiles(d.ctx, d.id, nil), "temporal is down")
}

func TestStarter_LinkAddedAndQueuedDuringTheDrop(t *testing.T) {
	d := noTemporal(t, nil)
	mock.InOrder(d.signal, d.looks(), d.drops(link("b.txt")), d.looks(), d.notes("b.txt"))
	require.ErrorContains(t, d.start.OnLinkFiles(d.ctx, d.id, nil), "temporal is down")
}
