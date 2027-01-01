package api

// PlanningTriggerResponse is the JSON body returned after triggering planning.
type PlanningTriggerResponse struct {
	PlanningRunID string `json:"planningRunID"`
	Status        string `json:"status"`
	WorkflowID    string `json:"workflowID"`
}

// PlanningStatusResponse is the JSON body for the planning status endpoint.
// Includes progress details from the Temporal query handler when available.
type PlanningStatusResponse struct {
	PlanningRunID string `json:"planningRunID"`
	Status        string `json:"status"`
	CurrentStep   string `json:"currentStep,omitempty"`
	Progress      int    `json:"progress,omitempty"`
	SubtaskCount  int    `json:"subtaskCount"`
	ErrorMessage  string `json:"errorMessage,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
	CompletedAt   string `json:"completedAt,omitempty"`
}
