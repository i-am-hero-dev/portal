package view_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Bad input that the page itself refuses is answered with an error the form can
// show, and no service is asked to change anything.
func TestPageInput_RefusedByThePage(t *testing.T) {
	for name, c := range map[string]struct{ route, body string }{
		"no project":              {"POST /tasks", form("title", "New task")},
		"order without a number":  {"PUT /tasks/:id/reorder", form("order", "first")},
		"negative order":          {"PUT /tasks/:id/reorder", form("order", "-1")},
		"unknown kind of comment": {"POST /tasks/:id/comments", form("body", "Hello", "kind", "banana")},
		"link that runs a script": {"POST /tasks/:id/links", form("url", "javascript:alert(1)")},
		"link of an old page":     {"DELETE /tasks/:id/links/:index", form("url", "https://example.com/gone")},
		"link past the end":       {"DELETE /tasks/:id/links/5", form("url", linkURL)},
		"scenario that is gone":   {"POST /tasks/:id/scenarios/S99", form("text", scenario)},
		"source time that is none": {"POST /tasks/:id/source",
			form("title", "A call", "at", "yesterday")},
		"verdict of a page without revisions": {"POST /tasks/:id/scenarios/:sid/verdict", form("verdict", model.VerdictAccepted)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t)
			code, text := ask(t, d.app, alice, fill(d.ids(), c.route), c.body)
			assert.True(t, code >= 400 && code < 500, "%d %.200s", code, text)
			assert.Empty(t, d.done)
		})
	}
}

// A refusal of the service comes to the form as it is: here a task key that is
// taken while the task counter is behind the tasks.
func TestCreateTask_RefusalOfTheService(t *testing.T) {
	d := newDesk(t)
	d.svc.ExpectedCalls = nil
	d.svc.EXPECT().Create(mock.Anything, mock.MatchedBy(func(in *task.CreateInput) bool { return in.Title == "First" })).
		Return(nil, errx.Conflict("the task key DEMO-1 is already taken, try again for the next number"))

	code, text := ask(t, d.app, alice, "POST /tasks", form("projectID", d.task.ProjectID.Hex(), "title", "First"))
	assert.Equal(t, 409, code)
	assert.Contains(t, text, "DEMO-1 is already taken")
}
