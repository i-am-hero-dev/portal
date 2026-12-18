package contextreview_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// TestReviewer_ProposesOnceAndMarks: a merge answer files one inbox item
// with the exact call, marks the context, and a second run asks nothing.
func TestReviewer_ProposesOnceAndMarks(t *testing.T) {
	dockertool.SkipIfUnavailable(t)
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_context_review")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	ctxs, thoughts := ses.Collection("contexts"), ses.Collection("thoughts")
	for _, d := range []bson.D{
		{{Key: "tenantID", Value: "t1"}, {Key: "name", Value: "computer"}, {Key: "description", Value: "work at a computer"}},
		{{Key: "tenantID", Value: "t1"}, {Key: "name", Value: "disk"}, {Key: "description", Value: "freeing disk space"}},
		{{Key: "tenantID", Value: "t2"}, {Key: "name", Value: "phone"}, {Key: "description", Value: "calls"}},
	} {
		_, err = ctxs.InsertOne(ctx, d)
		require.NoError(t, err)
	}
	m := mocks.NewClient(t)
	m.EXPECT().Complete(mock.Anything, mock.MatchedBy(func(r *llmmodel.CompletionRequest) bool {
		return !contains(r.Messages[0].Content, "phone") // other tenants are not shown
	})).Return(&llmmodel.CompletionResponse{Content: `{"merge":true,"into":"computer","reason":"disks are part of the computer"}`}, nil).Once()
	r := &contextreview.Reviewer{Contexts: ctxs, Thoughts: thoughts, LLM: m, Log: zap.NewNop()}
	in := contextreview.Input{TenantID: "t1", Name: "disk"}

	require.NoError(t, r.Review(ctx, in))
	require.NoError(t, r.Review(ctx, in)) // reviewed: no second model call

	var th bson.M
	require.NoError(t, thoughts.FindOne(ctx, bson.D{{Key: "_id", Value: contextreview.ProposalID(in)}}).Decode(&th))
	assert.Equal(t, "t1", th["tenantID"])
	assert.Contains(t, th["content"], `merge_contexts {"from":"disk","into":"computer"}`)
	n, err := thoughts.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

