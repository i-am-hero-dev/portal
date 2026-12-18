package view

import (
	"context"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

type fakeKeyTasks struct {
	task.Service
	t *model.Task
}

func (f fakeKeyTasks) GetByKey(_ context.Context, key string) (*model.Task, error) {
	if key != f.t.Key {
		return nil, task.ErrTaskNotFound
	}
	return f.t, nil
}

// ?s= picks the scenario shown in the sheet; an unknown id (or none) falls
// back to the first, never to an error or an empty sheet.
func TestScenarioPage_SelectionFallsBackToTheFirst(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "HERO-7", Scenarios: []model.Scenario{
		{ID: "S1", Tag: "manual", Text: "Scenario: one\n  Then a"},
		{ID: "S2", Tag: "manual", Text: "Scenario: two\n  Then b"},
	}}
	app := fiber.New()
	NewScenarioHandler(fakeKeyTasks{t: tk}, nil, nil).RegisterRoutes(app)

	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios"), `data-scen-id="S1"`)
	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios?s=S2"), `data-scen-id="S2"`)
	unknown := get(t, app, "/t/HERO-7/scenarios?s=S9%22%3E%3Cx")
	assert.Contains(t, unknown, `data-scen-id="S1"`)
	assert.NotContains(t, unknown, "S9")
	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios?s=S2&tab=spec"), `data-scen-tab="spec"`)
	assert.Contains(t, get(t, app, "/t/HERO-7/scenarios?tab=bogus"), `data-scen-tab="check"`)
}

type fakePanelTasks struct {
	task.Service
	t    *model.Task
	subs []*model.Task
}

func (f fakePanelTasks) GetByID(context.Context, string) (*model.Task, error) { return f.t, nil }
func (f fakePanelTasks) ListSubtasks(context.Context, string) ([]*model.Task, error) {
	return f.subs, nil
}

// The task page block loads the subtasks and sums their scenarios (HERO-239).
func TestScenarioPanel_SumsTheSubtasks(t *testing.T) {
	parent := &model.Task{ID: bson.NewObjectID(), Key: "HERO-7"}
	sub := &model.Task{ID: bson.NewObjectID(), Key: "HERO-8", Title: "child", Scenarios: []model.Scenario{{ID: "S1", Tag: "manual", Text: "Scenario: one\n  Then a"}}}
	app := fiber.New()
	NewScenarioHandler(fakePanelTasks{t: parent, subs: []*model.Task{sub}}, nil, nil).RegisterRoutes(app)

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
		NewScenarioHandler(fakeKeyTasks{t: tk}, nil, nil).RegisterRoutes(app)
		assert.Contains(t, get(t, app, "/t/"+key+"/scenarios"), `data-scen-id="S1"`, key)
	}
}
