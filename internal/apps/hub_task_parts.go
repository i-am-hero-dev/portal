package apps

import (
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskview "iamhero.dev/internal/task/handlers/view"
)

// registerTaskParts serves the cards of the task page in groups. It looks the
// cards' own routes up in app, so it comes after every other route.
func registerTaskParts(app *fiber.App, protected fiber.Router, tasks task.Service, log *zap.Logger) error {
	parts, err := taskview.NewPartsHandler(tasks, app.GetRoutes(true), log.Named("task-parts"))
	if err != nil {
		return fmt.Errorf("task page parts: %w", err)
	}
	parts.RegisterRoutes(protected)
	return nil
}
