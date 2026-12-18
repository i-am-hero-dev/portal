// Package views — plan_review_props.go defines template data structs for
// the plan review page. Kept in a .go file per CLAUDE.md convention
// ("Go structs in .go files, not .templ files").
package views

// PlanReviewPageProps holds the data for the plan review page.
type PlanReviewPageProps struct {
	ParentTaskKey   string
	ParentTaskTitle string
	ParentTaskID    string
	PlanID          string
	PlanningRunID   string
	Subtasks        []PlanSubtaskProps
}

// PlanSubtaskProps holds display data for a single subtask in the review.
type PlanSubtaskProps struct {
	Order         int
	Title         string
	Description   string
	Complexity    string
	DependsOn     []int
	FileOwnership []string
	Rationale     string
}

// complexityColor returns the terminal chip colour class for a complexity badge
// (low = green, medium = yellow, high = red, anything else = neutral gray).
func complexityColor(c string) string {
	switch c {
	case "low":
		return "t-c-green"
	case "medium":
		return "t-c-yellow"
	case "high":
		return "t-s-red"
	default:
		return "t-c-gray"
	}
}
