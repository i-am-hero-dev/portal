package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// HERO-69: the refusal names the current status, the allowed next ones and
// the way to the target, and still matches the sentinel.
func TestTransitionError(t *testing.T) {
	err := transitionError(model.DefaultWorkflow(), "todo", "review")
	require.ErrorIs(t, err, task.ErrInvalidTransition)
	assert.Equal(t, "invalid status transition: cannot move todo → review; allowed from todo: in_progress, cancelled, someday; "+
		"to reach review go through in_progress", err.Error())
	var e *errx.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, errx.KindValidation, e.Kind(), "still a 422")
}

// Workflows of the project's own: without in_progress, with no way to done, with
// a dead end at in_progress, and one that lists the built-in statuses itself.
func TestTransitionError_LeavingBuiltInInACustomWorkflow(t *testing.T) {
	for want, tc := range map[string]struct {
		from string
		wf   model.StatusWorkflow
	}{
		"cancelled: idea, check; to reach done go through idea → check": {"cancelled", model.StatusWorkflow{
			Statuses: []string{"idea", "check", "done"}, Transitions: map[string][]string{"idea": {"check"}, "check": {"done"}}}},
		"cancelled: idea": {"cancelled", model.StatusWorkflow{Statuses: []string{"idea", "done"}}},
		"cancelled: in_progress, check; to reach done go through check": {"cancelled", model.StatusWorkflow{
			Statuses: []string{"in_progress", "check", "done"}, Transitions: map[string][]string{"check": {"done"}}}},
		"someday: todo, cancelled; to reach done go through todo": {"someday", model.StatusWorkflow{
			Statuses: []string{"todo", "cancelled", "someday", "done"}, Transitions: map[string][]string{"todo": {"done"}, "someday": {"done"}}}},
	} {
		assert.Equal(t, "invalid status transition: cannot move "+tc.from+" → done; allowed from "+want, transitionError(&tc.wf, tc.from, "done").Error())
	}
}

func TestStatusWorkflow_PathTo(t *testing.T) {
	wf := model.DefaultWorkflow()
	assert.Equal(t, []string{"in_progress", "review"}, wf.PathTo("todo", "review"))
	assert.Equal(t, []string{"review"}, wf.PathTo("in_progress", "review"))
	assert.Nil(t, wf.PathTo("review", "review"))
	assert.Nil(t, wf.PathTo("todo", "nowhere"))
}
