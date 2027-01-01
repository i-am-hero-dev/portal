package filing

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Limits of a question's reason and of what the asker tried, in characters.
const (
	maxWhy   = 1000
	maxTried = 300
)

// Title of the task of a defect or an idea.
func Title(r *model.Round, fd *model.Finding) string {
	what := "QA"
	if fd.Kind == model.KindBeyond {
		what = "QA idea"
	}
	return cut(fmt.Sprintf("%s %s: %s", what, r.EpicKey, fd.Issue), 200)
}

// Description of the task: who, what was done, which line of the contract, what was seen
// and the evidence. All of it is text of a model and is rendered as any task text.
func Description(r *model.Round, fd *model.Finding, base string) string {
	var b strings.Builder
	seen := "Found by"
	if !r.Found(fd.Key) {
		seen = "Still open in"
	}
	fmt.Fprintf(&b, "%s QA round %d of [%s](%s/t/%s), the walk of the running app at `%s`.\n\n", seen, r.Number, r.EpicKey, base, r.EpicKey, short(r.SHA))
	fmt.Fprintf(&b, "- **Role:** %s\n- **Step:** %s\n- **Contract line:** %s\n\n", fd.Role, fd.Step, fd.Item)
	fmt.Fprintf(&b, "**What**\n\n%s\n\n**Evidence**\n\n%s\n", fd.What, fd.Evidence)
	return b.String()
}

// Question is the owner question of a gap, with the id after the epic's last one.
func Question(r *model.Round, fd *model.Finding, n int, at time.Time) *taskmodel.Question {
	why := "Contract line " + fd.Item + ": " + fd.What
	if !r.Found(fd.Key) { // an earlier round found it: what this one saw is the news
		why = "Contract line " + fd.Item + ", seen again: " + fd.Evidence + " First seen: " + fd.What
	}
	return &taskmodel.Question{
		ID:          fmt.Sprintf("Q%d", n),
		Text:        taskmodel.CleanQuestionText(fd.Question),
		Recommended: taskmodel.CleanQuestionText(fd.Proposal),
		Why:         cut(taskmodel.CleanQuestionText(why), maxWhy),
		Tried:       cut(taskmodel.CleanQuestionText(fmt.Sprintf("QA round %d, as %s: %s. %s", r.Number, fd.Role, fd.Step, fd.Evidence)), maxTried),
		AskedBy:     "epic QA",
		AskedAt:     at,
		Gap:         fd.Key,
	}
}

// cut keeps at most n characters, never inside one.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

func short(sha string) string { return sha[:min(8, len(sha))] }
