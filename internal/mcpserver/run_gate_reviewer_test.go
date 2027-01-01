package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// A run that reviews epic HERO-1 reads its tree, judges HERO-2 and does nothing
// else, whatever scopes its token has.
func TestReviewerGate_ReadsTheEpicAndJudgesItsSubtasksOnly(t *testing.T) {
	t.Parallel()
	ctx := tokenhandlers.WithToken(context.Background(), &model.Token{
		RunID: "r1", RunRole: model.RoleReviewer, TaskKey: "HERO-1", ReviewKeys: []string{"HERO-2"}, Scopes: []string{model.ScopeTasksRead, model.ScopeTasksWrite},
	})
	own, other := map[string]any{fieldTaskKey: "HERO-2"}, map[string]any{fieldTaskKey: "HERO-9"}
	offered := map[string]bool{}
	for _, tool := range toolNames(t) {
		offered[tool] = true
		err := runGate(ctx, tool, own, fakeParents)
		if !reviewerTools[tool] {
			require.Error(t, err, tool)
			assert.Equal(t, 403, errx.HTTPStatus(err), tool)
			continue
		}
		require.NoError(t, err, tool)
		if tool != "guide" {
			require.Error(t, runGate(ctx, tool, other, fakeParents), tool+" on a task outside the epic")
			require.Error(t, runGate(ctx, tool, map[string]any{}, fakeParents), tool+" without a task")
		}
	}
	for tool := range reviewerTools {
		assert.True(t, offered[tool], "%s is on the list, but the server has no such tool", tool)
	}
	for _, tool := range []string{"claim_task", "update_task", "report_progress", "comment_task", "start_run"} {
		assert.NotContains(t, reviewerTools, tool)
	}
	for _, key := range []string{"HERO-1", "HERO-3"} { // readable, but not named for a verdict
		require.NoError(t, runGate(ctx, "get_task", map[string]any{fieldTaskKey: key}, fakeParents))
		require.Error(t, runGate(ctx, toolReviewTask, map[string]any{fieldTaskKey: key}, fakeParents), key)
	}
}

// A run that answers a decision comments on its own task, with that type only,
// and gives no verdict.
func TestReviewerGate_AnAnswerIsADecisionCommentOnItsTask(t *testing.T) {
	t.Parallel()
	ctx := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", RunRole: model.RoleReviewer, TaskKey: "HERO-1", ReviewKeys: []string{"HERO-1"}, Answers: true})
	for _, tool := range toolNames(t) {
		err := runGate(ctx, tool, map[string]any{fieldTaskKey: "HERO-1", "type": "decision"}, fakeParents)
		assert.Equal(t, answererTools[tool], err == nil, tool)
	}
	for _, args := range []map[string]any{
		{fieldTaskKey: "HERO-2", "type": "decision"}, {fieldTaskKey: "HERO-1", "type": "note"}, {fieldTaskKey: "HERO-1", "type": "review"}, {fieldTaskKey: "HERO-1"}, {"type": "decision"},
	} {
		require.Error(t, runGate(ctx, toolCommentTask, args, fakeParents), "%v", args)
	}
}
