// Package views — planning_indicator_props.go contains Go helper functions
// for the PlanningIndicator templ component. Moved from the .templ file
// per convention ("Go structs/functions in .go files, not .templ files").
package views

// planningStatusColor returns the terminal chip classes for a planning status
// badge; running states pulse so it is clear the run is still in progress.
func planningStatusColor(status string) string {
	switch status {
	case "queued":
		return "t-c-gray animate-pulse"
	case "analyzing":
		return "t-c-blue animate-pulse"
	case "generating":
		return "t-c-teal animate-pulse"
	case "awaiting_approval":
		return "t-s-amber"
	case "approved":
		return "t-s-green"
	case "rejected", "failed":
		return "t-s-red"
	default:
		return "t-c-gray"
	}
}

// isTerminalStatus returns true if the status is a terminal planning state.
func isTerminalStatus(status string) bool {
	return status == "approved" || status == "rejected" || status == "failed"
}

// stepLabel returns a human-readable label for the current planning step.
func stepLabel(status string) string {
	switch status {
	case "queued":
		return "Queued"
	case "analyzing":
		return "Gathering context (step 1/3)"
	case "generating":
		return "Generating plan (step 2/3)"
	case "awaiting_approval":
		return "Ready for review"
	case "approved":
		return "Approved"
	case "rejected":
		return "Rejected"
	case "failed":
		return "Failed"
	default:
		return status
	}
}
