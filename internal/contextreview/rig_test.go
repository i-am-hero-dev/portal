package contextreview_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.uber.org/zap"

	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/contextreview/mocks"
)

type (
	optsInsert = options.Lister[options.InsertOneOptions]
	optsCount  = options.Lister[options.CountOptions]
	optsDelete = options.Lister[options.DeleteOneOptions]
)

func reviewed() bson.E { return bson.E{Key: "reviewedAt", Value: "2026-01-02"} }

type rig struct {
	contexts *mocks.Contexts
	inbox    *mocks.Inbox
	pub      *recordingPublisher
	r        *contextreview.Reviewer
}

func newRig(t *testing.T) *rig {
	t.Helper()
	g := &rig{contexts: mocks.NewContexts(t), inbox: mocks.NewInbox(t), pub: &recordingPublisher{}}
	g.r = &contextreview.Reviewer{Contexts: g.contexts, Thoughts: g.inbox, Publisher: g.pub, Log: zap.NewNop()}
	return g
}

// lists expects one read of the tenant's contexts.
func (g *rig) lists(t *testing.T, tenantID string, docs ...any) {
	t.Helper()
	cur, err := mongo.NewCursorFromDocuments(docs, nil, nil)
	require.NoError(t, err)
	g.contexts.EXPECT().Find(mock.Anything, bson.D{{Key: "tenantID", Value: tenantID}}).Return(cur, nil).Once()
}

// sweeps expects one read of the pending contexts of all tenants after an id.
func (g *rig) sweeps(t *testing.T, after bson.ObjectID, rows ...any) {
	t.Helper()
	cur, err := mongo.NewCursorFromDocuments(rows, nil, nil)
	require.NoError(t, err)
	g.contexts.EXPECT().Find(mock.Anything, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$gt", Value: after}}},
		{Key: "unchecked", Value: true},
		{Key: "description", Value: bson.D{{Key: "$gt", Value: ""}}},
	}, mock.Anything).Run(func(_ context.Context, _ any, opts ...options.Lister[options.FindOptions]) {
		var o options.FindOptions
		for _, set := range opts[0].List() {
			require.NoError(t, set(&o))
		}
		assert.Equal(t, int64(50), *o.Limit)
		assert.Equal(t, bson.D{{Key: "_id", Value: 1}}, o.Sort)
		assert.Equal(t, bson.D{{Key: "tenantID", Value: 1}, {Key: "name", Value: 1}}, o.Projection)
	}).Return(cur, nil).Once()
}

func pendingRow(tenantID, name string) bson.D {
	return bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "tenantID", Value: tenantID}, {Key: "name", Value: name}}
}

func described(tenantID, name, description string) bson.D {
	return bson.D{{Key: "tenantID", Value: tenantID}, {Key: "name", Value: name}, {Key: "description", Value: description}}
}

func vectored(tenantID, name, description string, vector ...float32) bson.D {
	return append(described(tenantID, name, description), bson.E{Key: "model", Value: "m"}, bson.E{Key: "vector", Value: vector})
}

// stores expects the vector of one context to be written while it has the description.
func (g *rig) stores(tenantID, name, description string, vector []float32, matched int64) {
	g.contexts.EXPECT().UpdateOne(mock.Anything, described(tenantID, name, description),
		bson.D{{Key: "$set", Value: bson.D{{Key: "model", Value: "m"}, {Key: "vector", Value: vector}}}}).
		Return(&mongo.UpdateResult{MatchedCount: matched}, nil).Once()
}

// finishes expects "unchecked" to be cleared for this description only.
func (g *rig) finishes(tenantID, name, description string) {
	g.contexts.EXPECT().UpdateOne(mock.Anything, described(tenantID, name, description),
		bson.D{{Key: "$set", Value: bson.D{{Key: "unchecked", Value: false}}}}).
		Return(&mongo.UpdateResult{}, nil).Once()
}

// marks expects the review's mark and returns the fields it sets, by name.
func (g *rig) marks(tenantID, name, description string) map[string]any {
	set := map[string]any{}
	g.contexts.EXPECT().UpdateOne(mock.Anything, described(tenantID, name, description), mock.MatchedBy(func(u bson.D) bool {
		fields, ok := u[0].Value.(bson.D)
		for _, f := range fields {
			set[f.Key] = f.Value
		}
		return ok && u[0].Key == "$set"
	})).Return(&mongo.UpdateResult{MatchedCount: 1}, nil).Once()
	return set
}

func duplicate() error {
	return mongo.WriteException{WriteErrors: []mongo.WriteError{{Code: 11000}}}
}
