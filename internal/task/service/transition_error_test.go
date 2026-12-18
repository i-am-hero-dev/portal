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

func TestStatusWorkflow_PathTo(t *testing.T) {
	wf := model.DefaultWorkflow()
	assert.Equal(t, []string{"in_progress", "review"}, wf.PathTo("todo", "review"))
	assert.Equal(t, []string{"review"}, wf.PathTo("in_progress", "review"))
	assert.Nil(t, wf.PathTo("review", "review"))
	assert.Nil(t, wf.PathTo("todo", "nowhere"))
}
