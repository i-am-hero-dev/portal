// Package model — plan_review.go defines data structures for the plan review
// workflow: reviewing, editing, and approving/rejecting LLM-generated plans.
package model

// PlanReviewData aggregates all data needed to render the plan review page:
// the stored plan, parent task details, and planning run metadata.
type PlanReviewData struct {
	StoredPlan  *StoredPlan  `json:"storedPlan"`
	ParentTask  TaskSummary  `json:"parentTask"`
	PlanningRun *PlanningRun `json:"planningRun"`
}

// SubtaskUpdate holds optional edits for a single subtask during review.
// Pointer fields indicate "don't change" when nil.
type SubtaskUpdate struct {
	Title       *string         `json:"title,omitempty"`
	Description *string         `json:"description,omitempty"`
	Complexity  *PlanComplexity `json:"complexity,omitempty"`
	DependsOn   *[]int          `json:"dependsOn,omitempty"`
}

// PlanApprovalResult holds the outcome of approving a plan — the created
// task keys, parent task key, and total subtask count.
type PlanApprovalResult struct {
	CreatedTaskKeys []string `json:"createdTaskKeys"`
	ParentTaskKey   string   `json:"parentTaskKey"`
	SubtaskCount    int      `json:"subtaskCount"`
}
