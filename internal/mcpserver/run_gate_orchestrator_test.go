package mcpserver

import (
	"context"
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func orchestratorCtx() context.Context {
	return tokenhandlers.WithToken(context.Background(), &model.Token{
		RunID: "r1", RunRole: model.RoleOrchestrator, ProjectKey: "HERO",
		Scopes: []string{model.ScopeTasksWrite, model.ScopeReleasesWrite},
	})
}

// Every allowed tool works in the run's project and in no other; every other
// tool the server offers is refused.
func TestOrchestratorGate_OneProjectAndItsToolsOnly(t *testing.T) {
	t.Parallel()
	ctx := orchestratorCtx()
	offered := map[string]bool{}
	for _, tool := range toolNames(t) {
		offered[tool] = true
		field, allowed := orchestratorTools[tool]
		own, other := map[string]any{}, map[string]any{}
		switch field {
		case fieldTaskKey:
			own[field], other[field] = "HERO-9", "OTHER-1"
		case fieldProjectKey:
			own[field], other[field] = "hero", "OTHER"
		}
		if tool == "update_task" {
			own["status"], other["status"] = taskmodel.StatusDone, taskmodel.StatusDone
		}
		err := runGate(ctx, tool, own, fakeParents)
		if !allowed {
			require.Error(t, err, tool)
			assert.Equal(t, 403, errx.HTTPStatus(err), tool)
			continue
		}
		require.NoError(t, err, tool)
		if field != "" {
			require.Error(t, runGate(ctx, tool, other, fakeParents), tool)
			require.Error(t, runGate(ctx, tool, map[string]any{}, fakeParents), tool+" without "+field)
		}
	}
	for tool := range maps.Keys(orchestratorTools) {
		assert.True(t, offered[tool], "%s is on the list, but the server has no such tool", tool)
	}
	for _, tool := range []string{"claim_task", "review_task", "report_progress", "update_project", "set_release_checks", "retry_session", "run_prod_checks"} {
		assert.NotContains(t, orchestratorTools, tool)
	}
}

func TestOrchestratorGate_Inputs(t *testing.T) {
	type in map[string]any
	done, review, title := taskmodel.StatusDone, taskmodel.StatusReview, "x"
	noParent := ""
	for _, c := range []struct {
		name string
		tool string
		in   any
		ok   bool
	}{
		{"close", "update_task", UpdateTaskIn{TaskKey: "HERO-1", Status: &done}, true},
		{"another status", "update_task", UpdateTaskIn{TaskKey: "HERO-1", Status: &review}, false},
		{"no status", "update_task", UpdateTaskIn{TaskKey: "HERO-1"}, false},
		{"close and rename", "update_task", UpdateTaskIn{TaskKey: "HERO-1", Status: &done, Title: &title}, false},
		{"close and detach", "update_task", UpdateTaskIn{TaskKey: "HERO-1", Status: &done, ParentKey: &noParent}, false},
		{"close and drop the scenarios", "update_task", UpdateTaskIn{TaskKey: "HERO-1", Status: &done, Scenarios: &[]ScenarioIn{}}, false},
		{"close and flag past the hand-over check", "update_task", UpdateTaskIn{TaskKey: "HERO-1", Status: &done, HandOverAnyway: true}, false},
		{"a question", "ask_owner", AskOwnerIn{TaskKey: "HERO-1", Questions: []QuestionIn{{Text: "x"}}}, true},
		{"an answer for the owner", "ask_owner", AskOwnerIn{TaskKey: "HERO-1", Questions: []QuestionIn{{Text: "x"}, {Text: "x", Answer: "yes"}}}, false},
		{"an answer with an empty list of positions", "ask_owner", AskOwnerIn{TaskKey: "HERO-1", Questions: []QuestionIn{{Text: "x", Answer: "yes", Positions: []PositionIn{}}}}, false},
		{"what two models agreed on", "ask_owner", AskOwnerIn{TaskKey: "HERO-1", Questions: []QuestionIn{{Text: "x", Answer: "yes", Positions: []PositionIn{{CommentID: "a", Model: "Claude"}, {CommentID: "b", Model: "Codex"}}}}}, true},
		{"a task", "create_task", CreateTaskIn{ProjectKey: "HERO", ParentKey: "HERO-1", DependsOn: []string{"HERO-9"}}, true},
		{"a parent elsewhere", "create_task", CreateTaskIn{ProjectKey: "HERO", ParentKey: "OTHER-1"}, false},
		{"a dependency elsewhere", "create_task", CreateTaskIn{ProjectKey: "HERO", DependsOn: []string{"HERO-9", "OTHER-1"}}, false},
		{"a check elsewhere", "create_task", CreateTaskIn{ProjectKey: "HERO", Links: []LinkIO{{Kind: "checks", URL: "OTHER-1"}}}, false},
		{"a task in the owner's name", "create_task", CreateTaskIn{ProjectKey: "HERO", OwnerAsked: "do it"}, false},
		{"a message without a task", "send_session_message", in{"session_id": "s1", "text": "x"}, false},
		{"a message about the project", "send_session_message", SendSessionMessageIn{ProjectKey: "HERO", SessionID: "s1", Text: "x"}, true},
		{"a message about another project", "send_session_message", SendSessionMessageIn{ProjectKey: "OTHER", SessionID: "s1", Text: "x"}, false},
		{"a message about a task elsewhere", "send_session_message", SendSessionMessageIn{ProjectKey: "HERO", TaskKey: "OTHER-1", SessionID: "s1", Text: "x"}, false},
		{"a search with a project", "send_session_message", SendSessionMessageIn{ProjectKey: "HERO", To: &SessionFilter{Query: "a"}, Text: "x"}, false},
		{"a comment with a project for a task", "comment_task", in{"project_key": "HERO", "body": "x"}, false},
		{"a search for a session", "send_session_message", SendSessionMessageIn{TaskKey: "HERO-1", To: &SessionFilter{Query: "a"}, Text: "x"}, false},
		{"an answer to a session", "ask_owner", AskOwnerIn{TaskKey: "HERO-1", SessionID: "s1", Questions: []QuestionIn{{Text: "x"}}}, false},
		{"a run", "start_run", StartRunIn{TaskKey: "HERO-1"}, true},
		{"a run on a chosen machine", "start_run", StartRunIn{TaskKey: "HERO-1", Machine: "studio"}, false},
		{"a run in a chosen mode", "start_run", StartRunIn{TaskKey: "HERO-1", Mode: "hands-on"}, false},
		{"a run of a chosen pipeline", "start_run", StartRunIn{TaskKey: "HERO-1", Pipeline: "auto@v1"}, false},
		{"a log entry", "wal_append", WALAppendIn{ProjectKey: "HERO", TaskKeys: []string{"HERO-1", "HERO-9"}}, true},
		{"a log entry about a task elsewhere", "wal_append", WALAppendIn{ProjectKey: "HERO", TaskKeys: []string{"HERO-1", "OTHER-1"}}, false},
		{"an unknown task", "get_task", in{"task_key": "NOPE-1"}, false},
	} {
		err := runGate(orchestratorCtx(), c.tool, c.in, fakeParents)
		if c.ok {
			assert.NoError(t, err, c.name)
			continue
		}
		require.Error(t, err, c.name)
		assert.Equal(t, 403, errx.HTTPStatus(err), c.name)
	}
}

// The refusal says what to add, so that the next call is right.
func TestOrchestratorGate_NamesTheMissingField(t *testing.T) {
	err := runGate(orchestratorCtx(), "send_session_message", SendSessionMessageIn{SessionID: "s1", Text: "x"}, fakeParents)
	require.Error(t, err)
	assert.Equal(t, 403, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "without task_key: pass task_key of a task of project HERO, or, for a message about no task, project_key HERO")

	err = runGate(orchestratorCtx(), "comment_task", map[string]any{"body": "x"}, fakeParents)
	require.ErrorContains(t, err, "call comment_task without task_key: pass task_key of a task of project HERO")
	assert.NotContains(t, err.Error(), "project_key", "it would not help here")
}

// A role this server does not know, and a run without a project, may do nothing.
func TestOrchestratorGate_FailsClosed(t *testing.T) {
	for _, tok := range []*model.Token{
		{RunID: "r1", RunRole: "reviewer", ProjectKey: "HERO"},
		{RunID: "r1", RunRole: model.RoleOrchestrator},
	} {
		ctx := tokenhandlers.WithToken(context.Background(), tok)
		require.Error(t, runGate(ctx, "get_task", map[string]any{"task_key": "HERO-1"}, fakeParents))
		require.Error(t, runGate(ctx, "list_tasks", map[string]any{"project_key": ""}, fakeParents))
	}
	require.Error(t, runGate(orchestratorCtx(), "get_task", map[string]any{"task_key": "HERO-1"}, nil))
}

func TestReleaseMarks_OrchestratorMay(t *testing.T) {
	ctx := orchestratorCtx()
	require.NoError(t, requireMarkRight(ctx, "approve a commit"))
	require.Error(t, requireReleaseToken(ctx, "set the release checks"), "the checks stay the owner's")
	noScope := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", RunRole: model.RoleOrchestrator, ProjectKey: "HERO", Scopes: []string{model.ScopeTasksWrite}})
	require.Error(t, requireMarkRight(noScope, "approve a commit"))
}
