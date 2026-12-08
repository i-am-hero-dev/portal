// Package mcpserver — tools_review.go: review_task, the structured way for
// any agent to review work handed over (HERO-225), and the reviews get_task
// returns. A task can have many reviews (several reviewers, rounds after
// fixes); all of them stay, newest first.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// ReviewPointIO is one finding of a review.
type ReviewPointIO struct {
	Severity string `json:"severity" jsonschema:"blocker (the Done is not met), should (fix before done) or nit (optional)"`
	Where    string `json:"where,omitempty" jsonschema:"where you saw it: page and width, file:line, endpoint, command"`
	What     string `json:"what" jsonschema:"what is wrong, as you saw it"`
	Fix      string `json:"fix,omitempty" jsonschema:"the fix, if you know it"`
}

// ReviewIn is the review_task input.
type ReviewIn struct {
	TaskKey    string          `json:"task_key" jsonschema:"task key such as HERO-12"`
	Verdict    string          `json:"verdict" jsonschema:"ok (accepted, stays in review for the owner) or back (more work: the task goes back to in_progress)"`
	Summary    string          `json:"summary" jsonschema:"one sentence verdict, max 300 characters"`
	Points     []ReviewPointIO `json:"points,omitempty" jsonschema:"findings; back needs at least one"`
	Checked    []string        `json:"checked,omitempty" jsonschema:"what you checked and how: prod, browser widths and themes, tests, code"`
	NotChecked []string        `json:"not_checked,omitempty" jsonschema:"what you could not or did not check"`
}

// ReviewView is one review as get_task returns it.
type ReviewView struct {
	CommentID  string          `json:"comment_id"`
	By         string          `json:"by"`
	ByType     string          `json:"by_type"`
	At         string          `json:"at"`
	Verdict    string          `json:"verdict"`
	Summary    string          `json:"summary"`
	Points     []ReviewPointIO `json:"points,omitempty"`
	Checked    []string        `json:"checked,omitempty"`
	NotChecked []string        `json:"not_checked,omitempty"`
}

// maxReviews is how many reviews get_task returns (newest first).
const maxReviews = 20

func (s *Server) registerReviewTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "review_task",
		Description: "Post a review of work handed over for review: verdict ok or back, a one-line summary, findings " +
			"(severity blocker / should / nit, where, what, fix) and what you checked or did not. " +
			"A task keeps every review; get_task returns them under \"reviews\", newest first. " +
			"back also moves the task to in_progress so it gets fixed; ok leaves it in review for the owner. " +
			"See guide topic review.",
	}, s.reviewTask)
}

func (s *Server) reviewTask(ctx context.Context, _ *mcp.CallToolRequest, in ReviewIn) (*mcp.CallToolResult, CommentOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, CommentOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, CommentOut{}, err
	}
	r := &taskmodel.Review{Verdict: in.Verdict, Summary: in.Summary, Checked: in.Checked, NotChecked: in.NotChecked}
	for _, p := range in.Points {
		r.Points = append(r.Points, taskmodel.ReviewPoint{Severity: p.Severity, Where: p.Where, What: p.What, Fix: p.Fix})
	}
	c, err := s.cfg.Comments.CreateReview(ctx, t.ID.Hex(), r)
	if err != nil {
		return nil, CommentOut{}, err
	}
	out := CommentOut{CommentID: c.ID.Hex(), Status: t.Status}
	if r.Verdict == taskmodel.ReviewBack && t.Status == taskmodel.StatusReview {
		st := taskmodel.StatusInProgress
		if _, uerr := s.cfg.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{Status: &st}); uerr != nil {
			out.Note = "review saved; the task stays in review: " + uerr.Error()
		} else {
			out.Status, out.Note = st, "moved review → in_progress"
		}
	}
	return nil, out, nil
}

// taskReviews are the structured reviews of a task, newest first.
func (s *Server) taskReviews(ctx context.Context, taskID string) ([]ReviewView, error) {
	all, err := s.cfg.Comments.ListByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	var out []ReviewView
	for i := len(all) - 1; i >= 0 && len(out) < maxReviews; i-- {
		if c := all[i]; c.Review != nil {
			cv := commentView(c)
			out = append(out, reviewView(c.ID.Hex(), cv.By, cv.ByType, c.CreatedAt, c.Review))
		}
	}
	return out, nil
}

func reviewView(id, by, byType string, at time.Time, r *taskmodel.Review) ReviewView {
	v := ReviewView{
		CommentID: id, By: by, ByType: byType, At: at.UTC().Format(time.RFC3339),
		Verdict: r.Verdict, Summary: r.Summary, Checked: r.Checked, NotChecked: r.NotChecked,
	}
	for _, p := range r.Points {
		v.Points = append(v.Points, ReviewPointIO(p))
	}
	return v
}
