package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// tree: HERO-1 has subtask HERO-2, which has HERO-3; HERO-9 is a sibling;
// OTHER-1 is another project.
func fakeParents(_ context.Context, key string) (parent, project string, err error) {
	switch key {
	case "HERO-1", "HERO-9":
		return "", "HERO", nil
	case "HERO-2":
		return "HERO-1", "HERO", nil
	case "HERO-3":
		return "HERO-2", "HERO", nil
	case "OTHER-1":
		return "", "OTHER", nil
	}
	return "", "", errors.New("not found")
}

func TestRunGate(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	run := &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp}
	ctxRun := tokenhandlers.WithToken(context.Background(), run)
	ctxRead := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp,
		RunProjects: []model.RunProject{{Key: "OTHER"}}})
	ctxWrite := tokenhandlers.WithToken(context.Background(), &model.Token{RunID: "r1", TaskKey: "HERO-1", ExpiresAt: &exp,
		RunProjects: []model.RunProject{{Key: "OTHER", Write: true}}})
	ctxPersonal := tokenhandlers.WithToken(context.Background(), &model.Token{Name: "laptop"})
	type in map[string]any
	cases := []struct {
		name string
		ctx  context.Context
		tool string
		in   in
		ok   bool
	}{
		{"own task", ctxRun, "get_task", in{"task_key": "HERO-1"}, true},
		{"run agent cannot post session replies", ctxRun, "reply_to_owner", in{"session_id": "s1", "text": "x"}, false},
		{"run agent cannot post in rooms", ctxRun, "room_post", in{"room": "#HERO", "text": "x"}, false},
		{"run agent cannot read rooms", ctxRun, "room_read", in{"room": "#HERO"}, false},
		{"run agent cannot message sessions", ctxRun, "send_session_message", in{"session_id": "s1", "text": "x"}, false},
		{"wal_read own project", ctxRun, "wal_read", in{"project_key": "HERO"}, true},
		{"wal_read own project, lower case", ctxRun, "wal_read", in{"project_key": "hero"}, true},
		{"wal_append own project", ctxRun, "wal_append", in{"project_key": "HERO", "title": "x"}, true},
		{"hold_commit own project", ctxRun, "hold_commit", in{"project_key": "HERO"}, true},
		{"hold_commit other project even with a write scope", ctxWrite, "hold_commit", in{"project_key": "OTHER"}, false},
		{"clear_mark", ctxWrite, "clear_mark", in{"project_key": "HERO"}, false},
		{"approve_commit", ctxWrite, "approve_commit", in{"project_key": "HERO"}, false},
		{"set_release_checks", ctxWrite, "set_release_checks", in{"project_key": "HERO"}, false},
		{"release_candidate own project", ctxRun, "release_candidate", in{"project_key": "HERO"}, true},
		{"list_open_prs own project", ctxRun, "list_open_prs", in{"project_key": "HERO"}, true},
		{"list_open_prs other project", ctxRun, "list_open_prs", in{"project_key": "OTHER"}, false},
		{"release_status own project", ctxRun, "release_status", in{"project_key": "HERO"}, true},
		{"release_status other project", ctxRun, "release_status", in{"project_key": "OTHER"}, false},
		{"wal_read other project", ctxRun, "wal_read", in{"project_key": "OTHER"}, false},
		{"wal_append other project", ctxRun, "wal_append", in{"project_key": "OTHER", "title": "x"}, false},
		{"wal_append other project even with a write scope", ctxWrite, "wal_append", in{"project_key": "OTHER", "title": "x"}, false},
		{"wal_read other project even with a read scope", ctxRead, "wal_read", in{"project_key": "OTHER"}, false},
		{"wal_read without project", ctxRun, "wal_read", in{}, false},
		{"subtask", ctxRun, "comment_task", in{"task_key": "HERO-2"}, true},
		{"sub-subtask", ctxRun, "claim_task", in{"task_key": "HERO-3"}, true},
		{"sibling task: own project is readable", ctxRun, "get_task", in{"task_key": "HERO-9"}, true},
		{"sibling task: not writable", ctxRun, "comment_task", in{"task_key": "HERO-9"}, false},
		{"sibling task: no claim", ctxRun, "claim_task", in{"task_key": "HERO-9"}, false},
		{"list own project", ctxRun, "list_tasks", in{"project_key": "HERO"}, true},
		{"verdicts of the own project", ctxRun, "list_verdicts", in{"project_key": "HERO"}, true},
		{"verdicts of another project", ctxRun, "list_verdicts", in{"project_key": "OTHER"}, false},
		{"history of a sibling", ctxRun, "review_history", in{"task_key": "HERO-9"}, true},
		{"history in another project", ctxRun, "review_history", in{"task_key": "OTHER-1"}, false},
		{"list without project", ctxRun, "list_tasks", in{}, false},
		{"search other project", ctxRun, "search_tasks", in{"project_key": "OTHER", "query": "x"}, false},
		{"create in own project", ctxRun, "create_task", in{"project_key": "HERO"}, false},
		{"scope read: other task", ctxRead, "get_task", in{"task_key": "OTHER-1"}, true},
		{"scope read: list", ctxRead, "list_tasks", in{"project_key": "other"}, true},
		{"scope read: no comment", ctxRead, "comment_task", in{"task_key": "OTHER-1"}, false},
		{"scope read: no create", ctxRead, "create_task", in{"project_key": "OTHER"}, false},
		{"scope write: comment", ctxWrite, "comment_task", in{"task_key": "OTHER-1"}, true},
		{"scope write: create", ctxWrite, "create_task", in{"project_key": "OTHER"}, true},
		{"scope write: still no claim", ctxWrite, "claim_task", in{"task_key": "OTHER-1"}, false},
		{"subtask of own task", ctxRun, "create_task", in{"project_key": "HERO", "parent_key": "HERO-2"}, true},
		{"subtask of a sibling", ctxRun, "create_task", in{"project_key": "HERO", "parent_key": "HERO-9"}, false},
		{"parent in another project", ctxWrite, "create_task", in{"project_key": "OTHER", "parent_key": "HERO-9"}, false},
		{"parent in the write project", ctxWrite, "create_task", in{"project_key": "OTHER", "parent_key": "OTHER-1"}, true},
		{"depends on a readable task", ctxWrite, "create_task", in{"project_key": "OTHER", "depends_on": []any{"HERO-9"}}, true},
		{"depends on an unreadable task", ctxWrite, "create_task", in{"project_key": "OTHER", "depends_on": []any{"NOPE-1"}}, false},
		{"checks a readable task", ctxWrite, "create_task", in{"project_key": "OTHER", "links": []any{in{"kind": "checks", "url": "HERO-9"}}}, true},
		{"checks an unreadable task", ctxWrite, "create_task", in{"project_key": "OTHER", "links": []any{in{"kind": " Checks", "url": "NOPE-1"}}}, false},
		// The other two ways to write a link are closed to a run altogether, on its own task too.
		{"add_link on its own task", ctxWrite, "add_link", in{"task_key": "HERO-1", "kind": "checks", "url": "HERO-9"}, false},
		{"update_task links on its own task", ctxWrite, "update_task", in{"task_key": "HERO-1", "links": []any{in{"kind": "checks", "url": "HERO-9"}}}, false},
		{"another kind of link is not a task", ctxWrite, "create_task", in{"project_key": "OTHER", "links": []any{in{"kind": "doc", "url": "https://example.com/a"}}}, true},
		{"other project", ctxRun, "get_task", in{"task_key": "OTHER-1"}, false},
		{"unknown task", ctxRun, "get_task", in{"task_key": "NOPE-1"}, false},
		{"no key", ctxRun, "get_task", in{}, false},
		{"own project repos", ctxRun, "list_project_repos", in{"project_key": "HERO"}, true},
		{"other project repos", ctxRun, "list_project_repos", in{"project_key": "OTHER"}, false},
		{"inbox", ctxRun, "list_inbox", in{}, false},
		{"projects", ctxRun, "list_projects", in{}, false},
		{"feedback", ctxRun, "send_feedback", in{}, false},
		{"vaults", ctxRun, "vault_list", in{}, false},
		{"update_task", ctxRun, "update_task", in{"task_key": "HERO-1"}, false},
		{"report working", ctxRun, "report_progress", in{"task_key": "HERO-1", "state": "working"}, true},
		{"report for review", ctxRun, "report_progress", in{"task_key": "HERO-1", "state": "ready_for_review"}, false},
		{"review its own work", ctxRun, "review_task", in{"task_key": "HERO-1"}, false},
		{"guide", ctxRun, "guide", in{}, true},
		{"personal token: anything", ctxPersonal, "list_inbox", in{}, true},
		{"session: anything", context.Background(), "update_task", in{"task_key": "OTHER-1"}, true},
	}
	for _, c := range cases {
		err := runGate(c.ctx, c.tool, c.in, fakeParents)
		if c.ok {
			require.NoError(t, err, c.name)
		} else {
			require.Error(t, err, c.name)
			require.Equal(t, 403, errx.HTTPStatus(err), c.name)
		}
	}
}

// attachment_download_url names an attachment, not a task: the gate lets
// it through and the tool checks the attachment's task (HERO-165 review).
func TestRunAttachmentAllowed(t *testing.T) {
	exp := time.Now().Add(time.Hour)
	run := &model.Token{RunID: "r1", TaskKey: "HERO-1", ProjectID: "p1", ExpiresAt: &exp}
	ctx := tokenhandlers.WithToken(context.Background(), run)
	require.NoError(t, runGate(ctx, "attachment_download_url", map[string]any{"attachment_id": "a1"}, fakeParents), "the gate itself lets it through")
	require.NoError(t, runGate(ctx, "delete_attachment", map[string]any{"attachment_id": "a1"}, fakeParents), "delete checks the attachment itself (HERO-310)")
	require.NoError(t, runAttachmentAllowed(ctx, run, "HERO-1", "p1", fakeParents))
	require.NoError(t, runAttachmentAllowed(ctx, run, "HERO-3", "p1", fakeParents), "a subtask's file")
	require.Error(t, runAttachmentAllowed(ctx, run, "HERO-9", "p1", fakeParents), "a sibling task's file")
	require.Error(t, runAttachmentAllowed(ctx, run, "OTHER-1", "p2", fakeParents))
	require.NoError(t, runAttachmentAllowed(ctx, run, "", "p1", fakeParents), "a file of its project")
	require.Error(t, runAttachmentAllowed(ctx, run, "", "p2", fakeParents), "a file of another project")
}

func TestCheckRunProject_CaseInsensitive(t *testing.T) {
	tok := &model.Token{TaskKey: "HERO-1"}
	ctx := context.Background()
	require.NoError(t, checkRunProject(ctx, tok, "HERO", false, fakeParents))
	require.NoError(t, checkRunProject(ctx, tok, "hero", false, fakeParents), "the project key is matched like the index does: case-insensitively")
	require.Error(t, checkRunProject(ctx, tok, "OTHER", false, fakeParents))
}
