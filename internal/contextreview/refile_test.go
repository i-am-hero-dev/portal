package contextreview_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/contextreview"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// readsForCheck expects the vector write and the read of what to compare with.
func (g *rig) readsForCheck(t *testing.T) {
	t.Helper()
	g.stores("t1", "laptop", "the notebook machine", []float32{1, 0.05, 0}, 1)
	g.lists(t, "t1", vectored("t1", "computer", "work at a computer", 1, 0, 0), vectored("t1", "laptop", "the notebook machine", 1, 0.05, 0))
}

// The description changes after the vectors were stored and before the
// item is confirmed: the item is taken back.
func TestMeaning_RedescribeWhileFilingTakesTheItemBack(t *testing.T) {
	g := newRig(t)
	g.readsForCheck(t)
	var steps []string
	var id bson.ObjectID
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Run(func(_ context.Context, doc any, _ ...optsInsert) {
		th, ok := doc.(*thoughtmodel.Thought)
		require.True(t, ok)
		id, steps = th.ID, append(steps, "filed")
	}).Return(&mongo.InsertOneResult{}, nil).Once()
	g.r.SetBeforeRecheck(func() { steps = append(steps, "redescribed") })
	g.contexts.EXPECT().CountDocuments(mock.Anything, described("t1", "laptop", "the notebook machine")).
		Run(func(context.Context, any, ...optsCount) { steps = append(steps, "rechecked") }).Return(0, nil).Once()
	var taken any
	g.inbox.EXPECT().DeleteOne(mock.Anything, mock.Anything).Run(func(_ context.Context, filter any, _ ...optsDelete) {
		taken, steps = filter, append(steps, "taken back")
	}).Return(&mongo.DeleteResult{DeletedCount: 1}, nil).Once()
	// The mark is cleared for the old description only, so the new one stays pending.
	g.finishes("t1", "laptop", "the notebook machine")

	_, err := g.r.Check(context.Background(), laptopCheck())
	require.NoError(t, err)
	assert.Equal(t, []string{"filed", "redescribed", "rechecked", "taken back"}, steps)
	assert.Equal(t, bson.D{{Key: "_id", Value: id}, {Key: "status", Value: thoughtmodel.StatusRaw}}, taken, "only its own untouched item")
	assert.Empty(t, g.pub.types())
}

// A retry meets the item an earlier try filed while the description still
// matched: the redescribe since does not take that item back.
func TestMeaning_RetryKeepsTheEarlierItem(t *testing.T) {
	g := newRig(t)
	g.readsForCheck(t)
	// A duplicate is not rechecked, so a new description does not take it back.
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Return(nil, duplicate()).Once()
	g.r.SetBeforeRecheck(func() { t.Error("a duplicate is not rechecked") })
	g.finishes("t1", "laptop", "the notebook machine")

	filed, err := g.r.Check(context.Background(), laptopCheck())
	require.NoError(t, err)
	assert.True(t, filed)
	assert.Empty(t, g.pub.types(), "the earlier try announced it")

	// The sweep finds a described context that is still unchecked.
	g.sweeps(t, bson.NilObjectID, pendingRow("t1", "garden"))
	list, err := g.r.Unchecked(context.Background())
	require.NoError(t, err)
	assert.Contains(t, list, contextreview.Input{TenantID: "t1", Name: "garden"})
}
