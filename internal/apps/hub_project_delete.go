package apps

import (
	"iamhero.dev/internal/project"
	projsvc "iamhero.dev/internal/project/service"
)

// hookProjectDelete makes a project's deletion remove its tier set, gates
// switch and cached repo read, and free its repos and folders. It is a function of its own so a test can run
// the same registration the hub does.
func hookProjectDelete(projects *projsvc.ProjectService, tiers, routes project.DeleteHook) {
	projects.AddDeleteHook(tiers)
	projects.AddDeleteHook(routes)
}
