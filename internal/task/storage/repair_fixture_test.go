//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

var repairNoon = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

// repairRig is the task store on the database of the package; each run has a tenant of its own.
type repairRig struct {
	*assert.Assertions
	t     *testing.T
	ses   *mg.Session
	store *storage.MongoStorage
}

func repairs(t *testing.T) *repairRig {
	t.Helper()
	ses, store := packageTasks(t)
	return &repairRig{Assertions: assert.New(t), t: t, ses: ses, store: store}
}

func (s *repairRig) Require() *require.Assertions { return require.New(s.t) }

// repairTask stores a task in review and returns the context of its tenant.
func (s *repairRig) repairTask(name string) (context.Context, *model.Task) {
	s.t.Helper()
	tenantID := runTenant(name)
	ctx, t := tenantCtx(tenantID), &model.Task{
		TenantID: tenantID, ProjectID: bson.NewObjectID(), Key: "DEMO-1", Number: 1, Title: "Task DEMO-1", Status: model.StatusReview, Type: "chore", Priority: "medium",
	}
	s.Require().NoError(s.store.Create(ctx, t))
	return ctx, t
}

func (s *repairRig) grant(ctx context.Context, taskID, run bson.ObjectID) bool {
	s.t.Helper()
	ok, err := s.store.GrantRepair(ctx, taskID, run, repairNoon)
	s.Require().NoError(err)
	return ok
}

func (s *repairRig) start(ctx context.Context, taskID, run bson.ObjectID) bool {
	s.t.Helper()
	ok, err := s.store.StartRepair(ctx, taskID, run, repairNoon)
	s.Require().NoError(err)
	return ok
}

// claimAt is a session's claim that was decided at a moment and lasts for a while.
func (s *repairRig) claimAt(ctx context.Context, taskID bson.ObjectID, at time.Time, lasts time.Duration) bool {
	s.t.Helper()
	ok, err := s.store.SetClaim(ctx, taskID, &model.Claim{ActorID: "session-1", ActorType: "agent", ClaimedAt: at, ExpiresAt: at.Add(lasts)}, at)
	s.Require().NoError(err)
	return ok
}

func (s *repairRig) stored(ctx context.Context, taskID bson.ObjectID) *model.Task {
	s.t.Helper()
	t, err := s.store.FindByID(ctx, taskID)
	s.Require().NoError(err)
	return t
}

// saved is a person's save of the task as it is now, with a change.
func (s *repairRig) saved(ctx context.Context, taskID bson.ObjectID, change func(*model.Task)) {
	s.t.Helper()
	t := s.stored(ctx, taskID)
	change(t)
	s.Require().NoError(s.store.Update(ctx, t))
}
