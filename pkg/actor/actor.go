// Package actor carries "who is doing this" through a request context.
//
// The tenant says whose data it is; the actor says who acted on it: the
// user in the browser, an AI agent calling the API with its token, or the
// system itself (cron, webhooks). Comments and history entries record the
// actor so the task timeline shows which changes an agent made.
package actor

import "context"

// Type is the kind of actor.
type Type string

const (
	// TypeUser is a person using the web UI or their own token.
	TypeUser Type = "user"
	// TypeAgent is an AI agent authenticated with an agent token.
	TypeAgent Type = "agent"
	// TypeSystem is background work: schedules, webhooks, workflows.
	TypeSystem Type = "system"
)

// IsValid reports whether t is a known actor type.
func (t Type) IsValid() bool {
	return t == TypeUser || t == TypeAgent || t == TypeSystem
}

// Actor identifies who performed an action.
type Actor struct {
	ID   string // user ID, token ID or system component name
	Type Type
	Name string // display name, e.g. the agent's name; may be empty
}

type ctxKey struct{}

// Set stores the actor in the context.
func Set(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, ctxKey{}, a)
}

// FromContext returns the actor in ctx. When none was set it falls back to
// the given user ID as a plain user — the case for session-authenticated
// web requests, where the tenant is the signed-in user.
func FromContext(ctx context.Context, fallbackUserID string) Actor {
	if a, ok := ctx.Value(ctxKey{}).(Actor); ok && a.Type.IsValid() {
		return a
	}
	return Actor{ID: fallbackUserID, Type: TypeUser}
}
