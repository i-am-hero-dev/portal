package apps

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/tasksearch"
	searchhandlers "iamhero.dev/internal/tasksearch/handlers"
)

// searchTasks joins the two task sides search reads: key lookups from the
// task service, candidates and key batches from the search queries.
type searchTasks struct {
	task.Service
	task.SearchQueries
}

// registerTaskSearch mounts the top-bar search. It reuses the ranking behind
// the MCP tool search_tasks; the meaning part comes only from stored results.
func registerTaskSearch(protected fiber.Router, d *routeDeps) {
	var sem tasksearch.Semantic
	if d.semantic != nil { // a typed nil would make the interface non-nil
		sem = d.semantic
	}
	tasks := searchTasks{Service: d.taskSvc, SearchQueries: d.searchQueries}
	searchhandlers.New(tasksearch.New(tasks, d.projSvc, sem)).RegisterRoutes(protected)
}
