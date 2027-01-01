package apps

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/views"
)

// A card whose route was renamed would silently stay empty on the task page.
func TestTaskParts_EveryCardHasARoute(t *testing.T) {
	have := map[string]bool{}
	for _, r := range hubRoutes(t) {
		have[r.Method+" "+r.Path] = true
	}
	for group, parts := range views.PartGroups() {
		for _, p := range parts {
			assert.True(t, have["GET "+p.URL(":id")], "%s: no route for %s", group, p.Path)
		}
	}
	assert.True(t, have["GET /tasks/:id/parts/:group"])
}
