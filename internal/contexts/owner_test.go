package contexts_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/pkg/mg"
)

// TestOwner_RedescribeAndDelete: a new description is checked against the
// other contexts; a context on any task is not deleted, an unused one is;
// the created hook runs once per successful Create.
func TestOwner_RedescribeAndDelete(t *testing.T) {
	f := setup(t)
	var created, pushed []string
	f.svc.SetNotifier(func(tid string) { pushed = append(pushed, tid) })
	f.svc.OnCreated(func(_ context.Context, tid, name string) { created = append(created, tid+"/"+name) })

	f.missing("computer")
	f.listed()
	f.inserted()
	_, err := f.svc.Create(f.ctx, "computer", computer.Description)
	require.NoError(t, err)
	f.missing("phone")
	f.listed(computer)
	f.inserted()
	_, err = f.svc.Create(f.ctx, "phone", phone.Description)
	require.NoError(t, err)
	f.missing("laptop")
	f.listed(computer, phone)
	_, err = f.svc.Create(f.ctx, "laptop", "work at the computer with dev tools")
	require.Error(t, err, "a near copy of computer is refused at once")
	assert.Equal(t, []string{"t1/computer", "t1/phone"}, created, "the hook runs only after a successful create")

	f.found(phone)
	_, err = f.svc.Redescribe(f.ctx, "phone", "short")
	require.ErrorContains(t, err, "10 to 500")
	f.found(phone)
	f.listed(computer, phone)
	_, err = f.svc.Redescribe(f.ctx, "phone", computer.Description)
	require.ErrorContains(t, err, "computer (", "a rewrite that copies another context is refused")
	f.found(phone)
	f.listed(computer, phone)
	written := f.described()
	got, err := f.svc.Redescribe(f.ctx, "phone", "calls and messages on the phone")
	require.NoError(t, err)
	assert.Equal(t, "calls and messages on the phone", got.Description)
	assert.Equal(t, "calls and messages on the phone", written.Description)
	f.found(computer)
	f.listed(computer, phone)
	f.described()
	_, err = f.svc.Redescribe(f.ctx, "computer", "work at a computer, any desk with a screen")
	require.NoError(t, err, "its own old description does not count as a duplicate")

	onTasks := func(name string) bson.D {
		plain := bson.D{{Key: "key", Value: name}, {Key: "value", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}}
		return mg.MustWithTenant(f.ctx, bson.D{{Key: "tags", Value: bson.D{{Key: "$elemMatch", Value: plain}}}})
	}
	f.found(phone)
	f.tasks.EXPECT().CountDocuments(mock.Anything, onTasks("phone")).Return(1, nil).Once()
	require.ErrorContains(t, f.svc.Delete(f.ctx, "phone"), "is on 1 task (", "singular")
	cur, err := mongo.NewCursorFromDocuments([]any{bson.D{{Key: "_id", Value: "phone"}, {Key: "n", Value: int64(1)}}}, nil, nil)
	require.NoError(t, err)
	f.tasks.EXPECT().Aggregate(mock.Anything, mock.Anything).Return(cur, nil).Once()
	uses, err := f.svc.Uses(f.ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(1), uses["phone"])
	assert.Zero(t, uses["computer"])
	f.found(computer)
	f.tasks.EXPECT().CountDocuments(mock.Anything, onTasks("computer")).Return(0, nil).Once()
	f.rows.EXPECT().DeleteOne(mock.Anything, mg.MustWithTenant(f.ctx, bson.D{{Key: "name", Value: "computer"}})).
		Return(&mongo.DeleteResult{DeletedCount: 1}, nil).Once()
	require.NoError(t, f.svc.Delete(f.ctx, "computer"))
	f.missing("computer")
	ok, err := f.svc.Exists(f.ctx, "computer")
	require.NoError(t, err)
	assert.False(t, ok)
	f.missing("computer")
	require.Error(t, f.svc.Delete(f.ctx, "computer"), "gone")
	// create ×2, redescribe ×2, delete ×1: each change pushes to open pages.
	assert.Equal(t, []string{"t1", "t1", "t1", "t1", "t1"}, pushed)
}
