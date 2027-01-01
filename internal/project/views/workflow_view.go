package views

import taskmodel "iamhero.dev/internal/task/model"

// What the workflow form says next to its Save button.
const (
	WorkflowUnsaved = "not saved yet"
	WorkflowSaved   = "Saved"
)

// WorkflowView is the workflow form: the statuses and moves as they stand in it,
// which are not the project's until Save.
type WorkflowView struct {
	ProjectID string
	Workflow  *taskmodel.StatusWorkflow
	// Error is why the last step was refused; Typed is the new status it refused.
	Error, Typed string
	// State is empty, WorkflowUnsaved or WorkflowSaved.
	State string
}
