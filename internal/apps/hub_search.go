package apps

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/tasksearch"
	searchhandlers "iamhero.dev/internal/tasksearch/handlers"
)

// registerTaskSearch mounts the top-bar search. It reuses the ranking behind
// the MCP tool search_tasks, with semantic ranking when embeddings are on.
func registerTaskSearch(protected fiber.Router, d *routeDeps) {
	var emb tasksearch.Embeddings
	if d.embeddings != nil { // a typed nil would make the interface non-nil
		emb = d.embeddings
	}
	searchhandlers.New(tasksearch.New(d.taskSvc, d.projSvc, emb)).RegisterRoutes(protected)
}
