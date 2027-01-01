package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func TestTaskService_Update_Links_SetKeepAndClear(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)

	links := []model.Link{{Kind: "transcript", Title: "Standup", URL: "obsidian://open?vault=v&file=m"}}
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Links: &links})
	require.NoError(t, err)
	require.Len(t, got.Links, 1)
	assert.Equal(t, "transcript", got.Links[0].Kind)
	f.tasks[tk.ID] = got

	title := "renamed"
	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Title: &title})
	require.NoError(t, err)
	assert.Len(t, got.Links, 1, "nil Links leaves the list unchanged")
	f.tasks[tk.ID] = got

	empty := []model.Link{}
	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Links: &empty})
	require.NoError(t, err)
	assert.Empty(t, got.Links, "empty list clears")
}

func TestTaskService_Update_Links_RejectsUnsafeURL(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)

	for _, u := range []string{"javascript:alert(1)", "JAVASCRIPT:alert(1)", "  javascript:alert(1)", "data:text/html,x", "file:///etc/passwd", "/rel"} {
		links := []model.Link{{URL: u}}
		_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Links: &links})
		requireValidation(t, err)
	}
	assert.Nil(t, f.saved, "nothing is stored when validation fails")
}

func TestApplyCreateLinks(t *testing.T) {
	tk := &model.Task{}
	require.NoError(t, (&TaskService{}).applyCreateLinks(testCtx(), tk, &task.CreateInput{Links: []model.Link{{URL: "https://github.com/a/b/pull/1", Kind: "pr"}}}))
	require.Len(t, tk.Links, 1)
	require.Error(t, (&TaskService{}).applyCreateLinks(testCtx(), tk, &task.CreateInput{Links: []model.Link{{URL: "javascript:1"}}}))
}

// Link edits are logged for the Activity tab: the service computes the
// entries (who, added/removed) and hands them to storage in the same update.
func TestTaskService_Update_Links_LogsChanges(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)

	links := []model.Link{{Title: "Standup", URL: "https://a.example/x"}}
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Links: &links})
	require.NoError(t, err)
	require.Len(t, f.saved.PendingLinkLog, 1)
	assert.Equal(t, "Standup", f.saved.PendingLinkLog[0].Label)
	assert.False(t, f.saved.PendingLinkLog[0].Removed)
	assert.Equal(t, "you", f.saved.PendingLinkLog[0].By)
	f.tasks[tk.ID] = got

	title := "renamed"
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Title: &title})
	require.NoError(t, err)
	assert.Empty(t, f.saved.PendingLinkLog, "an edit that leaves links alone logs nothing")

	empty := []model.Link{}
	_, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Links: &empty})
	require.NoError(t, err)
	require.Len(t, f.saved.PendingLinkLog, 1)
	assert.True(t, f.saved.PendingLinkLog[0].Removed)
}

func TestApplyCreateLinks_LogsAdditions(t *testing.T) {
	tk := &model.Task{}
	require.NoError(t, (&TaskService{}).applyCreateLinks(testCtx(), tk, &task.CreateInput{Links: []model.Link{{URL: "https://github.com/a/b/pull/1"}}}))
	require.Len(t, tk.LinkHistory, 1)
	assert.Equal(t, "github.com", tk.LinkHistory[0].Label)
}
