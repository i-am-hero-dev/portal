//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/assistant"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestStore_AConversationBelongsToItsTenantAndTask(t *testing.T) {
	s := assistant.NewStore(dockermongo.OwnDatabase(t))
	ctx, other := tenant.Set(t.Context(), "acme"), tenant.Set(t.Context(), "globex")
	task := bson.NewObjectID()
	texts := func(ctx context.Context, id bson.ObjectID) []string {
		t.Helper()
		kept, err := s.List(ctx, id)
		require.NoError(t, err)
		out := []string{}
		for _, m := range kept {
			out = append(out, m.Text)
		}
		return out
	}
	require.Empty(t, texts(ctx, task))
	require.Empty(t, s.Session(ctx, task))

	require.NoError(t, s.Add(ctx, &assistant.Message{TaskID: task, Role: assistant.RoleUser, Text: "hi"}))
	require.NoError(t, s.Add(other, &assistant.Message{TaskID: task, Role: assistant.RoleUser, Text: "not yours"}))
	require.NoError(t, s.Add(ctx, &assistant.Message{TaskID: bson.NewObjectID(), Role: assistant.RoleUser, Text: "another task"}))
	require.Equal(t, []string{"hi"}, texts(ctx, task))

	require.NoError(t, s.SetSession(ctx, task, "first"))
	require.NoError(t, s.SetSession(ctx, task, "second"))
	require.Equal(t, "second", s.Session(ctx, task))
	require.Empty(t, s.Session(other, task))
	require.Empty(t, s.Session(ctx, bson.NewObjectID()))
}

func TestStoredSkill_NothingStoredIsNotLoaded(t *testing.T) {
	_, err := assistant.NewStoredSkill(dockermongo.OwnDatabase(t), "prd").SkillText(t.Context())
	require.ErrorIs(t, err, assistant.ErrSkillNotLoaded)
}
