package actor

import "context"

type ownerKey struct{}

// WithOwner records the person a request acts for when it is not a browser
// session: an API or MCP key belongs to the person who made it, even though
// the key is the actor. It is separate from WithPerson on purpose: Person
// drives "what is mine" views and stays empty for a key, while Owner answers
// "whose is what this request creates" and "whose things may it list".
func WithOwner(ctx context.Context, userID string) context.Context {
	if userID == "" {
		return ctx
	}
	return context.WithValue(ctx, ownerKey{}, userID)
}

// Owner returns the person behind the request: the signed-in person of a
// browser session, else the owner of the key that made the request, else "".
// Code that owns a person's own things (their keys, sessions, devices) filters
// by it; an empty answer means no person is known (a worker, an old key) and
// the caller falls back to the tenant, which before shared tenants was the
// person.
func Owner(ctx context.Context) string {
	if p := Person(ctx); p != "" {
		return p
	}
	id, _ := ctx.Value(ownerKey{}).(string)
	return id
}

// OwnerOr is Owner with a fallback for requests that name no person: callers
// pass the request's tenant, which was the person before shared tenants.
func OwnerOr(ctx context.Context, fallback string) string {
	if who := Owner(ctx); who != "" {
		return who
	}
	return fallback
}
