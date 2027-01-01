package task

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Change kinds a Watcher hears about.
const (
	ChangeComment    = "comment"
	ChangeAttachment = "attachment"
	ChangeLink       = "link"
	ChangeStatus     = "status"
	ChangeRelease    = "release"
	// ChangeAnswer: the owner answered question(s) of the task (Text holds
	// the lines to show the agent, SessionID the session that asked).
	ChangeAnswer = "answer"
	// ChangeReturned: a question of the task went back to the session that
	// asked it instead of the owner (Text and SessionID as for ChangeAnswer).
	ChangeReturned = "returned"
	// ChangeAssignee: the task got a new assignee (Task.AssigneeID is the new one).
	ChangeAssignee = "assignee"
)

// Change is something that happened to a task which the agent working on it
// should hear about (HERO-89): a comment, a file, a link, a status change or
// the claim taken away. The actor who made the change is in the ctx.
type Change struct {
	TaskID bson.ObjectID
	Kind   string
	// Text is a short human line: the comment body, the file name, the
	// link label. Status changes use From/To instead.
	Text     string
	From, To string
	// Holder is the claim as it was before the change, for a release (the
	// task no longer has a claim afterwards). Nil: use the task's claim.
	Holder *model.Claim
	// SessionID is the Claude Code session the change is meant for: the one
	// that asked an answered question. Empty: no preference, the claim
	// holder or the task's last session hears it.
	SessionID string
	// Task is the task as it stands after the change, set for the kinds a
	// person is notified about (comment, status, assignee) so a watcher does
	// not read it again. Nil for the other kinds.
	Task *model.Task
}

// Watcher is told about task changes after they are stored. It must not
// fail the change: implementations log their own errors. Optional in every
// service that calls it (nil = nobody listens).
type Watcher interface {
	TaskChanged(ctx context.Context, c Change)
}

// ReleaseNotices is a Watcher that can also tell a session for sure that iamhero released
// its claim, whoever has the task by then: the caller tries again after an error. The same
// id is stored once.
type ReleaseNotices interface {
	ClaimReleased(ctx context.Context, id bson.ObjectID, sessionID, text string) error
}

type quietKey struct{}

// WithoutNotice marks ctx so that changes made with it do not reach the
// Watcher. The owner's answer to a question is announced by its own change
// (ChangeAnswer) and also stored as a comment; without this mark the comment
// would send the same text to the agent a second time.
func WithoutNotice(ctx context.Context) context.Context {
	return context.WithValue(ctx, quietKey{}, true)
}

// NoticeSuppressed reports whether ctx came from WithoutNotice.
func NoticeSuppressed(ctx context.Context) bool {
	v, _ := ctx.Value(quietKey{}).(bool)
	return v
}
