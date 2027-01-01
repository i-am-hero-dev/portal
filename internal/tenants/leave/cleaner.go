// Package leave cleans up after a person whose membership of a shared tenant
// ended: their keys and machines there are revoked, their runs end, their
// claims are released, tasks assigned to them are nobody's, and the GitHub
// accounts they connected there are disconnected.
//
// The membership itself ended before, in one write (tenants.LeaveStorage), and
// every key and session asks for the membership on use. So nothing here is in a
// hurry, and a stop at any point leaves only work to repeat: the row of the
// ended membership is deleted last.
package leave

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Input names who left which tenant (hex ids).
type Input struct {
	TenantID string `json:"tenantID"`
	UserID   string `json:"userID"`
}

// Rows are the ended memberships (tenants.LeaveStorage).
type Rows interface {
	Leaving(ctx context.Context) ([]model.Member, error)
	LeavingOne(ctx context.Context, tenantID, userID bson.ObjectID) (*model.Member, error)
	Forget(ctx context.Context, id bson.ObjectID) error
}

// Keys are the API and MCP keys.
type Keys interface {
	RevokePerson(ctx context.Context, tenantID, userID string, at time.Time) (int, error)
}

// Machines are the runners of the person in ctx.
type Machines interface {
	RevokeAll(ctx context.Context, at time.Time) (int, error)
}

// Tasks are the tasks of the tenant in ctx.
type Tasks interface {
	LetGo(ctx context.Context, person string) (released, unassigned int, err error)
}

// GitHub are the connected GitHub App installations.
type GitHub interface {
	Disconnect(ctx context.Context, tenantID, person string) (int, error)
}

// RunDefaults are the project settings of the tenant in ctx, which hold a part
// of each member's own.
type RunDefaults interface {
	ForgetPerson(ctx context.Context, person string) error
}

// Cleaner does the work of the activities.
type Cleaner struct {
	Rows     Rows
	Keys     Keys
	Machines Machines
	// EndRuns ends the live runs of the person in ctx.
	EndRuns func(ctx context.Context) (int, error)
	Tasks   Tasks
	GitHub  GitHub
	// Defaults hold the repos where the person let others use their GitHub.
	Defaults RunDefaults
	// Changed tells the tenant's open settings pages that keys and machines
	// are gone; optional.
	Changed func(ctx context.Context, tenantID string)
	Log     *zap.Logger
	Now     func() time.Time
}

// Clean takes away what the person still has in the tenant. It does nothing
// for a person without an ended membership: they were cleaned up already, and
// may have joined again.
func (c *Cleaner) Clean(ctx context.Context, in Input) error {
	row, err := c.row(ctx, in)
	if row == nil {
		return err
	}
	ctx = actor.WithOwner(tenant.Set(ctx, in.TenantID), in.UserID)
	keys, keysErr := c.Keys.RevokePerson(ctx, in.TenantID, in.UserID, c.Now())
	machines, machErr := c.Machines.RevokeAll(ctx, c.Now())
	runs, runsErr := c.EndRuns(ctx)
	released, unassigned, tasksErr := c.Tasks.LetGo(ctx, in.UserID)
	github, githubErr := c.GitHub.Disconnect(ctx, in.TenantID, in.UserID)
	defaultsErr := c.Defaults.ForgetPerson(ctx, in.UserID)
	if c.Changed != nil && keys+machines > 0 {
		c.Changed(ctx, in.TenantID)
	}
	logctx.L(ctx, c.Log).Info("cleaned up after a member left", zap.String("tenant", in.TenantID), zap.String("userID", in.UserID),
		zap.Int("keys", keys), zap.Int("runners", machines), zap.Int("runs", runs), zap.Int("claims", released), zap.Int("assigned", unassigned), zap.Int("github", github))
	// One that fails does not hold up the others; the retry repeats all.
	if err := errors.Join(keysErr, machErr, runsErr, tasksErr, githubErr, defaultsErr); err != nil {
		return fmt.Errorf("clean up after a member left: %w", err)
	}
	return nil
}

// Forget deletes the row: the person may join again.
func (c *Cleaner) Forget(ctx context.Context, in Input) error {
	row, err := c.row(ctx, in)
	if row == nil {
		return err
	}
	return c.Rows.Forget(ctx, row.ID)
}

// row is the ended membership, nil when there is none.
func (c *Cleaner) row(ctx context.Context, in Input) (*model.Member, error) {
	tid, terr := bson.ObjectIDFromHex(in.TenantID)
	uid, uerr := bson.ObjectIDFromHex(in.UserID)
	if err := errors.Join(terr, uerr); err != nil {
		return nil, fmt.Errorf("tenant %q, user %q: %w", in.TenantID, in.UserID, err)
	}
	row, err := c.Rows.LeavingOne(ctx, tid, uid)
	if errx.HTTPStatus(err) == http.StatusNotFound {
		return nil, nil //nolint:nilnil // no such row is an answer here
	}
	return row, err
}
