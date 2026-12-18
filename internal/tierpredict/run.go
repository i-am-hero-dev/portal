package tierpredict

import "fmt"

// Text says in one plain sentence where the prediction stands, for the task's
// Tier block. Notes come from code (the rules, the validation), never from the
// model, so they are safe to show; templ escapes them anyway.
func (r *Run) Text() string {
	switch r.State {
	case StateRunning:
		return "the model is reading the task"
	case StateApplied:
		return "predicted by the model"
	case StateSkipped:
		return "not predicted: " + r.Note
	case StateDropped:
		return "no prediction: " + r.Note
	case StateDiscarded:
		return "the answer came too late and was not used: " + r.Note
	case StateProposed:
		return fmt.Sprintf("no single tier fits: a split into %d subtasks waits for your answer (%s)", len(r.Parts), r.QuestionID)
	case StateAccepting:
		return "creating the subtasks of the split"
	case StateAccepted:
		return fmt.Sprintf("split accepted: %d subtasks created", len(r.Children))
	case StateRefused:
		return "split refused: set a tier by hand"
	case StateSuperseded:
		return "replaced by a newer prediction"
	}
	return ""
}
