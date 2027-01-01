package proto

import "iamhero.dev/internal/runner/model"

// Start is a session in a given folder of the machine, with a given first
// prompt (a scheduled message that found no live session): hands-on, or
// hosted by the runner. A resumed run uses only the folder. Without one the
// session works in the task's own copy of the run's repos.
type Start struct {
	Folder string `json:"folder,omitempty"`
	Prompt string `json:"prompt,omitempty"`
}

// InFolder: the session works in a folder a person chose, not in one the runner
// made for the task.
func (r *Run) InFolder() bool { return r.Start != nil && r.Start.Folder != "" }

// StartOf is r's start as the runner sees it, nil when it has none.
func StartOf(r *model.Run) *Start {
	if r.Start == nil {
		return nil
	}
	return &Start{Folder: r.Start.Folder, Prompt: r.Start.Prompt}
}
