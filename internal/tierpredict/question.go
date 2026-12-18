package tierpredict

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/task"
)

// recLimit is the longest recommended answer a question may carry; a proposal
// longer than this is refused when the answer is validated.
const recLimit = 1900

// recommendation words the split on one line: the question views do not keep
// line breaks, and a list that runs together cannot be read.
func recommendation(parts []Part) string {
	var rec strings.Builder
	fmt.Fprintf(&rec, "Create %d subtasks:", len(parts))
	for i, p := range parts {
		sep := " "
		if i > 0 {
			sep = "; "
		}
		fmt.Fprintf(&rec, "%s%s. %s [%s]", sep, p.ID, p.Title, p.Tier)
		if p.Covers != "" {
			rec.WriteString(": " + p.Covers)
		}
		if len(p.After) > 0 {
			rec.WriteString(" (after " + strings.Join(p.After, ", ") + ")")
		}
	}
	return rec.String()
}

// questionFor words the owner's question about a split proposal. The
// recommended answer lists the subtasks; accepting it creates them, any other
// answer leaves the task as it is. Every text here came from the model or the
// task, and the question views escape it like any question.
func questionFor(r *Run) task.QuestionInput {
	why := "No single tier fits this task, so it has no predicted tier. Accept the recommendation to create the subtasks, each with its own predicted tier; any other answer creates nothing and you set a tier by hand."
	if r.Reason != "" {
		why = r.Reason + " " + why
	}
	return task.QuestionInput{
		Text:        "This task mixes work of different tiers. Split it into subtasks?",
		Why:         why,
		Recommended: recommendation(r.Parts),
		Ref:         RefPrefix + r.Gen,
	}
}
