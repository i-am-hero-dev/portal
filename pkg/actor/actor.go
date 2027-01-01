// Package actor carries "who is doing this" through a request context.
//
// The tenant says whose data it is; the actor says who acted on it: the
// user in the browser, an AI agent calling the API with its token, or the
// system itself (cron, webhooks). Comments and history entries record the
// actor so the task timeline shows which changes an agent made.
package actor

import (
	"context"
	"strings"
)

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

// Explicit returns the actor set in ctx and whether one was set. Unlike
// FromContext it never falls back to a plain user: code that grants a
// privilege only to a person (an owner-only write) uses it, so a caller that
// forgot actor.Set is refused instead of being taken for the owner.
func Explicit(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(ctxKey{}).(Actor)
	return a, ok && a.Type.IsValid()
}

// KeyID is the actor id without its "#<session>" part: the token itself.
// A token used by several parallel sessions gets one actor id per session
// (claims are held per session); things owned by the token as a whole,
// such as its feedback reports or a run's claims, match on KeyID.
func (a Actor) KeyID() string {
	if i := strings.IndexByte(a.ID, '#'); i >= 0 {
		return a.ID[:i]
	}
	return a.ID
}

type personKey struct{}

// WithPerson records the signed-in person behind a browser request. It is
// not the actor: an API token's actor is the token, and a token belongs to a
// tenant, not to one person. Code that answers "what is mine" (the next
// actions view, the mine filter) reads the person; with none set (a token, a
// worker) nothing is "mine" and nothing is hidden as someone else's.
func WithPerson(ctx context.Context, userID string) context.Context {
	if userID == "" {
		return ctx
	}
	return context.WithValue(ctx, personKey{}, userID)
}

// WithoutPerson drops the person from ctx. A request authenticated by an API
// token is the token's, even when the browser also sent a session cookie that
// TenantInjection already read: the token decides the actor, so what it lists
// must not be filtered as that cookie's person.
func WithoutPerson(ctx context.Context) context.Context {
	return context.WithValue(ctx, personKey{}, "")
}

// Person returns the signed-in person's user id, "" when the request is not
// a browser session.
func Person(ctx context.Context) string {
	id, _ := ctx.Value(personKey{}).(string)
	return id
}
