//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestAddGapQuestion_HoldsOnlyAtTheSequenceItRead(t *testing.T) {
	t.Parallel()
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(t.Context(), "alice")
	store := storage.NewMongoStorage(ses, zap.NewNop())
	epic := &model.Task{TenantID: "alice", Key: "DEMO-1", Title: "Price list", Status: model.StatusTodo}
	require.NoError(t, store.Create(ctx, epic))
	ask := func(prev int, id, gap string) bool {
		q := &model.Question{ID: id, Text: "May a member edit a price?", Gap: gap, AskedAt: utc.Now()}
		ok, err := store.AddGapQuestion(ctx, epic.ID, prev, q)
		require.NoError(t, err)
		return ok
	}

	require.True(t, ask(0, "Q1", "DEMO-1/gap/S1/who"))
	assert.False(t, ask(0, "Q2", "DEMO-1/gap/S2/who"), "another gap at a stale sequence")
	assert.False(t, ask(1, "Q2", "DEMO-1/gap/S1/who"), "the same gap at the new sequence")

	got, err := store.FindByIDWithDeleted(ctx, epic.ID)
	require.NoError(t, err)
	require.Len(t, got.Questions, 1)
	assert.Equal(t, "Q1", got.Questions[0].ID)
	assert.Equal(t, 1, got.QuestionSeq)
}
