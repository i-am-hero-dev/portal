package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// HERO-48: the next occurrence of a repeating checklist gets the same steps,
// in order and open, including nested ones.
func TestTaskService_Repeat_CopiesSubtasks(t *testing.T) {
	f, svc, created := repeatFixture(t)
	due := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	parent := f.add("HERO-1", "review")
	parent.DueAt = &due
	for i, key := range []string{"HERO-2", "HERO-3"} {
		sub := f.add(key, "done")
		sub.Title, sub.ParentTaskID, sub.DependencyOrder = "step "+key, &parent.ID, i
		sub.Tags = []taskmodel.TagPair{{Key: "home"}}
	}
	nested := f.add("HERO-4", "done")
	nested.Title = "nested"
	for _, tk := range f.tasks {
		if tk.Key == "HERO-3" {
			nested.ParentTaskID = &tk.ID
		}
	}

	_, err := svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 1, Unit: "week"}})
	require.NoError(t, err)
	done := "done"
	_, err = svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)

	// next occurrence + 2 steps + 1 nested step
	require.Len(t, *created, 4)
	next := (*created)[0]
	assert.Nil(t, (*created)[1].Repeat, "only the parent repeats")
	titles := make([]string, 0, len(*created)-1)
	for _, c := range (*created)[1:] {
		titles = append(titles, c.Title)
		assert.Equal(t, "todo", c.Status)
		assert.Nil(t, c.DueAt)
	}
	assert.Equal(t, []string{"step HERO-2", "step HERO-3", "nested"}, titles)
	assert.Equal(t, next.ID, *(*created)[1].ParentTaskID)
	assert.Equal(t, (*created)[2].ID, *(*created)[3].ParentTaskID, "nested step stays under its copied parent")
}

// HERO-60: a step due two days before its parent is due two days before the
// parent's next date; an undated step stays undated.
func TestTaskService_Repeat_StepDatesMoveWithParent(t *testing.T) {
	f, svc, created := repeatFixture(t)
	due := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	stepDue := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	parent := f.add("HERO-1", "review")
	parent.DueAt = &due
	dated := f.add("HERO-2", "done")
	dated.ParentTaskID, dated.DueAt, dated.DeferUntil = &parent.ID, &stepDue, &stepDue
	undated := f.add("HERO-3", "done")
	undated.ParentTaskID, undated.DependencyOrder = &parent.ID, 1

	_, err := svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 1, Unit: "week"}})
	require.NoError(t, err)
	done := "done"
	_, err = svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)

	require.Len(t, *created, 3)
	want := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	require.NotNil(t, (*created)[1].DueAt)
	assert.Equal(t, want, (*created)[1].DueAt.UTC())
	assert.Equal(t, want, (*created)[1].DeferUntil.UTC())
	assert.Nil(t, (*created)[2].DueAt)
}

// A repeat copies tags through the tag checker: a repo: tag whose repo left
// the project does not come back with the next occurrence (HERO-179 review).
func TestTaskService_Repeat_TagsGoThroughTheChecker(t *testing.T) {
	f, svc, created := repeatFixture(t)
	svc.SetTagChecker(&refuseRepo{})
	parent := f.add("HERO-1", "review")
	parent.Tags = []taskmodel.TagPair{{Key: "home"}, {Key: "repo", Value: "gone/repo"}}
	_, err := svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Repeat: &taskmodel.RepeatRule{Every: 1, Unit: "week"}})
	require.NoError(t, err)
	done := "done"
	_, err = svc.Update(testCtx(), parent.ID.Hex(), &task.UpdateInput{Status: &done})
	require.NoError(t, err)
	require.NotEmpty(t, *created, "the next occurrence exists")
	assert.Equal(t, []taskmodel.TagPair{{Key: "home"}}, svc.storage.(*mockStorage).setTags, "only the tag the checker accepts")
	assert.Empty(t, (*created)[0].Tags, "no tags copied around the checker")
}
