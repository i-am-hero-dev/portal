package apps

import (
	projsvc "iamhero.dev/internal/project/service"
	tiersvc "iamhero.dev/internal/tasktier/service"
)

// hookProjectDelete makes a project's deletion remove its tier set, gates
// switch and cached repo read. It is a function of its own so a test can run
// the same registration the hub does.
func hookProjectDelete(projects *projsvc.ProjectService, tiers *tiersvc.Service) {
	projects.AddDeleteHook(tiers)
}
