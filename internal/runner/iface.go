// Package runner registers the owner's machines that run iamhero tasks with
// an agent (HERO-152, HERO-156).
//
// A machine pairs once: `iamhero connect` asks the hub for a short
// code, the owner approves the code on Settings → Runners, and the machine
// collects a runner token with a secret only it holds. The runner token is
// not an API token: it is accepted only on /api/runner/v1/ and resolves the
// tenant itself, so a leaked runner token cannot read or change tasks
// through /api/v1 or /mcp (HERO-153: the runner talks only to the hub).
package runner

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrNotFound      = errx.NotFound("runner not found")
	ErrInvalidToken  = errx.Unauthorized("invalid or revoked runner token")
	ErrPairNotFound  = errx.NotFound("pairing code not found or expired")
	ErrPairDecided   = errx.Conflict("this pairing code was already decided")
	ErrBadName       = errx.Validation("runner name must be 1 to 63 characters: a-z, 0-9 and dashes")
	ErrBadStatusText = errx.Validation("runner status has a field that is too long or too many doctor lines")
)

// ErrStillLive: some runs could not be ended; try again.
var ErrStillLive = errors.New("some runs could not be ended")

// ErrRateLimited is too many pairing attempts; handlers answer 429 (errx
// has no kind for it).
var ErrRateLimited = errors.New("too many attempts, wait a few minutes")

// Started is what a machine gets when it asks to pair.
type Started struct {
	Code   string
	Secret string
}

// Poll is what a machine learns when it polls its pairing.
type Poll struct {
	State string // model.PairPending / PairApproved / PairDenied
	// Token is set once, on the approved poll that collects it.
	Token  string
	Runner *model.Runner
}

// Service is the runner registry: pairing, listing, revoking and
// authenticating runner tokens.
type Service interface {
	// StartPairing opens a pairing for a machine. ip is the caller's address
	// (rate limit + shown to the owner).
	StartPairing(ctx context.Context, name, host, ip string) (*Started, error)
	// PollPairing is called by the machine with its secret. The approved
	// poll creates the runner and returns its token exactly once.
	PollPairing(ctx context.Context, secret string) (*Poll, error)
	// MintRunner creates a runner for the tenant in ctx and returns its
	// token once; used when one `iamhero login` sets up the whole machine.
	MintRunner(ctx context.Context, name, host string) (string, *model.Runner, error)
	// Pending shows the owner what is asking (needs a tenant in ctx only
	// for the rate limit key).
	Pending(ctx context.Context, code string) (*model.Pairing, error)
	// Decide approves or denies a code for the tenant in ctx.
	Decide(ctx context.Context, code string, approve bool) error
	// List returns the runners that are not revoked.
	List(ctx context.Context) ([]*model.Runner, error)
	// ListRevoked returns the revoked runners (HERO-245: only when asked).
	ListRevoked(ctx context.Context) ([]*model.Runner, error)
	// CountRevoked counts them without loading them.
	CountRevoked(ctx context.Context) (int, error)
	Revoke(ctx context.Context, id string) error
	// Authenticate resolves a runner token; works without a tenant in ctx.
	Authenticate(ctx context.Context, plain string) (*model.Runner, error)
	// Hello records that the runner is alive and what it reported.
	Hello(ctx context.Context, r *model.Runner, st *model.Status) error
	// TakeRemove hands the runner its queued folder removals (HERO-178).
	TakeRemove(ctx context.Context, r *model.Runner) ([]model.RemoveRequest, error)
	// RequestRemove queues the removal of a folder the runner reported.
	RequestRemove(ctx context.Context, runnerID, path string, discard bool) error
	// RequestDefault asks the runner to make a profile it reported its
	// default login; the runner applies it with its next hello.
	RequestDefault(ctx context.Context, runnerID, profile string) error
	// SetSeat makes the machine the computer the signed-in person works at.
	SetSeat(ctx context.Context, runnerID string) error
}

// Storage persists runners in MongoDB.
type Storage interface {
	Create(ctx context.Context, r *model.Runner) error
	// FindByTenant lists the tenant's runners, revoked included, newest first.
	FindByTenant(ctx context.Context) ([]*model.Runner, error)
	// FindActive lists the tenant's runners that are not revoked.
	FindActive(ctx context.Context) ([]*model.Runner, error)
	// CountActiveOfPerson counts the non-revoked runners of the person behind ctx
	// in all their tenants: the plan's cap is per person.
	CountActiveOfPerson(ctx context.Context) (int64, error)
	// FindRevoked lists the tenant's revoked runners (HERO-245: only when asked).
	FindRevoked(ctx context.Context) ([]*model.Runner, error)
	// CountRevoked counts them without loading them.
	CountRevoked(ctx context.Context) (int, error)
	// FindActiveByHash looks a runner up across tenants by its token hash.
	FindActiveByHash(ctx context.Context, hash string) (*model.Runner, error)
	// Revoke marks a runner of the tenant in ctx revoked.
	Revoke(ctx context.Context, id bson.ObjectID, at time.Time) error
	// Touch stores the status and last-seen time of a runner by id (called
	// with runner auth, the id comes from the authenticated token).
	Touch(ctx context.Context, id bson.ObjectID, st *model.Status, at time.Time) error
	// IsActive says whether a runner is not revoked (re-checked while a
	// lease long-polls, HERO-156 review).
	IsActive(ctx context.Context, id bson.ObjectID) (bool, error)
	// RequestRemove queues a folder removal for the session tenant's runner. last
	// is the time of the newest result known for the folder.
	RequestRemove(ctx context.Context, id bson.ObjectID, req model.RemoveRequest, last time.Time) error
	// EndRemove forgets requests that the runner has answered (runner auth).
	EndRemove(ctx context.Context, id bson.ObjectID, answered []model.RemoveAsk) error
	// TakeRemove returns and clears a runner's queued removals (runner auth).
	TakeRemove(ctx context.Context, id bson.ObjectID) ([]model.RemoveRequest, error)
	// RequestDefault stores the owner's default-login request on a runner of
	// the session tenant (the last request wins).
	RequestDefault(ctx context.Context, id bson.ObjectID, profile string) error
	// SetSeat moves person to an active runner of the tenant.
	SetSeat(ctx context.Context, id bson.ObjectID, person string) error
	// FinishDefault stores the runner's answer to the waiting request and
	// drops the request (runner auth); false when none was waiting for that
	// profile.
	FinishDefault(ctx context.Context, id bson.ObjectID, res model.DefaultChange) (bool, error)
	EnsureIndexes(ctx context.Context) error
}

// PairingStore keeps pairings in Redis for model.PairingTTL.
type PairingStore interface {
	// Create saves p; false when its code is already taken by a live one.
	Create(ctx context.Context, p *model.Pairing) (bool, error)
	BySecretHash(ctx context.Context, secretHash string) (*model.Pairing, error)
	ByCode(ctx context.Context, code string) (*model.Pairing, error)
	// SaveDecision stores p's approve/deny keeping the remaining TTL, only
	// while the stored pairing is pending (else ErrPairDecided): atomic.
	SaveDecision(ctx context.Context, p *model.Pairing) error
	// Take reads and deletes p atomically (single use of an approval).
	Take(ctx context.Context, secretHash string) (*model.Pairing, error)
}

// Limiter brakes guessing on the public pairing endpoints.
type Limiter interface {
	Allow(ctx context.Context, key string, limit int64, window time.Duration) (bool, error)
}
