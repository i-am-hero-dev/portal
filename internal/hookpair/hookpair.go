// Package hookpair lets a machine get a hook token without anyone copying a
// secret by hand: `iamhero login` asks the hub for a short code, the owner
// types it on the "Connect a computer" page (/settings/hook-login, under Access) while signed in, and the machine then
// collects a freshly minted API token exactly once. It is the runner pairing
// (see package runner) for the token the Claude Code hook, the channel and
// the MCP connection use, and shares its Redis store mechanics.
package hookpair

import (
	"context"
	"errors"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors the handlers turn into answers.
var (
	ErrBadName = errx.Validation("token name must be 1 to 100 characters")
	// ErrRateLimited is too many attempts; handlers answer 429.
	ErrRateLimited = errors.New("too many attempts, wait a few minutes")
)

// Started is what a machine gets when it asks to log in.
type Started struct {
	Code   string
	Secret string
}

// Poll is what a machine learns when it polls its pairing.
type Poll struct {
	State string
	// Token is set once, on the approved poll that collects it.
	Token string
	// RunnerToken, RunnerID and RunnerName are set with it when the machine
	// asked for a runner too; RunnerError when that failed (plan cap).
	RunnerToken string
	RunnerID    string
	RunnerName  string
	RunnerError string
}

// RunnerMinter creates a runner for the tenant in ctx (runner.Service).
type RunnerMinter interface {
	MintRunner(ctx context.Context, name, host string) (string, *rmodel.Runner, error)
}

// Minter creates API tokens (apitoken.Service).
type Minter interface {
	Create(ctx context.Context, in *apitoken.CreateInput) (*model.Token, string, error)
}
