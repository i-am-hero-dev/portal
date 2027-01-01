package view

import (
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// keyTask is the task service that finds tk by its key.
func keyTask(t *testing.T, tk *model.Task) *mocks.Service {
	t.Helper()
	m := mocks.NewService(t)
	m.EXPECT().GetByKey(mock.Anything, tk.Key).Return(tk, nil)
	return m
}

// ?s= picks the scenario shown in the sheet; an unknown id (or none) falls
// back to the first, never to an error or an empty sheet.
func TestScenarioPage_SelectionFallsBackToTheFirst(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "HERO-7", Scenarios: []model.Scenario{
		{ID: "S1", Tag: "manual", Text: "Scenario: one\n  Then a"},
		{ID: "S2", Tag: "manual", Text: "Scenario: two\n  Then b"},
	}}
	app := fiber.New()
	NewScenarioHandler(keyTask(t, tk), nil, nil).RegisterRoutes(app)

	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios"), `data-scen-id="S1"`)
	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios?s=S2"), `data-scen-id="S2"`)
	unknown := get(t, app, "/t/HERO-7/scenarios?s=S9%22%3E%3Cx")
	assert.Contains(t, unknown, `data-scen-id="S1"`)
	assert.NotContains(t, unknown, "S9")
	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios?s=S2&tab=spec"), `data-scen-tab="spec"`)
	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios?tab=bogus"), `data-scen-tab="check"`)
}

// The task page block loads the subtasks and sums their scenarios.
func TestScenarioPanel_SumsTheSubtasks(t *testing.T) {
	parent := &model.Task{ID: bson.NewObjectID(), Key: "HERO-7"}
	sub := &model.Task{ID: bson.NewObjectID(), Key: "HERO-8", Title: "child", Scenarios: []model.Scenario{{ID: "S1", Tag: "manual", Text: "Scenario: one\n  Then a"}}}
	app := fiber.New()
	tasks := mocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, parent.ID.Hex()).Return(parent, nil)
	tasks.EXPECT().ListSubtasks(mock.Anything, parent.ID.Hex()).Return([]*model.Task{sub}, nil)
	NewScenarioHandler(tasks, nil, nil).RegisterRoutes(app)

	html := get(t, app, "/tasks/"+parent.ID.Hex()+"/scenarios")
	assert.Contains(t, html, `id="task-scenarios"`)
	assert.Contains(t, html, "1 in 1 subtask")
	assert.Contains(t, html, `href="/t/HERO-8/scenarios"`)
}

// /t/:key serves every generated key shape (1 letter, 10 letters, collision suffix).
func TestScenarioPage_EveryGeneratedKeyShape(t *testing.T) {
	for _, key := range []string{"A-1", "ABCDEFGHIJ-7", "ABCDEFGHIJ12-5"} {
		tk := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: key,
			Scenarios: []model.Scenario{{ID: "S1", Tag: "manual", Text: "Scenario: one\n  Then a"}}}
		app := fiber.New()
		NewScenarioHandler(keyTask(t, tk), nil, nil).RegisterRoutes(app)
		assert.Contains(t, get(t, app, "/t/"+key+"/scenarios"), `data-scen-id="S1"`, key)
	}
}
