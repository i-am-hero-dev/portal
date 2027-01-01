package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func TestTaskService_Update_Source_SetKeepAndClear(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)

	src := &model.Source{Kind: "Meeting", Title: "Garden club call", Offset: 4395, URL: "obsidian://open?vault=v&file=m"}
	got, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Source: src})
	require.NoError(t, err)
	require.NotNil(t, got.Source)
	assert.Equal(t, "meeting", got.Source.Kind, "kind is normalised")
	require.Len(t, f.saved.PendingLinkLog, 1)
	assert.True(t, f.saved.PendingLinkLog[0].Source)
	assert.Equal(t, "Garden club call", f.saved.PendingLinkLog[0].Label)
	f.tasks[tk.ID] = got

	title := "renamed"
	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Title: &title})
	require.NoError(t, err)
	assert.NotNil(t, got.Source, "nil Source leaves it unchanged")
	assert.Empty(t, f.saved.PendingLinkLog, "an unrelated edit logs nothing")
	f.tasks[tk.ID] = got

	got, err = svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{ClearSource: true})
	require.NoError(t, err)
	assert.Nil(t, got.Source)
	require.Len(t, f.saved.PendingLinkLog, 1)
	assert.True(t, f.saved.PendingLinkLog[0].Removed)
}

func TestTaskService_Update_Source_Rejects(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)

	for _, s := range []*model.Source{{URL: "javascript:alert(1)"}, {URL: "JAVASCRIPT:alert(1)"}, {Kind: "tweet", Title: "x"}, {Kind: "meeting"}} {
		_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Source: s})
		requireValidation(t, err)
	}
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Source: &model.Source{Title: "x"}, ClearSource: true})
	requireValidation(t, err)
	assert.Nil(t, f.saved, "nothing is stored when validation fails")
}

func TestTaskService_Update_SourceAndLinksTogetherLogBoth(t *testing.T) {
	f := newDepFixture()
	tk := f.add("HERO-1", "todo")
	svc := f.service(t)
	links := []model.Link{{Title: "Standup", URL: "https://a.example/x"}}
	_, err := svc.Update(testCtx(), tk.ID.Hex(), &task.UpdateInput{Links: &links, Source: &model.Source{Title: "S"}})
	require.NoError(t, err)
	assert.Len(t, f.saved.PendingLinkLog, 2)
}

func TestApplyCreateSource(t *testing.T) {
	tk := &model.Task{}
	require.NoError(t, (&TaskService{}).applyCreateLinks(testCtx(), tk, &task.CreateInput{Source: &model.Source{Title: "S"}}))
	require.NotNil(t, tk.Source)
	assert.Equal(t, "other", tk.Source.Kind)
	require.Len(t, tk.LinkHistory, 1)
	assert.True(t, tk.LinkHistory[0].Source)
	require.Error(t, (&TaskService{}).applyCreateLinks(testCtx(), &model.Task{}, &task.CreateInput{Source: &model.Source{URL: "javascript:1"}}))
}
