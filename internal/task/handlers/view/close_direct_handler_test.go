package view

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type closeTasks struct {
	task.Service
	cur     *model.Task
	updErr  error
	updates []*task.UpdateInput
}

func (f *closeTasks) GetByID(context.Context, string) (*model.Task, error) { return f.cur, nil }
func (f *closeTasks) Update(_ context.Context, _ string, in *task.UpdateInput) (*model.Task, error) {
	f.updates = append(f.updates, in)
	if f.updErr != nil {
		return nil, f.updErr
	}
	return f.cur, nil
}

type closeComments struct {
	task.CommentService
	bodies []string
}

func (f *closeComments) Create(_ context.Context, _, body string) (*model.Comment, error) {
	f.bodies = append(f.bodies, body)
	return &model.Comment{}, nil
}

type closeProjects struct{ project.Service }

func (closeProjects) GetByID(context.Context, string) (*projectmodel.Project, error) {
	return &projectmodel.Project{}, nil // default workflow
}

func closeApp(t *testing.T, tasks *closeTasks, comments *closeComments) *fiber.App {
	t.Helper()
	h := New(tasks, closeProjects{}, zap.NewNop()).WithComments(comments)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	h.RegisterInlineRoutes(app)
	return app
}

// send returns the status, the HX-Refresh header and the body.
func send(t *testing.T, app *fiber.App, method, path string, form url.Values) (status int, refresh, body string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("HX-Refresh"), string(b)
}

func newCloseTask() *model.Task {
	return &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "HERO-9", Status: "todo"}
}

func TestCloseDirect_PostClosesAndCommentsTheExplanation(t *testing.T) {
	tasks, comments := &closeTasks{cur: newCloseTask()}, &closeComments{}
	app := closeApp(t, tasks, comments)

	status, refresh, _ := send(t, app, http.MethodPost, "/tasks/"+tasks.cur.ID.Hex()+"/close-direct", url.Values{"why": {"  done on prod by hand  "}})
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "true", refresh)

	require.Len(t, tasks.updates, 1)
	in := tasks.updates[0]
	assert.True(t, in.CloseDirect)
	assert.Equal(t, "done", *in.Status)
	assert.False(t, in.CloseWithOpenSubtasks)
	require.Len(t, comments.bodies, 1)
	assert.Contains(t, comments.bodies[0], "Closed directly by the owner, review skipped.")
	assert.Contains(t, comments.bodies[0], "done on prod by hand")
}

func TestCloseDirect_RefusalIsAnErrorAndPostsNoComment(t *testing.T) {
	tasks := &closeTasks{cur: newCloseTask(), updErr: errx.Validation("explain why the task is closed without review")}
	comments := &closeComments{}
	app := closeApp(t, tasks, comments)

	status, _, body := send(t, app, http.MethodPost, "/tasks/"+tasks.cur.ID.Hex()+"/close-direct", url.Values{"why": {"ok"}})
	assert.Equal(t, http.StatusUnprocessableEntity, status)
	assert.Contains(t, body, "explain why")
	assert.Empty(t, comments.bodies)
}

func TestCloseDirect_OpenSubtasksReturnsFormWithConfirm(t *testing.T) {
	tasks := &closeTasks{cur: newCloseTask(), updErr: &task.OpenSubtasksError{Keys: []string{"HERO-10"}}}
	app := closeApp(t, tasks, &closeComments{})

	status, _, body := send(t, app, http.MethodPost, "/tasks/"+tasks.cur.ID.Hex()+"/close-direct", url.Values{"why": {"closing the whole thing now"}})
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, body, "HERO-10")
	assert.Contains(t, body, `name="confirm"`)
	assert.Contains(t, body, "closing the whole thing now", "the typed text is kept")
}

// The status editor's "Done…" from a status where done is not the next
// workflow step takes the same path; review → done stays a normal step.
func TestSaveStatus_DoneRoutesThroughDirectCloseOnlyWhenWorkflowSkips(t *testing.T) {
	tasks, comments := &closeTasks{cur: newCloseTask()}, &closeComments{}
	app := closeApp(t, tasks, comments)
	path := "/tasks/" + tasks.cur.ID.Hex() + "/inline/status"

	_, _, _ = send(t, app, http.MethodPut, path, url.Values{"status": {"done"}, "reason": {"shipped by hand yesterday"}})
	require.Len(t, tasks.updates, 1)
	assert.True(t, tasks.updates[0].CloseDirect, "todo → done skips the workflow")
	assert.Len(t, comments.bodies, 1)

	tasks.updates, comments.bodies = nil, nil
	tasks.cur.Status = "review"
	_, _, _ = send(t, app, http.MethodPut, path, url.Values{"status": {"done"}})
	require.Len(t, tasks.updates, 1)
	assert.False(t, tasks.updates[0].CloseDirect, "review → done is the normal accept")
	assert.Empty(t, comments.bodies)
}
