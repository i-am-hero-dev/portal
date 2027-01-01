package view

import (
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// The History tab of a scenario names the member who edited it to everybody else.
func TestPeople_ScenarioHistory(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Scenarios: []model.Scenario{{ID: "S1", Text: "Scenario: one\n  Then a"}},
		ScenarioHistory: []model.ScenarioChange{{ID: "S1", Action: model.ScenarioEdited, By: "you", ByID: "bob"}}}
	for reader, want := range map[string]string{"alice": "edited · Bob", "bob": "edited · you"} {
		n := newKnownNames(t, map[string]string{"bob": "Bob"}, nil)
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			c.SetContext(actor.WithPerson(tenant.Set(c.Context(), "space"), reader))
			return c.Next()
		})
		NewScenarioHandler(keyTask(t, tk), nil, nil).WithNames(n.mock, zap.NewNop()).RegisterRoutes(app)

		assert.Contains(t, get(t, app, "/t/DEMO-1/scenarios?s=S1&tab=history"), want, reader)
	}
}
