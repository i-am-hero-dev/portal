// Package apitoken provides personal API tokens.
//
// A token lets a script or an AI agent call the JSON API and the MCP endpoint
// without a browser session. Each token belongs to one user (tenant), carries
// scopes (read and/or write) and an actor type: "agent" tokens make the
// timeline show that an agent, not the user, made a change.
//
// Only a SHA-256 hash of the token is stored; the plain value is shown once
// at creation and cannot be recovered.
package apitoken

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrTokenNotFound    = errx.NotFound("api token not found")
	ErrNameRequired     = errx.Validation("token name is required")
	ErrNameTooLong      = errx.Validation("token name must be 100 characters or less")
	ErrInvalidScope     = errx.Validation("invalid scope: must be tasks:read or tasks:write")
	ErrScopeRequired    = errx.Validation("at least one scope is required")
	ErrInvalidActorType = errx.Validation("invalid actor type: must be user or agent")
	ErrInvalidToken     = errx.Unauthorized("invalid or revoked api token")
	ErrInvalidArea      = errx.Validation("area names must be 1 to 60 characters, at most 20 areas")
)

// CreateInput holds the data for a new token.
type CreateInput struct {
	Name      string
	Scopes    []string
	ActorType string // "user" (default) or "agent"
	// Areas limits the token to these project areas; empty = all.
	Areas []string
	// System marks a token the hub mints for its own use (the assistant's
	// per-turn token, revoked after the turn). It does not count against the
	// plan's token limits: those cap what a person creates by hand.
	System bool
	// Purpose marks what the hub minted the token for (PurposeAssistant, PurposeComputer).
	// Owner-only tools refuse an assistant token by this field (HERO-327).
	Purpose string
}

// OAuth token lifetimes (HERO-266). The access value lives AccessTTL; the
// refresh token RefreshTTL from its last use (each refresh rotates both).
const (
	AccessTTL  = 30 * 24 * time.Hour
	RefreshTTL = 90 * 24 * time.Hour
)

// ErrInvalidRefresh: the refresh token is unknown, used, expired, revoked
// or belongs to another client.
var ErrInvalidRefresh = errx.Validation("invalid refresh token")

// OAuthGrant is what the OAuth token endpoint hands out.
type OAuthGrant struct {
	Access, Refresh string
	AccessExpires   time.Time
}

// Rotation is a refresh: the old refresh hash and the new values to store.
type Rotation struct {
	OldRefreshHash, ClientID           string
	Hash, RefreshHash, Prefix          string
	AccessExpires, RefreshExpires, Now time.Time
}

// StaleAfter: a token unused this long counts as stale on the tokens page
// and is what "revoke unused" removes (HERO-266).
const StaleAfter = 30 * 24 * time.Hour

// RunTokenTTL is how long a run token lives at most (owner, 2026-11-30); a
// longer run gets a new one through the heartbeat reply.
const RunTokenTTL = 24 * time.Hour

// RunTokenInput names the run a token is minted for.
type RunTokenInput struct {
	TenantID, RunID, TaskID, TaskKey, ProjectID string
	// Projects is the task's run scope (HERO-286), copied onto the token.
	Projects []model.RunProject
}

// Service manages tokens for the signed-in user and authenticates requests.
type Service interface {
	// Create returns the stored token and the plain value (shown once).
	Create(ctx context.Context, input *CreateInput) (*model.Token, string, error)
	// List returns the user's tokens that are not revoked.
	List(ctx context.Context) ([]*model.Token, error)
	// ListRevoked returns the revoked tokens (HERO-245: only when asked).
	ListRevoked(ctx context.Context) ([]*model.Token, error)
	// CountRevoked counts them without loading them.
	CountRevoked(ctx context.Context) (int, error)
	Revoke(ctx context.Context, id string) error
	// RevokeStale revokes the tokens nobody used for StaleAfter (HERO-266).
	RevokeStale(ctx context.Context) (int, error)
	// Authenticate resolves a plain token to its stored record. Works without
	// a tenant in ctx — the token itself identifies the tenant.
	Authenticate(ctx context.Context, plain string) (*model.Token, error)
	// CreateOAuth makes an expiring token with a refresh token for an OAuth
	// client (the token endpoint); in as for Create.
	CreateOAuth(ctx context.Context, in *CreateInput, clientID string) (*OAuthGrant, error)
	// Refresh rotates an OAuth token: new access and refresh values on the
	// same record; the old refresh value stops working.
	Refresh(ctx context.Context, refreshPlain, clientID string) (*OAuthGrant, error)
	// MintRun makes a task-scoped token for one agent run (HERO-165).
	MintRun(ctx context.Context, in *RunTokenInput) (plain string, expires time.Time, err error)
	// RevokeRun revokes every token of the run (run end, cancel).
	RevokeRun(ctx context.Context, tenantID, runID string) error
}

// Storage persists tokens.
type Storage interface {
	Create(ctx context.Context, t *model.Token) error
	// FindByTenant lists the current tenant's tokens, newest first.
	FindByTenant(ctx context.Context) ([]*model.Token, error)
	// FindActive lists the tenant's non-revoked tokens, newest first.
	FindActive(ctx context.Context) ([]*model.Token, error)
	// FindRevoked lists the tenant's revoked tokens (run and assistant tokens excluded).
	FindRevoked(ctx context.Context) ([]*model.Token, error)
	// CountRevoked counts what FindRevoked lists.
	CountRevoked(ctx context.Context) (int, error)
	// FindActiveByHash looks a token up across tenants by its hash.
	FindActiveByHash(ctx context.Context, hash string) (*model.Token, error)
	// Revoke marks a token of the current tenant as revoked.
	Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error
	// TouchLastUsed records usage (time and client IP, HERO-266); callers
	// treat failures as non-fatal.
	TouchLastUsed(ctx context.Context, id bson.ObjectID, at time.Time, ip string) error
	// Rotate applies r atomically to the open record holding r.OldRefreshHash
	// (unexpired, same client); ErrTokenNotFound if there is none.
	Rotate(ctx context.Context, r *Rotation) error
	// RevokeStale revokes the tenant's hand-held tokens (not run tokens)
	// unused since before, and returns how many.
	RevokeStale(ctx context.Context, before, at time.Time) (int, error)
	// RevokeRun marks the run's tokens issued up to at revoked (tenant given explicitly:
	// called from the run service and the waiter, not a session).
	RevokeRun(ctx context.Context, tenantID, runID string, at time.Time) error
	EnsureIndexes(ctx context.Context) error
}

// RunTokenName is the name of an agent run's token, which is also how its
// claims show ("Run HERO-12"): the hub releases a claim by that name when
// the run is over (HERO-288).
func RunTokenName(taskKey string) string { return "Run " + taskKey }

// AssistantTokenName names the per-turn token of the in-app Task Assistant.
// It is a label for the tokens page only: owner-only tools recognise the
// assistant by the token's Purpose, never by this name.
const AssistantTokenName = "Assistant"

// PurposeAssistant is the Token.Purpose of the Task Assistant's per-turn token.
const PurposeAssistant = "assistant"

// PurposeComputer is the Token.Purpose of the token a computer gets from
// `iamhero login`. Such tokens are listed and revoked in the Computers card of the Access page,
// not on the API tokens page.
const PurposeComputer = "computer"
