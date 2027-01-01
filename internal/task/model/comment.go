// Package model provides task domain data structures.
package model

import (
	"bytes"
	"cmp"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

// Comment types: they let a timeline separate an
// agent's progress reports and blockers from ordinary notes.
const (
	CommentNote     = "note"
	CommentProgress = "progress"
	CommentBlocker  = "blocker"
	CommentReview   = "review"
	CommentSystem   = "system"
	// CommentDecision is what one model thinks about a decision: its options and
	// recommendation, or its answer to those of another model (see Position).
	CommentDecision = "decision"
	// CommentDesign is what an agent wants to build, written before the code: for a
	// change of shared state the actors, the writes and the orders that can go wrong.
	CommentDesign = "design"
	// CommentCommand is an instruction the owner gave the task's agent
	// session through the comment form: it was sent to the session's channel
	// and is kept on the task as the record of what was ordered. Only a
	// user actor writes one.
	CommentCommand = "command"
	// CommentTests is how the tests of a commit went. Only the system writes one.
	CommentTests = "tests"
)

// IsValidCommentType reports whether t is a known comment type.
func IsValidCommentType(t string) bool {
	switch t {
	case CommentNote, CommentProgress, CommentBlocker, CommentReview, CommentSystem, CommentDecision, CommentDesign, CommentReport, CommentCommand, CommentTests:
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
	MergedFrom string `bson:"mergedFrom,omitempty" json:"mergedFrom,omitempty"`
	// PublishedAt is the stored CreatedAt of a comment that DateByDecision dated.
	PublishedAt time.Time  `bson:"-" json:"-"`
	CreatedAt   time.Time  `bson:"createdAt"      json:"createdAt"`
	UpdatedAt   time.Time  `bson:"updatedAt"      json:"updatedAt"`
	DeletedAt   *time.Time `bson:"deletedAt,omitempty" json:"deletedAt,omitempty"`
}

// SortComments puts the oldest first. Two of the same millisecond go by their id, so that
// every read of a task has one order and a reader who pages through it misses none.
func SortComments(all []*Comment) {
	slices.SortFunc(all, func(a, b *Comment) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), bytes.Compare(a.ID[:], b.ID[:]))
	})
}

// ByPerson says whether a person wrote it. Old comments do not say who, they are a person's.
func (c *Comment) ByPerson() bool {
	return c.AuthorType == "" || c.AuthorType == string(actor.TypeUser)
}

// MaxCommentBodyLength is the maximum allowed length for a comment body.
const MaxCommentBodyLength = 10000
