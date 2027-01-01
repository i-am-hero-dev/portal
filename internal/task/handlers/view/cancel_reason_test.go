package view_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// The questions that the cancel closed show as closed by the system, without
// the answer that was recommended.
func TestCancel_ThePageAsksNoMore(t *testing.T) {
	d, at := newDesk(t), utc.Now()
	d.task.Status, d.task.Questions = model.StatusCancelled, []model.Question{
		{ID: "Q1", Text: "Which color?", Answer: "Green", AnsweredWith: model.AnswerOwn, AnsweredAt: &at},
		{ID: "Q2", Text: "Which size?", Why: "Both fit", Recommended: "Large", Answer: "Task cancelled: duplicate", AnsweredWith: model.AnswerMoot, AnsweredAt: &at},
	}
	code, html := ask(t, d.app, alice, "GET /tasks/"+d.task.ID.Hex()+"/questions", "")
	require.Equal(t, 200, code)
	assert.Contains(t, html, "Which size? · closed by the system")
	assert.NotContains(t, html, "Large", "nothing to accept")
}

// Closing a cancelled or someday task skips the review, so the editor offers
// "Done…" with the field for the explanation, not a plain Done that is refused,
// and the choice closes the task directly with that explanation.
func TestStatusEditor_DoneAsksForTheExplanation(t *testing.T) {
	const why = "It was finished in the other task"
	for _, from := range []string{model.StatusCancelled, model.StatusSomeday} {
		t.Run(from, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			d.task.Status, d.task.Questions = from, nil // an open question would be answered first
			d.projects.EXPECT().GetByID(mock.Anything, d.task.ProjectID.Hex()).Return(&projectmodel.Project{}, nil)
			path := "/tasks/" + d.task.ID.Hex() + "/inline/status"
			code, html := ask(t, d.app, alice, "GET "+path+"/edit", "")
			require.Equal(t, 200, code)
			assert.Contains(t, html, `name="reason"`)
			assert.Contains(t, html, `<option value="done" data-note="why? 10+ chars`)
			assert.Equal(t, 1, strings.Count(html, `value="done"`), "done is offered once")

			var sent *task.UpdateInput
			d.svc.ExpectedCalls = nil
			d.svc.EXPECT().GetByID(mock.Anything, mock.Anything).Return(d.task, nil)
			d.svc.EXPECT().Update(mock.Anything, d.task.ID.Hex(), mock.Anything).
				Run(func(_ context.Context, _ string, in *task.UpdateInput) { sent = in }).Return(d.task, nil)
			code, html = ask(t, d.app, alice, "PUT "+path, form("status", model.StatusDone, "reason", why))
			require.Equal(t, 200, code, html)
			require.True(t, sent.CloseDirect)
			assert.Equal(t, []string{model.StatusDone, why}, []string{*sent.Status, *sent.Reason})
		})
	}
}

// A cancel from the editor sends the reason along.
func TestStatusEditor_CancelSendsTheReason(t *testing.T) {
	d := newDesk(t)
	var sent *task.UpdateInput
	d.svc.ExpectedCalls = nil
	d.svc.EXPECT().GetByID(mock.Anything, mock.Anything).Return(d.task, nil)
	d.svc.EXPECT().Update(mock.Anything, d.task.ID.Hex(), mock.Anything).
		Run(func(_ context.Context, _ string, in *task.UpdateInput) { sent = in }).Return(d.task, nil)
	code, html := ask(t, d.app, alice, "PUT /tasks/"+d.task.ID.Hex()+"/inline/status", form("status", model.StatusCancelled, "reason", "duplicate"))
	require.Equal(t, 200, code, html)
	assert.Equal(t, []string{model.StatusCancelled, "duplicate"}, []string{*sent.Status, *sent.Reason})
}
