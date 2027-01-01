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
		if r.Tier == "" && len(r.Parts) > 0 && r.Note == "" {
			return noSingleTier
		}
		return "predicted by the model"
	case StateSkipped:
		return "not predicted: " + r.Note
	case StateDropped:
		if r.givenUp() {
			return "no prediction: " + r.Note + "; " + noMoreTries
		}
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

const noSingleTier = "no prediction: the task mixes work of several tiers and none of them holds back all of it"

// WhyNone says why a task that has no predicted tier got none from r, its
// newest run; "" when the run does not explain it.
func (r *Run) WhyNone() string {
	if r.State == StateApplied {
		return noSingleTier
	}
	return r.Text()
}

const noMoreTries = "it is tried again when the task's text or the tiers change"

// givenUp reports whether a failed run is not tried again for the same input.
func (r *Run) givenUp() bool { return r.Final || r.Tries >= maxRetries }
