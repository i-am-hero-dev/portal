package release

import (
	"cmp"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// codexSession starts the session id of a Codex thread in an actor id.
const codexSession = "codex-"

// VerdictOf reads the verdict of a review comment of the task.
func VerdictOf(key string, c *taskmodel.Comment) Verdict {
	_, session, _ := strings.Cut(c.AuthorID, "#")
	by := c.Reviewer()
	if c.Review.Late { // a record beside another verdict answers nothing
		by = taskmodel.Reviewer{}
	}
	return Verdict{TaskKey: key, Codex: strings.HasPrefix(session, codexSession), SHA: cmp.Or(c.Review.SHA, c.Review.About), CommitOnly: c.Review.About != "", OK: c.Review.Verdict == taskmodel.ReviewOK, Unknown: c.Review.ReviewerUnknown, At: c.CreatedAt, By: by, TakesBack: c.Review.TakesBack, Report: c.Review.Report, Late: c.Review.Late}
}
