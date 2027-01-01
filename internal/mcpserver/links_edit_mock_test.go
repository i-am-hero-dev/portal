package mcpserver_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// A check task points at a finished one: that one stays done and get_task lists
// the check. What the service refuses to link is said.
func TestMCP_ChecksLink(t *testing.T) {
	r := newRig(t)
	r.noComments()
	queries, editor := taskmocks.NewLinkQueries(t), taskmocks.NewLinkEditor(t)
	r.cfg.LinkQueries, r.cfg.LinkEditor = queries, editor
	due := timeAt("2099-12-20T00:00:00Z")
	sent := "http://hub.test/t/WORK-1"
	made := r.creates("WORK-2", func(in *task.CreateInput) bool {
		return in.DueAt == "2099-12-20" && len(in.Links) == 1 && in.Links[0].Kind == "checks" && in.Links[0].URL == sent
	})
	made.DueAt, made.Links = &due, []taskmodel.Link{{Kind: "checks", URL: "WORK-1"}}
	r.has(made)
	r.work.Status = taskmodel.StatusDone
	queries.EXPECT().ChecksOf(mock.Anything, r.work.ID).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Task, error) {
		return tasksOf(made), nil
	}).Once()
	editor.EXPECT().AddLink(mock.Anything, r.work.ID.Hex(), taskmodel.Link{Kind: "checks", URL: "DEMO-1"}).Return(nil, errx.Validation("task DEMO-1 was not found")).Once()
	r.serve()

	text := r.must("create_task", map[string]any{"project_key": "WORK", "title": "check it later", "due_at": "2099-12-20", "links": []map[string]any{{"kind": "checks", "url": sent}}})
	assert.Contains(t, text, `"url":"WORK-1"`)
	got := r.must("get_task", map[string]any{"task_key": "WORK-1"})
	assert.Contains(t, got, `"checks":[{"key":"WORK-2","title":"check it later","status":"todo","due_at":"2099-12-20T00:00:00Z"}]`)
	assert.Contains(t, got, `"status":"done"`)
	assert.Contains(t, r.refused("add_link", map[string]any{"task_key": "WORK-1", "kind": "checks", "url": "DEMO-1"}), "was not found")
}

// A file link named by its parts gets the address of that commit; get_task says
// what became of the background read, and the list can be sent back as it came.
func TestMCP_FileLink(t *testing.T) {
	r := newRig(t)
	r.noComments()
	editor, files := taskmocks.NewLinkEditor(t), mcpmocks.NewRepoFiles(t)
	r.cfg.LinkEditor, r.cfg.RepoFiles = editor, files
	const sha = "0123456789abcdef0123456789abcdef01234567"
	at := "https://github.com/acme/app/blob/" + sha + "/docs/x/gantt.svg"
	branch := "https://github.com/acme/app/blob/main/docs/x/gantt.svg"
	for _, kind := range []string{"file", ""} {
		editor.EXPECT().AddLink(mock.Anything, r.work.ID.Hex(), taskmodel.Link{Kind: kind, URL: branch}).Return(nil, taskmodel.ErrFileNeedsSHA).Once()
	}
	stored := taskmodel.Link{Kind: "file", URL: at}
	editor.EXPECT().AddLink(mock.Anything, r.work.ID.Hex(), stored).RunAndReturn(func(context.Context, string, taskmodel.Link) (*taskmodel.Task, error) {
		r.work.Links = []taskmodel.Link{stored}
		return r.work, nil
	}).Once()
	ref, ok := stored.RepoFile()
	require.True(t, ok)
	read := func(f *repofile.File) {
		files.EXPECT().OfTask(mock.Anything, mock.Anything).Return(map[string]*repofile.File{ref.Key(): f}, nil).Once()
	}
	ready := &repofile.File{SHA: sha, ContentType: "image/svg+xml"}
	r.updates(r.work, func(in *task.UpdateInput) bool {
		return in.Links != nil && len(*in.Links) == 1 && (*in.Links)[0].URL == at
	}, nil)
	r.serve()
	for _, kind := range []string{"file", ""} {
		assert.Contains(t, r.refused("add_link", map[string]any{"task_key": "WORK-1", "kind": kind, "url": branch}), "a commit SHA is needed")
	}
	links := func(tool string, args map[string]any) []mcpserver.LinkIO {
		var out mcpserver.TaskOut
		require.NoError(t, json.Unmarshal([]byte(r.must(tool, args)), &out))
		return out.Task.Links
	}
	get := map[string]any{"task_key": "WORK-1"}

	files.EXPECT().OfTask(mock.Anything, mock.Anything).Return(nil, nil).Once()
	want := mcpserver.LinkIO{Kind: "file", URL: at, Repo: "acme/app", SHA: sha, Path: "docs/x/gantt.svg", State: "reading"}
	assert.Equal(t, []mcpserver.LinkIO{want}, links("add_link", map[string]any{"task_key": "WORK-1", "kind": "file", "repo": "acme/app", "sha": sha, "path": "docs/x/gantt.svg"}))

	read(&repofile.File{Problem: "no such file"})
	want.State, want.Problem = "failed", "no such file"
	assert.Equal(t, []mcpserver.LinkIO{want}, links("get_task", get))

	read(ready)
	files.EXPECT().DownloadURL(ready).Return("http://hub.test/downloads/repo-file/tok", nil)
	got := links("get_task", get)
	require.Len(t, got, 1)
	assert.Equal(t, "ready", got[0].State)
	assert.Equal(t, "http://hub.test/downloads/repo-file/tok", got[0].DownloadURL)

	read(ready)
	assert.Len(t, links("update_task", map[string]any{"task_key": "WORK-1", "links": got}), 1)
}
