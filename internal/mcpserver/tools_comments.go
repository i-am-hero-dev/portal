// Package mcpserver — tools_comments.go lets get_task return a task's
// comments. Reviews and decisions live in comments, and planning
// agents must read them without claiming the task: my_messages needs a claim
// and returns only undelivered messages, so it is no reading tool.
package mcpserver

import (
	"slices"
	"time"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// CommentTaskIn is the comment_task input.
type CommentTaskIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	Body    string `json:"body" jsonschema:"markdown text, max 10000 characters"`
	Type    string `json:"type,omitempty" jsonschema:"note (default), progress, blocker, review, design (what you will build, before the code), or decision (your options and recommendation, or your answer to another model's)"`
}

// CommentOut is the comment_task result.
type CommentOut struct {
	Destinations []findingDestination `json:"destinations,omitempty"`
	CommentID    string               `json:"comment_id"`
	// Status and Note are set by report_progress ready_for_review: the
	// status the task ended in, and what was moved or why not.
	Status       string `json:"status,omitempty"`
	Note         string `json:"note,omitempty"`
	FollowUpTask string `json:"follow_up_task,omitempty"` // review_task: iamhero put the follow_ups there
}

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
	// View "brief" leaves the history out (tools_brief.go).
	View string `json:"view,omitempty" jsonschema:"brief: only what an agent that takes the task has to read (description, scenarios, open questions, the points of the newest review, the newest decisions, the spec review). Empty: the full task"`
	// Comments asks for the task's comments (newest first). Off by default so
	// the common get_task stays small.
	Comments bool `json:"comments,omitempty" jsonschema:"true: also return the newest comments (author, type, time, body)"`
	// CommentsLimit caps how many comments come back.
	CommentsLimit int `json:"comments_limit,omitempty" jsonschema:"how many newest comments, default 20, max 100"`
	// CommentsBefore pages back: a busy task has more than one answer holds.
	CommentsBefore string `json:"comments_before,omitempty" jsonschema:"the comments older than the one with this id: pass the id of the last comment you got while comments_older is not 0"`
	CommentsBy     string `json:"comments_by,omitempty" jsonschema:"people: only the comments that people wrote. Empty: all"`
}

// commentsByPeople leaves out what agents and iamhero wrote.
const commentsByPeople = "people"

// pick are the comments that the request asks for, the oldest first as they are stored.
func (in *GetTaskIn) pick(all []*taskmodel.Comment) ([]*taskmodel.Comment, error) {
	if !in.Comments && (in.CommentsBefore != "" || in.CommentsBy != "") {
		return nil, errx.Validation(`comments_before and comments_by need "comments": true`)
	}
	if in.CommentsBefore != "" {
		at := slices.IndexFunc(all, func(c *taskmodel.Comment) bool { return c.ID.Hex() == in.CommentsBefore })
		if at < 0 {
			return nil, errx.Validation("comments_before must be the id of a comment of this task")
		}
		all = all[:at]
	}
	switch in.CommentsBy {
	case "":
		return all, nil
	case commentsByPeople:
		return slices.DeleteFunc(slices.Clone(all), func(c *taskmodel.Comment) bool { return !c.ByPerson() }), nil
	}
	return nil, errx.Validation(`comments_by must be "people", or left out for all`)
}

// CommentView is one comment as get_task returns it.
type CommentView struct {
	ID string `json:"id"`
	// Type is note, progress, blocker, review, decision, design, system, command or report.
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
	// Review is the structured review of a "review" comment.
	Review *ReviewView `json:"review,omitempty"`
	// PreReads are of a "report" comment: who read the work before the hand-over.
	// [] means nobody did, a missing field that the report does not say.
	PreReads []taskmodel.PreRead `json:"pre_reads,omitzero"`
	// CoveredBy are of a "report" comment: the tasks that had the work when it was written.
	CoveredBy []taskmodel.CoveredBy `json:"covered_by,omitempty"`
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

// newestComments shows the newest limit comments of a task, newest first.
func newestComments(all []*taskmodel.Comment, limit int) []CommentView {
	out := make([]CommentView, 0, min(limit, len(all)))
	// Storage returns oldest first; walk backwards for newest first.
	for i := len(all) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, commentView(all[i]))
	}
	return out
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
	if c.Report != nil {
		v.PreReads, v.CoveredBy = c.Report.PreReads, c.Report.CoveredBy
	}
	return v
}
