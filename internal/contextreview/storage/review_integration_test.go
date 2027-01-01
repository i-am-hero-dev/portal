//go:build integration

package storage_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
)

// Another tenant's context is not shown to the model, and the proposal is stored once.
func TestReview_ProposalIsStoredOnce(t *testing.T) {
	e, other := newEnv(t), newEnv(t)
	e.add(t, "computer", "work at a computer")
	e.add(t, "disk", "freeing disk space")
	other.add(t, "phone", "calls")
	m := mocks.NewClient(t)
	m.EXPECT().Complete(mock.Anything, mock.MatchedBy(func(r *llmmodel.CompletionRequest) bool {
		return !strings.Contains(r.Messages[0].Content, "phone")
	})).Return(&llmmodel.CompletionResponse{Content: `{"merge":true,"into":"computer","reason":"disks are part of the computer"}`}, nil).Twice()
	e.r.LLM = m
	e.announces()
	in := contextreview.Input{TenantID: e.tenant, Name: "disk"}
	require.NoError(t, e.r.Review(e.ctx, in))
	require.NoError(t, e.r.Review(e.ctx, in)) // reviewed: no second model call
	assert.EqualValues(t, 1, e.items(t))
	var th bson.M
	require.NoError(t, e.inbox.FindOne(e.ctx, bson.M{"_id": contextreview.ProposalID(in)}).Decode(&th))
	assert.Equal(t, e.tenant, th["tenantID"])
	assert.Contains(t, th["content"], `merge_contexts {"from":"disk","into":"computer"}`)
	assert.Equal(t, "computer", e.row(t, "disk")["reviewMerge"])

	// A retry after a lost mark: the same id is a duplicate, no second item and no announcement.
	_, err := e.contexts.UpdateOne(e.ctx, bson.M{"tenantID": e.tenant, "name": "disk"}, bson.M{"$unset": bson.M{"reviewedAt": ""}})
	require.NoError(t, err)
	require.NoError(t, e.r.Review(e.ctx, in))
	assert.EqualValues(t, 1, e.items(t))
}

func TestReview_FallbackClearsOnlyCompletedDescription(t *testing.T) {
	e := newEnv(t)
	const description, replacement = "clearing space from local disks", "rewritten purpose for the context"
	e.add(t, "disk", description, bson.E{Key: "unchecked", Value: true})
	e.add(t, "phone", "making phone calls")
	in := contextreview.Input{TenantID: e.tenant, Name: "disk", Model: "m"}
	texts, err := e.r.Texts(e.ctx, in)
	require.NoError(t, err)
	filed, err := e.r.Check(e.ctx, contextreview.MeaningInput{Input: in, Texts: texts, Vectors: [][]float32{{1, 0}, {0, 1}}})
	require.NoError(t, err)
	require.False(t, filed)
	in.CheckedDescription = description
	m := mocks.NewClient(t)
	e.r.LLM = m
	m.EXPECT().Complete(mock.Anything, mock.Anything).Return(nil, errors.New("unavailable")).Once()
	require.NoError(t, e.r.Review(e.ctx, in))
	require.NoError(t, e.r.Review(e.ctx, in), "an LLM failure does not cause another call after meaning succeeded")
	require.Empty(t, e.pending(t), "the completed meaning check is no longer picked up by the sweep")

	_, err = e.contexts.UpdateOne(e.ctx, bson.M{"tenantID": e.tenant, "name": in.Name}, bson.M{
		"$set": bson.M{"description": replacement, "unchecked": true}, "$unset": bson.M{"reviewedAt": ""},
	})
	require.NoError(t, err)
	require.NoError(t, e.r.Review(e.ctx, in))
	require.Equal(t, []contextreview.Input{{TenantID: e.tenant, Name: "disk"}}, e.pending(t), "an older completion cannot clear the new description")

	in.CheckedDescription = replacement
	m.EXPECT().Complete(mock.Anything, mock.Anything).Return(&llmmodel.CompletionResponse{Content: `{"merge":false}`}, nil).Once()
	require.NoError(t, e.r.Review(e.ctx, in))
	require.Empty(t, e.pending(t))
}
