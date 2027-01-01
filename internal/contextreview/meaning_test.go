package contextreview_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/contextreview"
	thoughtmodel "iamhero.dev/internal/thought/model"
)

// TestMeaning_StoresVectorsAndFilesSimilar: Texts lists the new context and
// the others without a vector of the model; Check stores the vectors,
// clears "unchecked" and files one inbox item with the merge call when the
// new context points the same way as another; a different one files none.
func TestMeaning_StoresVectorsAndFilesSimilar(t *testing.T) {
	g, ctx := newRig(t), context.Background()
	in := contextreview.Input{TenantID: "t1", Name: "laptop", Model: "m"}
	phone := vectored("t1", "phone", "calls", 0, 1, 0)
	g.lists(t, "t1", described("t1", "computer", "work at a computer"), phone, described("t1", "laptop", "the notebook machine"))
	texts, err := g.r.Texts(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, []string{"laptop", "computer"}, texts.Names, "itself first, then those without a vector of the model")

	stored := []any{vectored("t1", "computer", "work at a computer", 1, 0, 0), phone, vectored("t1", "laptop", "the notebook machine", 1, 0.05, 0)}
	check := contextreview.MeaningInput{Input: in, Texts: texts, Vectors: [][]float32{{1, 0.05, 0}, {1, 0, 0}}}
	expectCheck := func() {
		g.stores("t1", "laptop", "the notebook machine", check.Vectors[0], 1)
		g.stores("t1", "computer", "work at a computer", check.Vectors[1], 1)
		g.lists(t, "t1", stored...)
		g.finishes("t1", "laptop", "the notebook machine")
	}
	expectCheck()
	var content string
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Run(func(_ context.Context, doc any, _ ...optsInsert) {
		th, ok := doc.(*thoughtmodel.Thought)
		require.True(t, ok)
		content = th.Content
	}).Return(&mongo.InsertOneResult{}, nil).Once()
	g.contexts.EXPECT().CountDocuments(mock.Anything, described("t1", "laptop", "the notebook machine")).Return(1, nil).Once()
	filed, err := g.r.Check(ctx, check)
	require.NoError(t, err)
	assert.True(t, filed)
	assert.Contains(t, content, `merge_contexts {"from":"laptop","into":"computer"}`)
	assert.Equal(t, []string{"thought.created/t1"}, g.pub.types())

	// A retry files nothing new; a context pointing elsewhere files nothing.
	expectCheck()
	g.inbox.EXPECT().InsertOne(mock.Anything, mock.Anything).Return(nil, duplicate()).Once()
	_, err = g.r.Check(ctx, check)
	require.NoError(t, err)
	g.stores("t1", "phone", "calls", []float32{0, 1, 0}, 1)
	g.lists(t, "t1", stored...)
	filed, err = g.r.Check(ctx, contextreview.MeaningInput{Input: contextreview.Input{TenantID: "t1", Name: "phone", Model: "m"},
		Texts: contextreview.MeaningTexts{Names: []string{"phone"}, Texts: []string{"phone: calls"}, Descs: []string{"calls"}}, Vectors: [][]float32{{0, 1, 0}}})
	require.NoError(t, err)
	assert.False(t, filed)
	assert.Equal(t, []string{"thought.created/t1"}, g.pub.types(), "one item in all")
}

// A check of an older description: the context was redescribed while the
// embedding ran, so no vector is stored, the mark stays and nothing is filed.
func TestMeaning_StaleDescriptionStoresNothing(t *testing.T) {
	g := newRig(t)
	g.stores("t1", "laptop", "the notebook machine", []float32{1, 0.05, 0}, 0)
	filed, err := g.r.Check(context.Background(), laptopCheck())
	require.NoError(t, err)
	assert.False(t, filed)
	assert.Empty(t, g.pub.types())
}

func laptopCheck() contextreview.MeaningInput {
	return contextreview.MeaningInput{
		Input:   contextreview.Input{TenantID: "t1", Name: "laptop", Model: "m"},
		Texts:   contextreview.MeaningTexts{Names: []string{"laptop"}, Texts: []string{"laptop: the notebook machine"}, Descs: []string{"the notebook machine"}},
		Vectors: [][]float32{{1, 0.05, 0}},
	}
}
