// Package model provides task domain data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Comment types, as in gandalf's todo: they let a timeline separate an
// agent's progress reports and blockers from ordinary notes.
const (
	CommentNote     = "note"
	CommentProgress = "progress"
	CommentBlocker  = "blocker"
	CommentReview   = "review"
	CommentSystem   = "system"
	// CommentCommand is an instruction the owner gave the task's agent
	// session through the comment form: it was sent to the session's channel
	// and is kept on the task as the record of what was ordered. Only a
	// user actor writes one.
	CommentCommand = "command"
)

// IsValidCommentType reports whether t is a known comment type.
func IsValidCommentType(t string) bool {
	switch t {
	case CommentNote, CommentProgress, CommentBlocker, CommentReview, CommentSystem, CommentReport, CommentCommand:
		return true
	}
	return false
}

// Comment represents a user or agent comment on a task.
// Stored in a separate "task_comments" collection rather than embedded in the
// task document because comments are unbounded and would cause write amplification.
type Comment struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID string        `bson:"tenantID"      json:"tenantID"`
	TaskID   bson.ObjectID `bson:"taskID"         json:"taskID"`
	AuthorID string        `bson:"authorID"       json:"authorID"`
	// AuthorType is user, agent or system (see pkg/actor). Empty on comments
	// written before the field existed — read those as "user".
	AuthorType string `bson:"authorType,omitempty" json:"authorType,omitempty"`
	// AuthorName is the display name of an agent author; empty for users.
	AuthorName string `bson:"authorName,omitempty" json:"authorName,omitempty"`
	// Type is one of the Comment* constants; empty on old comments ("note").
	Type string `bson:"type,omitempty" json:"type,omitempty"`
	Body string `bson:"body"           json:"body"` // raw markdown
	// Report is set on comments of type "report" (see report.go); Body then
	// holds the same report as markdown.
	Report *Report `bson:"report,omitempty" json:"report,omitempty"`
	// Review is set on comments of type "review" (see review.go).
	Review *Review `bson:"review,omitempty" json:"review,omitempty"`
	// MergedFrom is the key of the task this comment was written on, set
	// when that task was merged into this one (it keeps the first origin
	// across chained merges). Empty for the task's own comments.
	MergedFrom string     `bson:"mergedFrom,omitempty" json:"mergedFrom,omitempty"`
	CreatedAt  time.Time  `bson:"createdAt"      json:"createdAt"`
	UpdatedAt  time.Time  `bson:"updatedAt"      json:"updatedAt"`
	DeletedAt  *time.Time `bson:"deletedAt,omitempty" json:"deletedAt,omitempty"`
}

// MaxCommentBodyLength is the maximum allowed length for a comment body.
const MaxCommentBodyLength = 10000
