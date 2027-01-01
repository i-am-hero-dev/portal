package view

import (
	"context"
	"errors"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// headReads is what the pull requests answer, and how often they were asked.
type headReads struct {
	heads []string
	err   error
	asked int
}

func (f *headReads) editor(t *testing.T, tk *model.Task) *mocks.ScenarioEditor {
	t.Helper()
	m := mocks.NewScenarioEditor(t)
	m.EXPECT().PullHeads(mock.Anything, tk).RunAndReturn(func(context.Context, *model.Task) ([]string, error) {
		f.asked++
		return f.heads, f.err
	}).Maybe()
	return m
}

// The form of a verdict carries the heads that the page shows, so that the service can tell
// a page from before a push. Only a page with a scenario of the checks reads them.
func TestScenarioPage_AVerdictNamesTheHeadsShown(t *testing.T) {
	page := func(tag, status string, f *headReads) string {
		tk := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-7", Status: status,
			Scenarios: []model.Scenario{{ID: "S1", Tag: tag, Text: "@" + tag + "\nScenario: one\n  Then a"}}}
		app := fiber.New()
		NewScenarioHandler(keyTask(t, tk), f.editor(t, tk), nil).RegisterRoutes(app)
		return get(t, app, "/t/DEMO-7/scenarios")
	}
	f := &headReads{heads: []string{"alice/portal@aaa11112222", "alice/api@ccc33334444"}}
	html := page("ci", model.StatusReview, f)
	assert.Contains(t, html, `name="revs" value="0.0.0 alice/api@ccc33334444 alice/portal@aaa11112222"`)
	assert.Contains(t, html, "An ACCEPT covers only commit ccc33334 of alice/api and aaa11112 of alice/portal.")

	html = page("ci", model.StatusReview, &headReads{err: errors.New("down")})
	assert.Contains(t, html, `value="0.0.0 `+model.HeadsUnknown+`"`)
	assert.Contains(t, html, "could not be read")
	assert.Contains(t, html, "NOT READ")

	html = page("ci", model.StatusReview, &headReads{})
	assert.Contains(t, html, `name="revs" value="0.0.0"`)
	assert.Contains(t, html, "No pull request is open")
	html = page("ci", model.StatusDone, &headReads{})
	assert.NotContains(t, html, "data-verdict-heads")

	f.asked = 0
	page("test", model.StatusReview, f)
	page("ci", model.StatusInProgress, f)
	assert.Zero(t, f.asked, "no verdict about a commit can be given there")
}
