// Package mcpserver — tools_comments.go lets get_task return a task's
// comments (HERO-172). Reviews and decisions live in comments, and planning
// agents must read them without claiming the task: my_messages needs a claim
// and returns only undelivered messages, so it is no reading tool.
package mcpserver

import (
	"context"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Limits on how many comments get_task returns. The default keeps a busy
// task's reply small; the cap bounds the reply size (bodies are up to 10 000
// characters each).
const (
	defaultCommentsLimit = 20
	maxCommentsLimit     = 100
)

// GetTaskIn is the get_task input: the task key plus the optional comments.
type GetTaskIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	// Comments asks for the task's comments (newest first). Off by default so
	// the common get_task stays small.
	Comments bool `json:"comments,omitempty" jsonschema:"true: also return the newest comments (author, type, time, body)"`
	// CommentsLimit caps how many comments come back.
	CommentsLimit int `json:"comments_limit,omitempty" jsonschema:"how many newest comments, default 20, max 100"`
}

// CommentView is one comment as get_task returns it.
type CommentView struct {
	ID string `json:"id"`
	// Type is note, progress, blocker, review, system or report.
	Type string `json:"type"`
	// By is the agent's name, or "you" for the owner (as in status_history).
	By string `json:"by"`
	// ByType is user, agent or system.
	ByType string `json:"by_type"`
	At     string `json:"at"`
	Body   string `json:"body"`
	// MergedFrom is the key of the task the comment was written on, when that
	// task was merged into this one.
	MergedFrom string `json:"merged_from,omitempty"`
	// Review is the structured review of a "review" comment (HERO-225).
	Review *ReviewView `json:"review,omitempty"`
}

// commentsLimit validates the requested limit (0 = default).
func commentsLimit(n int) (int, error) {
	switch {
	case n == 0:
		return defaultCommentsLimit, nil
	case n < 0 || n > maxCommentsLimit:
		return 0, errx.Validation("comments_limit must be between 1 and 100")
	}
	return n, nil
}

// taskComments returns the newest limit comments of the task, newest first.
// The comment storage filters by tenant, and the task itself was already
// loaded through the area-scoped task service, so no extra check is needed.
func (s *Server) taskComments(ctx context.Context, taskID string, limit int) ([]CommentView, error) {
	all, err := s.cfg.Comments.ListByTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	out := make([]CommentView, 0, min(limit, len(all)))
	// Storage returns oldest first; walk backwards for newest first.
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, commentView(all[i]))
	}
	return out, nil
}

// commentView maps a stored comment, filling the defaults of comments written
// before Type and AuthorType existed.
func commentView(c *taskmodel.Comment) CommentView {
	typ := c.Type
	if typ == "" {
		typ = taskmodel.CommentNote
	}
	byType := c.AuthorType
	if byType == "" {
		byType = "user"
	}
	by := c.AuthorName
	if by == "" {
		by = "you"
	}
	v := CommentView{
		ID: c.ID.Hex(), Type: typ, By: by, ByType: byType,
		At: c.CreatedAt.UTC().Format(time.RFC3339), Body: c.Body, MergedFrom: c.MergedFrom,
	}
	if c.Review != nil {
		rv := reviewView(v.ID, by, byType, c.CreatedAt, c.Review)
		v.Review = &rv
	}
	return v
}
