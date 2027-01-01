package view_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// refusedText stands for the words of the service, which its own tests check.
const refusedText = "refused by the service"

// refusal is a form whose value only the service can refuse. expect names the
// whole call that has to come, so a field that is dropped or changed fails.
type refusal struct {
	route, body string
	expect      func(d *desk, err error)
	err         error
}

func created(in func(d *desk) *task.CreateInput) func(*desk, error) {
	return func(d *desk, err error) { d.svc.EXPECT().Create(mock.Anything, in(d)).Return(nil, err).Once() }
}

func updated(in *task.UpdateInput) func(*desk, error) {
	return func(d *desk, err error) {
		d.svc.EXPECT().Update(mock.Anything, d.task.ID.Hex(), in).Return(nil, err).Once()
	}
}

func inProject(in task.CreateInput) func(*desk, error) {
	return created(func(d *desk) *task.CreateInput { in.ProjectID = d.task.ProjectID.Hex(); return &in })
}

// The value that a person submits comes to the service as it is. Its refusal
// comes back as an error the form can show, and nothing is written after it.
func refused(t *testing.T, cases map[string]refusal) {
	t.Helper()
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := newDesk(t, func(d *desk) { c.expect(d, c.err) })
			code, text := ask(t, d.app, alice, fill(d.ids(), c.route), fill(d.ids(), c.body))
			assert.Equal(t, errx.HTTPStatus(c.err), code, text)
			assert.True(t, code >= 400 && code < 500, "%d", code)
			assert.Contains(t, text, c.err.Error())
			assert.Empty(t, d.done)
		})
	}
}

func TestTaskForms_ValuesRefusedByTheService(t *testing.T) {
	long, blank := strings.Repeat("x", 100_000), "  "
	badDate, noMember := errx.Validation(refusedText), errx.Validation(refusedText)
	banana, nobody, title, done, foreign := "banana", "nobody", "New", model.StatusDone, "64b000000000000000000001"
	gone := func(id string) func(*desk, error) {
		return func(d *desk, err error) {
			d.svc.EXPECT().Update(mock.Anything, id, &task.UpdateInput{Title: &title}).Return(nil, err).Once()
		}
	}
	refused(t, map[string]refusal{
		"task without a title": {"POST /tasks", form("projectID", "{project}"), inProject(task.CreateInput{}), task.ErrTaskTitleRequired},
		"unknown type and priority of a new task": {"POST /tasks", form("projectID", "{project}", "title", "New", "type", banana, "priority", banana),
			inProject(task.CreateInput{Title: "New", Type: banana, Priority: banana}), task.ErrInvalidTaskType},
		"due date that is none": {"POST /tasks", form("projectID", "{project}", "title", "New", "dueAt", "tomorrow-ish"),
			inProject(task.CreateInput{Title: "New", DueAt: "tomorrow-ish"}), badDate},
		"defer date that is none": {"POST /tasks", form("projectID", "{project}", "title", "New", "deferUntil", "tomorrow-ish", "deferReason", "a reply"),
			inProject(task.CreateInput{Title: "New", DeferUntil: "tomorrow-ish", DeferReason: "a reply"}), badDate},
		"new task for no member": {"POST /tasks", form("projectID", "{project}", "title", "New", "assigneeID", nobody),
			inProject(task.CreateInput{Title: "New", AssigneeID: nobody}), noMember},
		"project of another tenant": {"POST /tasks", form("projectID", foreign, "title", "New"),
			created(func(*desk) *task.CreateInput { return &task.CreateInput{ProjectID: foreign, Title: "New"} }), project.ErrProjectNotFound},
		"subtask without a title": {"POST /tasks/:id/subtasks", "",
			created(func(d *desk) *task.CreateInput { return &task.CreateInput{ParentTaskID: d.task.ID.Hex()} }), task.ErrTaskTitleRequired},
		"empty title":      {"PUT /tasks/:id/inline/title", form("title", blank), updated(&task.UpdateInput{Title: &blank}), task.ErrTaskTitleRequired},
		"long title":       {"PUT /tasks/:id/inline/title", form("title", long), updated(&task.UpdateInput{Title: &long}), task.ErrTaskTitleTooLong},
		"unknown type":     {"PUT /tasks/:id/inline/type", form("type", banana), updated(&task.UpdateInput{Type: &banana}), task.ErrInvalidTaskType},
		"unknown priority": {"PUT /tasks/:id/inline/priority", form("priority", banana), updated(&task.UpdateInput{Priority: &banana}), task.ErrInvalidPriority},
		"unknown status": {"PUT /tasks/:id/inline/status", form("status", banana),
			updated(&task.UpdateInput{Status: &banana, Reason: new(string), FromPage: true}), task.ErrInvalidStatus},
		"assignee who is no member": {"PUT /tasks/:id/assignee", form("assignee", nobody), updated(&task.UpdateInput{AssigneeID: &nobody}), noMember},
		"closing without a reason": {"POST /tasks/:id/close-direct", form("why", blank),
			updated(&task.UpdateInput{Status: &done, Reason: &blank, CloseDirect: true}), errx.Validation(refusedText)},
		"source link that runs a script": {"POST /tasks/:id/source", form("title", "A call", "url", "javascript:alert(1)"),
			updated(&task.UpdateInput{Source: &model.Source{Title: "A call", URL: "javascript:alert(1)"}}), errx.Validation(refusedText)},
		"order past the end": {"PUT /tasks/:id/reorder", form("order", "2"), func(d *desk, err error) {
			d.svc.EXPECT().ReorderSubtask(mock.Anything, d.task.ID.Hex(), 2).Return(err).Once()
		}, errx.Validation("order out of bounds")},
		"task id that is none": {"PUT /tasks/banana/inline/title", form("title", title), gone(banana), errx.Validation(refusedText)},
		"task that is gone":    {"PUT /tasks/" + foreign + "/inline/title", form("title", title), gone(foreign), task.ErrTaskNotFound},
	})
}

func TestTaskParts_ValuesRefusedByTheService(t *testing.T) {
	long, blank := strings.Repeat("x", 10_000), "  "
	kept := task.ScenarioInput{ID: "S1", Text: scenario}
	foreign := "64b000000000000000000001"
	reference := func(url string) func(*desk, error) {
		return func(d *desk, err error) {
			d.svc.EXPECT().AddReference(mock.Anything, d.task.ID.Hex(), url, "").Return(nil, err).Once()
		}
	}
	scenarios := func(items ...task.ScenarioInput) func(*desk, error) {
		return func(d *desk, err error) {
			d.editor.EXPECT().SetScenarios(mock.Anything, d.task.ID.Hex(), items).Return(nil, err).Once()
		}
	}
	revs, ok := model.ParseScenarioRevs("0.2.0")
	assert.True(t, ok)
	verdict := func(verdict, note string) func(*desk, error) {
		return func(d *desk, err error) {
			d.editor.EXPECT().SetVerdict(mock.Anything, d.task.ID.Hex(), revs, "S1", verdict, note).Return(nil, err).Once()
		}
	}
	answer := func(qid, text string) func(*desk, error) {
		return func(d *desk, err error) {
			d.answers.EXPECT().AnswerQuestion(mock.Anything, d.task.ID.Hex(), qid, text, false).Return(nil, nil, err).Once()
		}
	}
	parent := func(id string) func(*desk, error) {
		return func(d *desk, err error) {
			d.mover.EXPECT().SetParent(mock.Anything, d.task.ID.Hex(), fill(d.ids(), id)).Return(nil, err).Once()
		}
	}
	refused(t, map[string]refusal{
		"empty comment": {"POST /tasks/:id/comments", form("body", blank), func(d *desk, err error) {
			d.comments.EXPECT().Create(mock.Anything, d.task.ID.Hex(), blank).Return(nil, err).Once()
		}, task.ErrCommentBodyRequired},
		"comment of another tenant": {"DELETE /tasks/:id/comments/" + foreign, "", func(d *desk, err error) {
			d.comments.EXPECT().Delete(mock.Anything, foreign).Return(err).Once()
		}, task.ErrCommentNotFound},
		"reference that is no link":   {"POST /tasks/:id/references", form("url", "javascript:alert(1)"), reference("javascript:alert(1)"), model.ErrReferenceURLInvalid},
		"the same reference twice":    {"POST /tasks/:id/references", form("url", refURL), reference(refURL), model.ErrReferenceDuplicate},
		"empty scenario":              {"POST /tasks/:id/scenarios", form("text", blank), scenarios(kept, task.ScenarioInput{Text: blank}), errx.Validation(refusedText)},
		"scenario emptied by an edit": {"POST /tasks/:id/scenarios/:sid", form("text", blank), scenarios(task.ScenarioInput{ID: "S1", Text: blank}), errx.Validation(refusedText)},
		"verdict with a long note":    {"POST /tasks/:id/scenarios/:sid/verdict", form("revs", "0.2.0", "verdict", model.VerdictRejected, "note", long), verdict(model.VerdictRejected, long), errx.Validation(refusedText)},
		"unknown verdict":             {"POST /tasks/:id/scenarios/:sid/verdict", form("revs", "0.2.0", "verdict", "banana"), verdict("banana", ""), errx.Validation("verdict must be accepted or rejected")},
		"empty answer":                {"POST /tasks/:id/questions/:qid/answer", form("answer", blank), answer("Q1", blank), errx.Validation("write an answer, or accept the recommendation")},
		"question that is not there":  {"POST /tasks/:id/questions/Q99/answer", form("answer", "Green"), answer("Q99", "Green"), errx.NotFound("no question Q99 on this task")},
		"parent that is the task":     {"POST /tasks/:id/parent", form("parent_id", "{task}"), parent("{task}"), errx.Validation("a task cannot be its own parent")},
		"parent that is no id":        {"POST /tasks/:id/parent", form("parent_id", "banana"), parent("banana"), errx.Validation(refusedText)},
		"parent of another tenant":    {"POST /tasks/:id/parent", form("parent_id", foreign), parent(foreign), task.ErrParentNotFound},
	})
}
