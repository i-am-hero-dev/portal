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
}

// Watcher is told about task changes after they are stored. It must not
// fail the change: implementations log their own errors. Optional in every
// service that calls it (nil = nobody listens).
type Watcher interface {
	TaskChanged(ctx context.Context, c Change)
}
