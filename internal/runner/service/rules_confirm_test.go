package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck"
	checkmocks "iamhero.dev/internal/rulescheck/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
)

// A read takes the machine record before the membership. What changes in between is seen
// by the second read, and the grant of a check is taken back.
func TestAuthenticate_ChangedBetweenTheReadsOfAConfirmation(t *testing.T) {
	holding := model.Status{TestJobs: true, Checkouts: []model.Checkout{{Repo: "acme/shop"}}}
	for name, c := range map[string]struct {
		status  model.Status
		revoked bool
		want    error
	}{
		"the token is revoked":     {status: holding, revoked: true, want: runner.ErrInvalidToken},
		"test jobs are turned off": {status: model.Status{Checkouts: holding.Checkouts}, want: rulescheck.ErrNoJob},
		"the checkout is removed":  {status: model.Status{TestJobs: true}, want: rulescheck.ErrNoJob},
	} {
		t.Run(name, func(t *testing.T) { changedBetweenTheReads(t, holding, c.status, c.revoked, c.want) })
	}
}

func changedBetweenTheReads(t *testing.T, before, after model.Status, revoke bool, want error) {
	store, members, jobs := mocks.NewStorage(t), svcmocks.NewMembers(t), checkmocks.NewQueue(t)
	machine := func(st model.Status) *model.Runner {
		return &model.Runner{TenantID: "team", OwnerID: "alice", Status: st}
	}
	var changed atomic.Bool
	store.EXPECT().FindActiveByHash(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, string) (*model.Runner, error) {
			switch {
			case !changed.Load():
				return machine(before), nil
			case revoke:
				return nil, runner.ErrInvalidToken
			}
			return machine(after), nil
		})
	// Removed while the claim was written, back again by the time membership is read.
	members.EXPECT().IsMember(mock.Anything, "team", "alice").
		RunAndReturn(func(context.Context, string, string) (bool, error) {
			changed.Store(true)
			return true, nil
		})
	job, rn := &rulescheck.Job{Repo: "acme/shop"}, machine(before)
	jobs.EXPECT().Take(mock.Anything, rn, mock.Anything, mock.Anything).Return(job, nil).Once()
	jobs.EXPECT().Untake(mock.Anything, job).Return(nil).Once()

	s := &Service{cfg: Config{Storage: store}, members: members}
	checks := &rulescheck.Service{Jobs: jobs, Every: time.Millisecond}
	got, err := checks.Lease(t.Context(), rn, time.Minute, func(ctx context.Context) (*model.Runner, error) {
		return s.Authenticate(ctx, tokenPrefix+"token")
	})
	require.Nil(t, got)
	require.ErrorIs(t, err, want)
}
