//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/contextreview"
)

var ofModel = bson.E{Key: "model", Value: "m"}

func TestMeaning_SimilarContextIsStoredAndFiledOnce(t *testing.T) {
	e := newEnv(t)
	e.add(t, "computer", "work at a computer")
	e.add(t, "phone", "calls", ofModel, bson.E{Key: "vector", Value: bson.A{0.0, 1.0, 0.0}})
	e.add(t, "laptop", "the notebook machine", bson.E{Key: "unchecked", Value: true})
	in := contextreview.Input{TenantID: e.tenant, Name: "laptop", Model: "m"}
	texts, err := e.r.Texts(e.ctx, in)
	require.NoError(t, err)
	assert.Equal(t, []string{"laptop", "computer"}, texts.Names)
	check := contextreview.MeaningInput{Input: in, Texts: texts, Vectors: [][]float32{{1, 0.05, 0}, {1, 0, 0}}}
	e.announces()
	filed, err := e.r.Check(e.ctx, check)
	require.NoError(t, err)
	assert.True(t, filed)
	assert.Equal(t, false, e.row(t, "laptop")["unchecked"])
	assert.Len(t, e.row(t, "laptop")["vector"], 3)
	var th bson.M
	require.NoError(t, e.inbox.FindOne(e.ctx, bson.M{"tenantID": e.tenant}).Decode(&th))
	assert.Contains(t, th["content"], `merge_contexts {"from":"laptop","into":"computer"}`)
	_, err = e.r.Check(e.ctx, check)
	require.NoError(t, err)
	assert.EqualValues(t, 1, e.items(t), "a retry files nothing new")
}

func TestMeaning_StaleDescriptionWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.add(t, "computer", "work at a computer", ofModel, bson.E{Key: "vector", Value: bson.A{1.0, 0.0, 0.0}})
	e.add(t, "laptop", "the notebook machine", bson.E{Key: "unchecked", Value: true})
	in := contextreview.Input{TenantID: e.tenant, Name: "laptop", Model: "m"}
	texts, err := e.r.Texts(e.ctx, in)
	require.NoError(t, err)
	_, err = e.contexts.UpdateOne(e.ctx, bson.M{"tenantID": e.tenant, "name": "laptop"}, bson.M{"$set": bson.M{"description": "errands in town"}})
	require.NoError(t, err)
	filed, err := e.r.Check(e.ctx, contextreview.MeaningInput{Input: in, Texts: texts, Vectors: [][]float32{{1, 0.05, 0}}})
	require.NoError(t, err)
	assert.False(t, filed)
	assert.Equal(t, true, e.row(t, "laptop")["unchecked"])
	assert.Nil(t, e.row(t, "laptop")["vector"])
	assert.Zero(t, e.items(t))
}

// redescribed is the collection, where somebody changes the description before the recheck.
type redescribed struct {
	*mongo.Collection
	change func()
}

func (r redescribed) CountDocuments(ctx context.Context, filter any, opts ...options.Lister[options.CountOptions]) (int64, error) {
	r.change()
	return r.Collection.CountDocuments(ctx, filter, opts...)
}

func TestMeaning_RedescribeWhileFilingLeavesNoItem(t *testing.T) {
	e := newEnv(t)
	e.add(t, "computer", "work at a computer", ofModel, bson.E{Key: "vector", Value: bson.A{1.0, 0.0, 0.0}})
	e.add(t, "laptop", "the notebook machine", bson.E{Key: "unchecked", Value: true})
	e.r.Contexts = redescribed{e.contexts, func() {
		require.EqualValues(t, 1, e.items(t), "filed before the recheck")
		_, err := e.contexts.UpdateOne(e.ctx, bson.M{"tenantID": e.tenant, "name": "laptop"}, bson.M{"$set": bson.M{"description": "errands in town"}})
		require.NoError(t, err)
	}}
	in := contextreview.Input{TenantID: e.tenant, Name: "laptop", Model: "m"}
	texts, err := e.r.Texts(e.ctx, in)
	require.NoError(t, err)
	_, err = e.r.Check(e.ctx, contextreview.MeaningInput{Input: in, Texts: texts, Vectors: [][]float32{{1, 0.05, 0}}})
	require.NoError(t, err)
	assert.Zero(t, e.items(t))
	assert.Equal(t, []contextreview.Input{{TenantID: e.tenant, Name: "laptop"}}, e.pending(t), "the new description waits for its review")
}

func TestMeaning_ProposalFailureLeavesThePendingMark(t *testing.T) {
	e := newEnv(t)
	blocked := "blocked_" + e.tenant
	require.NoError(t, e.inbox.Database().CreateCollection(e.ctx, blocked, options.CreateCollection().SetValidator(
		bson.D{{Key: "requiredField", Value: bson.D{{Key: "$exists", Value: true}}}})))
	e.add(t, "computer", "work at a computer", ofModel, bson.E{Key: "vector", Value: bson.A{1.0, 0.0}})
	e.add(t, "laptop", "the notebook machine", bson.E{Key: "unchecked", Value: true})
	in := contextreview.Input{TenantID: e.tenant, Name: "laptop", Model: "m"}
	texts, err := e.r.Texts(e.ctx, in)
	require.NoError(t, err)
	check := contextreview.MeaningInput{Input: in, Texts: texts, Vectors: [][]float32{{1, 0}}}
	failing := *e.r
	failing.Thoughts = e.inbox.Database().Collection(blocked)
	_, err = failing.Check(e.ctx, check)
	require.ErrorContains(t, err, "add similar-context item")
	require.NotEmpty(t, e.row(t, "laptop")["vector"])
	require.Equal(t, []contextreview.Input{{TenantID: e.tenant, Name: "laptop"}}, e.pending(t))
	e.announces()
	filed, err := e.r.Check(e.ctx, check)
	require.NoError(t, err)
	require.True(t, filed)
	require.Empty(t, e.pending(t))
}

// The sweep reads pages in id order.
func TestUncheckedPage_ReadsOnlyPendingInIDOrder(t *testing.T) {
	e := newEnv(t)
	ids := make([]bson.ObjectID, 51)
	for i := range ids {
		ids[i] = bson.NewObjectID()
	}
	for i := len(ids) - 1; i >= 0; i-- { // stored in the other order
		e.add(t, fmt.Sprintf("pending-%02d", i), "a pending context", bson.E{Key: "_id", Value: ids[i]}, bson.E{Key: "unchecked", Value: true})
	}
	e.add(t, "done", "a checked context", bson.E{Key: "_id", Value: bson.NewObjectID()}, bson.E{Key: "unchecked", Value: false})
	e.add(t, "blank", "", bson.E{Key: "_id", Value: bson.NewObjectID()}, bson.E{Key: "unchecked", Value: true})
	first, err := e.r.UncheckedPage(e.ctx, bson.NilObjectID)
	require.NoError(t, err)
	require.Len(t, first, 50)
	next, err := e.r.UncheckedPage(e.ctx, first[len(first)-1].ID)
	require.NoError(t, err)
	require.Len(t, next, 1)
	require.Equal(t, "pending-50", next[0].Name)
}
