package contextreview_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// TestReviewer_ProposesOnceAndMarks: a merge answer files one inbox item
// with the exact call, marks the context, and a second run asks nothing.
func TestReviewer_ProposesOnceAndMarks(t *testing.T) {
	g, ctx := newRig(t), context.Background()
	in := contextreview.Input{TenantID: "t1", Name: "disk"}
	computer := described("t1", "computer", "work at a computer")
	disk := described("t1", "disk", "freeing disk space")
	m := mocks.NewClient(t)
	m.EXPECT().Complete(mock.Anything, mock.MatchedBy(func(r *llmmodel.CompletionRequest) bool {
		return strings.Contains(r.Messages[0].Content, "computer")
	})).Return(&llmmodel.CompletionResponse{Content: `{"merge":true,"into":"computer","reason":"disks are part of the computer"}`}, nil).Once()
	g.r.LLM = m

	g.lists(t, "t1", computer, disk)
	var filed *thoughtmodel.Thought
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Run(func(_ context.Context, doc any, _ ...optsInsert) {
		filed, _ = doc.(*thoughtmodel.Thought)
	}).Return(&mongo.InsertOneResult{}, nil).Once()
	set := g.marks("t1", "disk", "freeing disk space")
	require.NoError(t, g.r.Review(ctx, in))

	g.lists(t, "t1", computer, append(disk, reviewed()))
	g.finishes("t1", "disk", "freeing disk space")
	require.NoError(t, g.r.Review(ctx, in)) // reviewed: no second model call

	require.NotNil(t, filed)
	assert.Equal(t, contextreview.ProposalID(in), filed.ID)
	assert.Equal(t, "t1", filed.TenantID)
	assert.Contains(t, filed.Content, `merge_contexts {"from":"disk","into":"computer"}`)
	assert.Equal(t, "computer", set["reviewMerge"])
	assert.NotZero(t, set["reviewedAt"])
	assert.Equal(t, false, set["unchecked"])
	assert.Equal(t, []string{"thought.created/t1"}, g.pub.types(), "the inbox item is announced once, so the inbox count follows")
}
