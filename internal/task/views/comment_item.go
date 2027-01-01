// Package views — comment_item.go is the comment view model.
package views

import (
	"time"

	"iamhero.dev/internal/task/model"
)

// CommentItem represents a comment for display in templates.
type CommentItem struct {
	ID       string
	TaskID   string
	AuthorID string
	// Author is the display name: the agent/token name, "you" for the
	// reader, or the name of another person. Never the raw id (it means nothing to a person).
	Author   string
	IsAgent  bool
	Type     string // note, progress, blocker, review, decision, design, system
	Body     string
	BodyHTML string // pre-rendered HTML (from markdown)
	// ReportSummary is set for report comments: the list shows only this
	// line (the full report is the card above).
	ReportSummary string
	CreatedAt     time.Time
	TimeAgo       string // human-readable relative time (shown on hover)
	// At is the absolute time: "18:12" today, "Nov 25 18:12" this year,
	// "2025-11-25" before.
	At string
	// MergedFrom is the key of the duplicate this comment came from when
	// that task was merged into this one; empty for the task's own comments.
	MergedFrom string
}

// FromCommentModel converts a comment model to a template-friendly CommentItem.
func FromCommentModel(c *model.Comment, reader Reader) CommentItem {
	return CommentItem{
		ID:            c.ID.Hex(),
		TaskID:        c.TaskID.Hex(),
		AuthorID:      c.AuthorID,
		Author:        reader.author(c),
		IsAgent:       c.AuthorType == "agent",
		Type:          c.Type,
		Body:          c.Body,
		ReportSummary: reportSummary(c),
		CreatedAt:     c.CreatedAt,
		TimeAgo:       FormatTimeAgo(c.CreatedAt),
		At:            clock(c.CreatedAt),
		MergedFrom:    c.MergedFrom,
	}
}

// FromCommentModels converts a slice of comment models to CommentItems.
func FromCommentModels(comments []*model.Comment, reader Reader) []CommentItem {
	items := make([]CommentItem, len(comments))
	for i, c := range comments {
		items[i] = FromCommentModel(c, reader)
	}
	return items
}
