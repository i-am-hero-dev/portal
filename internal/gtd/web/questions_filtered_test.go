package web

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// filteredDesk keeps the tasks of the filtered list in memory.
type filteredDesk struct {
	fakeTasks
}

func (d *filteredDesk) ListReturnedQuestions(context.Context) ([]*model.Task, error) {
	return d.tasks, nil
}

func (d *filteredDesk) TakeQuestion(_ context.Context, taskID, qid string) error {
	for _, t := range d.tasks {
		if q := t.Question(qid); t.ID.Hex() == taskID && q != nil && q.Returned() {
			q.Triage.State = model.TriageOwner
			return nil
		}
	}
	return errx.Conflict("not with the agent any more")
}

func returnedQ(id, text string, at time.Time) model.Question {
	return model.Question{ID: id, Text: text, Recommended: "style first",
		Triage: &model.QuestionTriage{State: model.TriageReturned, Decision: model.TriageSelf, Reason: "Run both orders.", At: at}}
}

func filteredReq(t *testing.T, d *filteredDesk, method, path string) (status int, trigger, body string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	(&Handler{tasks: d, log: zap.NewNop()}).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest(method, path, nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // test body
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("HX-Trigger"), string(raw)
}

func TestFiltered_ShowsReasonAndButtonAndTakesTheQuestion(t *testing.T) {
	now := utc.Now()
	dup := returnedQ("Q2", "<img src=x onerror=alert(1)>", now)
	dup.Triage.Decision, dup.Triage.DuplicateTask, dup.Triage.DuplicateID = model.TriageDuplicate, "DEMO-7", "Q3"
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Title: "Test matrix", Questions: []model.Question{
		returnedQ("Q1", "Which order?", now.Add(-time.Hour)), dup, {ID: "Q3", Text: "an open one"},
	}}
	d := &filteredDesk{fakeTasks{tasks: []*model.Task{tk}}}

	_, _, body := filteredReq(t, d, fiber.MethodGet, "/questions/filtered")
	assert.Contains(t, body, "Filtered (2)")
	assert.Contains(t, body, "show 2 questions")
	assert.NotContains(t, body, "<details open", "closed until the owner opens it")
	assert.Contains(t, body, "Which order?")
	assert.Contains(t, body, "Run both orders.")
	assert.Contains(t, body, "style first")
	assert.Contains(t, body, `href="/t/DEMO-7"`)
	assert.NotContains(t, body, "an open one")
	assert.NotContains(t, body, "<img src=x")
	assert.Less(t, strings.Index(body, "&lt;img"), strings.Index(body, "Which order?"), "the newest decision is first")

	take := "/tasks/" + tk.ID.Hex() + "/questions/Q1/take"
	assert.Contains(t, body, `hx-post="`+take+`"`)
	status, trigger, body := filteredReq(t, d, fiber.MethodPost, take)
	assert.Equal(t, 200, status)
	assert.Equal(t, "gtd-changed", trigger, "the list above and the count follow")
	assert.Contains(t, body, "Filtered (1)")
	assert.NotContains(t, body, "Which order?")

	status, _, _ = filteredReq(t, d, fiber.MethodPost, take)
	assert.Equal(t, fiber.StatusConflict, status)
}

func TestFiltered_NothingReturnedShowsNoList(t *testing.T) {
	_, _, body := filteredReq(t, &filteredDesk{}, fiber.MethodGet, "/questions/filtered")
	assert.NotContains(t, body, "Filtered")
	assert.Contains(t, body, `id="questions-filtered"`, "an empty place that a push fills")
}
