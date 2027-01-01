package contextreview_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
)

func TestMeaning_ProposalFailureAfterVectorWriteRemainsPending(t *testing.T) {
	g, ctx := newRig(t), context.Background()
	// The vector is written, the item is not: no write clears "unchecked".
	g.readsForCheck(t)
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Return(nil, errors.New("validation failed")).Once()
	_, err := g.r.Check(ctx, laptopCheck())
	require.ErrorContains(t, err, "add similar-context item")

	g.readsForCheck(t)
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Return(&mongo.InsertOneResult{}, nil).Once()
	g.contexts.EXPECT().CountDocuments(mock.Anything, mock.Anything).Return(1, nil).Once()
	g.finishes("t1", "laptop", "the notebook machine")
	filed, err := g.r.Check(ctx, laptopCheck())
	require.NoError(t, err)
	require.True(t, filed)
}

func TestReview_FallbackClearsOnlyCompletedDescription(t *testing.T) {
	g, ctx := newRig(t), context.Background()
	const description, replacement = "clearing space from local disks", "rewritten purpose for the context"
	phone := described("t1", "phone", "making phone calls")
	in := contextreview.Input{TenantID: "t1", Name: "disk", Model: "m", CheckedDescription: description}
	m := mocks.NewClient(t)
	g.r.LLM = m

	g.lists(t, "t1", described("t1", "disk", description), phone)
	m.EXPECT().Complete(mock.Anything, mock.Anything).Return(nil, errors.New("unavailable")).Once()
	set := g.marks("t1", "disk", description)
	require.NoError(t, g.r.Review(ctx, in))
	assert.Equal(t, false, set["unchecked"], "the completed meaning check leaves the sweep")
	assert.NotZero(t, set["reviewedAt"])

	g.lists(t, "t1", append(described("t1", "disk", description), reviewed()), phone)
	g.finishes("t1", "disk", description)
	require.NoError(t, g.r.Review(ctx, in), "an LLM failure does not cause another call after meaning succeeded")

	// An older completion does not touch the new description: no write at all.
	g.lists(t, "t1", described("t1", "disk", replacement), phone)
	require.NoError(t, g.r.Review(ctx, in))

	in.CheckedDescription = replacement
	g.lists(t, "t1", described("t1", "disk", replacement), phone)
	m.EXPECT().Complete(mock.Anything, mock.Anything).Return(&llmmodel.CompletionResponse{Content: `{"merge":false}`}, nil).Once()
	set = g.marks("t1", "disk", replacement)
	require.NoError(t, g.r.Review(ctx, in))
	assert.Equal(t, false, set["unchecked"])
	assert.NotZero(t, set["reviewedAt"])
}

func TestUncheckedPage_AdvancesPastPendingFirstBatch(t *testing.T) {
	g, ctx := newRig(t), context.Background()
	docs := make([]any, 0, 51)
	for i := range 51 {
		docs = append(docs, bson.M{"_id": bson.NewObjectID(), "tenantID": "t", "name": fmt.Sprintf("pending-%02d", i)})
	}
	last, ok := docs[49].(bson.M)["_id"].(bson.ObjectID)
	require.True(t, ok)
	g.sweeps(t, bson.NilObjectID, docs[:50]...)
	first, err := g.r.UncheckedPage(ctx, bson.NilObjectID)
	require.NoError(t, err)
	require.Len(t, first, 50)
	g.sweeps(t, last, docs[50:]...)
	next, err := g.r.UncheckedPage(ctx, first[len(first)-1].ID)
	require.NoError(t, err)
	require.Len(t, next, 1)
	require.Equal(t, "pending-50", next[0].Name)
}

// The activity of the sweeps from before pagination: it reads the first page and gives
// each row whole, its tenant too.
func TestUnchecked_GivesTheInputOfEachPendingRow(t *testing.T) {
	g, ctx := newRig(t), context.Background()
	g.sweeps(t, bson.NilObjectID, pendingRow("t1", "garden"), pendingRow("t2", "phone"))
	list, err := g.r.Unchecked(ctx)
	require.NoError(t, err)
	assert.Equal(t, []contextreview.Input{{TenantID: "t1", Name: "garden"}, {TenantID: "t2", Name: "phone"}}, list)

	g.sweeps(t, bson.NilObjectID)
	list, err = g.r.Unchecked(ctx)
	require.NoError(t, err)
	assert.Empty(t, list)

	g.contexts.EXPECT().Find(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("down")).Once()
	_, err = g.r.Unchecked(ctx)
	require.ErrorContains(t, err, "list unchecked contexts")
}
