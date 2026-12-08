// Package gtd — progress.go counts open and finished tasks per project for
// the sidebar progress bars.
package gtd

import taskmodel "iamhero.dev/internal/task/model"

// Progress is how far a project is: tasks still open against tasks
// finished. The working set only keeps tasks completed in the last week
// (completedWindow), so Done is "finished recently", not all-time; the bar
// reads as the share of the project's current work that was just done.
type Progress struct{ Open, Done int }

// ProjectProgress counts the working set per project ID (hex). Subtasks
// count like any task: they are real work too.
func (idx *Index) ProjectProgress() map[string]Progress {
	out := map[string]Progress{}
	for _, t := range idx.byID {
		id := t.ProjectID.Hex()
		p := out[id]
		if taskmodel.IsParked(t.Status) {
			continue // a someday idea is not current work (HERO-147)
		}
		if t.Status == taskmodel.StatusDone {
			p.Done++
		} else {
			p.Open++
		}
		out[id] = p
	}
	return out
}
