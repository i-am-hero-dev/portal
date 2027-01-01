package handlers_test

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskreview/handlers"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

type oneTask struct{ t *taskmodel.Task }

func (o *oneTask) GetByID(context.Context, string) (*taskmodel.Task, error) { return o.t, nil }

type fakeReverse struct {
	tasks *oneTask
	err   error
}

func (f *fakeReverse) Reverse(_ context.Context, t *taskmodel.Task) error {
	if f.err != nil {
		return f.err
	}
	f.tasks.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewReversed, Reason: "the owner reversed it"}
	return nil
}

func (f *fakeReverse) Accept(_ context.Context, t *taskmodel.Task) error {
	if f.err != nil {
		return f.err
	}
	f.tasks.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewPartly, RewriteAccepted: true, RewriteTitle: t.PRDReview.RewriteTitle}
	return nil
}

func app(t *testing.T, tk *taskmodel.Task, revErr error) *fiber.App {
	t.Helper()
	tasks := &oneTask{t: tk}
	a := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.New(tasks, &fakeReverse{tasks: tasks, err: revErr}).RegisterRoutes(a)
	return a
}

func do(t *testing.T, a *fiber.App, method, path string) (code int, body string) {
	t.Helper()
	resp, err := a.Test(httptest.NewRequest(method, path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

func TestBlock_ShowsTheVerdictAndTheReverseButton(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), PRDReview: &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst, Reason: "rules it out"}}
	a := app(t, tk, nil)
	code, body := do(t, a, "GET", "/tasks/"+tk.ID.Hex()+"/review")
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "AGAINST THE GOALS")
	assert.Contains(t, body, "REVERSE THE VERDICT")

	code, body = do(t, a, "POST", "/tasks/"+tk.ID.Hex()+"/review/reverse")
	assert.Equal(t, 200, code)
	assert.Contains(t, body, "REVERSED")
	assert.NotContains(t, body, "REVERSE THE VERDICT", "nothing left to reverse")
}

func TestReverse_ARefusalIsAnErrorTheFormShows(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), PRDReview: &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst}}
	a := app(t, tk, errx.Conflict("the review of this task changed while you were looking: reload the page"))
	code, body := do(t, a, "POST", "/tasks/"+tk.ID.Hex()+"/review/reverse")
	assert.Equal(t, 409, code)
	assert.Contains(t, body, "reload the page")
}

func TestBlock_NoReviewIsAnEmptyHiddenSlot(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID()}
	_, body := do(t, app(t, tk, nil), "GET", "/tasks/"+tk.ID.Hex()+"/review")
	assert.Contains(t, body, `id="task-review"`)
	assert.NotContains(t, body, "PRD review")
}

func TestAccept_ShowsTheProposalThenTheAcceptedState(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), PRDReview: &taskmodel.PRDReview{
		State: taskmodel.PRDReviewPartly, RewriteTitle: "Cut the intro", RewriteDescription: "<script>alert(1)</script>",
	}}
	a := app(t, tk, nil)
	_, body := do(t, a, "GET", "/tasks/"+tk.ID.Hex()+"/review")
	assert.Contains(t, body, `/review/accept"`)
	assert.Contains(t, body, "Cut the intro")
	assert.NotContains(t, body, "<script>alert", "the proposal is the model's text: escaped")
	assert.NotContains(t, body, `/review/reverse"`, "nothing was changed yet")

	code, body := do(t, a, "POST", "/tasks/"+tk.ID.Hex()+"/review/accept")
	assert.Equal(t, 200, code)
	assert.NotContains(t, body, `/review/accept"`)
	assert.Contains(t, body, `/review/reverse"`, "an accepted scope can be taken back")
}
