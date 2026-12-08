package api

// PlanReviewResponse is the JSON response for the plan review endpoint.
type PlanReviewResponse struct {
	ParentTask    PlanTaskResponse  `json:"parentTask"`
	Subtasks      []SubtaskResponse `json:"subtasks"`
	Status        string            `json:"status"`
	PlanningRunID string            `json:"planningRunID"`
	PlanID        string            `json:"planID"`
}

// PlanTaskResponse is a lightweight task projection for plan review.
type PlanTaskResponse struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
}

// SubtaskResponse is a single subtask in the plan review.
type SubtaskResponse struct {
	Order         int      `json:"order"`
	Title         string   `json:"title"`
	Description   string   `json:"description"`
	Complexity    string   `json:"complexity"`
	DependsOn     []int    `json:"dependsOn"`
	FileOwnership []string `json:"fileOwnership"`
	Rationale     string   `json:"rationale"`
}

// PlanApprovalResponse is the JSON response after plan approval.
type PlanApprovalResponse struct {
	CreatedTaskKeys []string `json:"createdTaskKeys"`
	ParentTaskKey   string   `json:"parentTaskKey"`
	SubtaskCount    int      `json:"subtaskCount"`
}

// PlanMutationResponse is the standard JSON response for plan mutation
// endpoints (update, remove, add subtask, reject). Replaces fiber.Map.
type PlanMutationResponse struct {
	OK bool `json:"ok"`
}
