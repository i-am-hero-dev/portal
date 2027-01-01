package service_test

import (
	"context"
	"slices"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// queueOf adds what a lease asks of the storage for these computers: the oldest queued
// run that is not skipped, the limit of a computer's Claude login, and the two writes,
// which take a run that is still queued only.
func queueOf(b *runBook, askers ...*model.Runner) {
	e, x := b.store.EXPECT(), mock.Anything
	asker := func(id bson.ObjectID) *model.Runner {
		b.t.Helper()
		for _, rn := range askers {
			if rn.ID == id {
				return rn
			}
		}
		assert.Failf(b.t, "unknown computer", "%s", id.Hex())
		return &model.Runner{}
	}
	// The mock matches the runs to skip one by one: one expectation for each number.
	for skipped := range 4 {
		e.OldestQueued(x, x, x, x, x, x, x, x, slices.Repeat([]any{x}, skipped)...).RunAndReturn(
			func(_ context.Context, tenantID, owner string, id bson.ObjectID, modes, pipelines []string, danger, orchestrates bool, skip ...bson.ObjectID) (*model.Run, error) {
				rn := asker(id)
				assert.Equal(b.t, []any{rn.TenantID, rn.Owner(), rn.Status.Modes, model.RunnerPipelines(rn), rn.Status.Danger, rn.Status.Orchestrates},
					[]any{tenantID, owner, modes, pipelines, danger, orchestrates}, "what the computer can run")
				return b.queued(skip)
			}).Maybe()
	}
	e.LoginLimit(x, x, x).RunAndReturn(func(ctx context.Context, l model.Login, now time.Time) (*model.Run, error) {
		assert.Equal(b.t, model.Login{RunnerID: asker(l.RunnerID).ID}, l)
		assert.WithinDuration(b.t, utc.Now(), now, time.Minute)
		for _, r := range b.rows {
			if w := r.Limit; w != nil && r.TenantID == tenant.MustGet(ctx) && w.EndedAt == nil && w.Until.After(now) && r.RunnerID != nil && *r.RunnerID == l.RunnerID && w.Codex == l.Codex {
				return deepCopy(b.t, r), nil
			}
		}
		return nil, nil
	}).Maybe()
	e.SetIfQueued(x, x, x, x).RunAndReturn(func(_ context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
		r := b.row(id)
		if r.TenantID != tenantID || r.State != model.RunQueued {
			return false, nil
		}
		b.apply(r, set)
		return true, nil
	}).Maybe()
	e.Lease(x, x, x, x, x, x, x).RunAndReturn(func(_ context.Context, tenantID string, id, runnerID bson.ObjectID, name string, round int, at time.Time) (*model.Run, error) {
		rn, r := asker(runnerID), b.row(id)
		assert.Equal(b.t, []string{rn.TenantID, rn.Name}, []string{tenantID, name})
		if r.TenantID != tenantID || r.State != model.RunQueued {
			return nil, runner.ErrRunNotFound
		}
		b.apply(r, bson.D{{Key: "state", Value: model.RunPreparing}, {Key: "runnerID", Value: runnerID}, {Key: "taskRound", Value: round}, {Key: "lastBeatAt", Value: at}})
		return deepCopy(b.t, r), nil
	}).Maybe()
}

func (b *runBook) queued(skip []bson.ObjectID) (*model.Run, error) {
	for _, r := range b.rows {
		if r.State == model.RunQueued && !slices.Contains(skip, r.ID) {
			return deepCopy(b.t, r), nil
		}
	}
	return nil, runner.ErrRunNotFound
}
