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
	ErrTokenNotFound = errx.NotFound("api token not found")
	// ErrAlreadyRevoked: the token is the person's own and was revoked before, as
	// a rule in another tab. An unknown token is ErrTokenNotFound.
	ErrAlreadyRevoked = errx.NotFound("that token was already revoked")
	// ErrMemberKeyGone: the key is another member's in this tenant and was
	// revoked before, in another tab or by the member. Any other key is
	// ErrTokenNotFound: it may still work in another tenant.
	ErrMemberKeyGone     = errx.NotFound("that key was already revoked")
	ErrNameRequired      = errx.Validation("token name is required")
	ErrNameTooLong       = errx.Validation("token name must be 100 characters or less")
	ErrInvalidScope      = errx.Validation("invalid scope: must be tasks:read, tasks:write or releases:write; the others come with a role")
	ErrInvalidRole       = errx.Validation("invalid role: must be project_manager, dispatcher, technical_lead or executor")
	ErrRoleAndScopes     = errx.Validation("a role brings its own scopes: send a role or scopes, not both")
	ErrManagerNeedsAll   = errx.Validation("a project manager key works in every area: choose all areas")
	ErrScopeRequired     = errx.Validation("at least one scope is required")
	ErrReleasesNeedWrite = errx.Validation("a token that decides releases must also be allowed to change tasks: tick \"change\"")
	ErrInvalidActorType  = errx.Validation("invalid actor type: must be user or agent")
	ErrInvalidToken      = errx.Unauthorized("invalid or revoked api token")
	ErrInvalidArea       = errx.Validation("area names must be 1 to 60 characters, at most 20 areas")
)

// CreateInput holds the data for a new token.
type CreateInput struct {
	Name      string
	Scopes    []string
	ActorType string // "user" (default) or "agent"
	// Role is a model.KeyRole that a key can have; it stands in place of Scopes.
	Role string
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
// longer run gets a new one through the heartbeat reply. While a run waits for the
// reset of a usage limit it is counted from the last heartbeat, see ExtendRun.
const RunTokenTTL = 24 * time.Hour

// RunTokenInput names the run a token is minted for.
type RunTokenInput struct {
	// UserID is the run's owner: the agent reaches what they own, no more.
	UserID                                      string
	TenantID, RunID, TaskID, TaskKey, ProjectID string
	// Projects is the task's run scope (HERO-286), copied onto the token.
	Projects []model.RunProject
	// ReviewKeys make it the token of an epic review: it reads the task tree and
	// judges these subtasks, and can do nothing else.
	ReviewKeys []string
	// ReviewID is the one review in progress that its verdict answers; "" for the
	// review of an epic, which answers none.
	ReviewID string
	// ReviewSession is the session id that verdict is given under.
	ReviewSession string
	// Answers: the run answers a decision comment of its task. It may write
	// decision comments there and gives no verdict.
	Answers bool
	// Reads: the run reads the text of its task before anybody works on it. It
	// answers that one reading (ReviewID) and gives no verdict.
	Reads bool
}

// OrchestratorTokenInput describes the token of a run that orchestrates one
// project. It names no task.
type OrchestratorTokenInput struct {
	// UserID is the run's owner: the agent reaches what they own, no more.
	UserID                                 string
	TenantID, RunID, ProjectID, ProjectKey string
}

// Service manages tokens for the signed-in user and authenticates requests.
type Service interface {
	// Create returns the stored token and the plain value (shown once).
	Create(ctx context.Context, input *CreateInput) (*model.Token, string, error)
	// List returns the user's tokens that are not revoked.
	List(ctx context.Context) ([]*model.Token, error)
	// CountOfPerson counts the person's active tokens in all their tenants.
	CountOfPerson(ctx context.Context) (int64, error)
	// ListRevoked returns the revoked tokens (HERO-245: only when asked).
	ListRevoked(ctx context.Context) ([]*model.Token, error)
	// CountRevoked counts them without loading them.
	CountRevoked(ctx context.Context) (int, error)
	// Revoke revokes one of the person's tokens; ErrAlreadyRevoked when it is
	// among the revoked ones, ErrTokenNotFound when it is not theirs to see.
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
	// CountActiveOfPerson counts the non-revoked tokens of the person behind ctx in
	// all their tenants: the plan's cap is per person.
	CountActiveOfPerson(ctx context.Context) (int64, error)
	// FindRevoked lists the tenant's revoked tokens (run and assistant tokens excluded).
	FindRevoked(ctx context.Context) ([]*model.Token, error)
	// CountRevoked counts what FindRevoked lists.
	CountRevoked(ctx context.Context) (int, error)
	// FindActiveByHash looks a token up across tenants by its hash.
	FindActiveByHash(ctx context.Context, hash string) (*model.Token, error)
	// Revoke marks a token of the current tenant as revoked.
	Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error
	// IsRevoked tells whether id is a revoked token of the person in the current
	// tenant, of any kind: also those FindRevoked leaves out.
	IsRevoked(ctx context.Context, id bson.ObjectID) (bool, error)
	// FindActiveOfOthers lists the tenant's active keys made by members other than
	// me; run and assistant keys are left out. The caller checks who may ask.
	FindActiveOfOthers(ctx context.Context, me string) ([]*model.Token, error)
	// RevokeOfOther revokes one key FindActiveOfOthers lists.
	RevokeOfOther(ctx context.Context, id bson.ObjectID, me string, at time.Time) error
	// IsRevokedOfOther tells whether id is a revoked key that FindActiveOfOthers
	// would list if it were active.
	IsRevokedOfOther(ctx context.Context, id bson.ObjectID, me string) (bool, error)
	// TouchLastUsed records usage (time and client IP, HERO-266); callers
	// treat failures as non-fatal.
	TouchLastUsed(ctx context.Context, id bson.ObjectID, at time.Time, ip string) error
	// Rotate applies r atomically to the open record holding r.OldRefreshHash
	// (unexpired, same client); ErrTokenNotFound if there is none.
	Rotate(ctx context.Context, r *Rotation) error
	// RevokeStale revokes the person's hand-held tokens (not run tokens)
	// unused since before, and returns how many.
	RevokeStale(ctx context.Context, before, at time.Time) (int, error)
	// RevokeRun marks the run's tokens issued up to at revoked (tenant given explicitly:
	// called from the run service and the waiter, not a session).
	RevokeRun(ctx context.Context, tenantID, runID string, at time.Time) error
	// ExtendRun moves the end of the run's live tokens to until, never closer.
	ExtendRun(ctx context.Context, tenantID, runID string, now, until time.Time) error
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
