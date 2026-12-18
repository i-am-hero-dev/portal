package agentmsg

import (
	"context"
	"errors"
	"regexp"
)

// ErrDuplicateReply is what the storage returns when an answer with the
// same (tenant, session, reply id) is already stored: the post is a retry.
var ErrDuplicateReply = errors.New("agentmsg: reply with this reply_id already stored")

// replyIDRule limits a client-made reply id to a short token, so it is a
// safe index value and cannot carry text.
var replyIDRule = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidReplyID reports whether id may be used as an idempotency key.
func ValidReplyID(id string) bool { return replyIDRule.MatchString(id) }

type replyIDKey struct{}

// WithReplyID carries the idempotency key of the answer being stored down
// to the storage's Insert, which writes it onto the message. It goes in the
// context because the insert happens inside ReplyFromSession, so the key is
// stored in the same write as the message and the unique index can refuse a
// second one atomically.
func WithReplyID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, replyIDKey{}, id)
}

// ReplyIDFrom returns the key set by WithReplyID, or "".
func ReplyIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(replyIDKey{}).(string)
	return id
}
