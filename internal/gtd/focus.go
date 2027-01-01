package gtd

import (
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
)

// focusOn keeps only the projects of the focused area and the tasks in
// them (area "" keeps everything). Applied to the snapshot, so Today, Next,
// Flagged, Forecast, Contexts and counts all follow the focus.
func focusOn(area string, tasks []*taskmodel.Task, projects []*projectmodel.Project) ([]*taskmodel.Task, []*projectmodel.Project) {
	if area == "" {
		return tasks, projects
	}
	keepP := make([]*projectmodel.Project, 0, len(projects))
	in := make(map[string]bool, len(projects))
	for _, p := range projects {
		if areascope.Same(p.Area, area) {
			keepP = append(keepP, p)
			in[p.ID.Hex()] = true
		}
	}
	if tasks == nil {
		return nil, keepP
	}
	keepT := make([]*taskmodel.Task, 0, len(tasks))
	for _, t := range tasks {
		if in[t.ProjectID.Hex()] {
			keepT = append(keepT, t)
		}
	}
	return keepT, keepP
}
