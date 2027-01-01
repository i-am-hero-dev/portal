package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/admin/service"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/tenant"
)

// store is the one storage method the user page needs.
type store struct{ detail *model.UserDetail }

func (s store) Summary(context.Context, time.Time) (*model.Summary, error)   { return nil, nil }
func (s store) ListUsers(context.Context, string, int) ([]model.User, error) { return nil, nil }
func (s store) UserDetail(context.Context, string) (*model.UserDetail, error) {
	d := *s.detail
	return &d, nil
}
func (s store) SignupRows(context.Context, time.Time) ([]model.SignupRow, error) { return nil, nil }
func (s store) RunnerCounts(context.Context, time.Time) (model.RunnerCounts, error) {
	return model.RunnerCounts{}, nil
}
func (s store) FailedRuns(context.Context, time.Time) (int64, error) { return 0, nil }
func (s store) SetRateTier(context.Context, string, bmodel.RateTier) (*model.User, error) {
	return nil, nil
}
func (s store) RateTierOf(context.Context, string) (bmodel.RateTier, error) {
	return bmodel.RateSimple, nil
}

// usage records the tenant it was asked as.
type usage struct {
	asked string
	err   error
}

func (u *usage) Usage(ctx context.Context) (*entitlements.Usage, error) {
	u.asked = tenant.Get(ctx)
	if u.err != nil {
		return nil, u.err
	}
	return &entitlements.Usage{Plan: bmodel.PlanFree, Runners: 2}, nil
}

// The plan use is read as the user being looked at (their id is their
// tenant), not as the owner; a failed read leaves it out, the page stays.
func TestUser_ReadsUsageAsThatUser_AndSurvivesAFailedRead(t *testing.T) {
	st := store{detail: &model.UserDetail{User: model.User{ID: "u1"}}}
	u := &usage{}
	svc, err := service.New(st)
	require.NoError(t, err)
	svc.WithUsage(u, zap.NewNop())

	d, err := svc.User(tenant.Set(context.Background(), "owner"), "u1")
	require.NoError(t, err)
	assert.Equal(t, "u1", u.asked)
	require.NotNil(t, d.Usage)
	assert.EqualValues(t, 2, d.Usage.Runners)

	u.err = errors.New("redis down")
	d, err = svc.User(context.Background(), "u1")
	require.NoError(t, err)
	assert.Nil(t, d.Usage)
	assert.Equal(t, "u1", d.ID, "the rest of the page is still there")

	plain, err := service.New(st)
	require.NoError(t, err)
	d, err = plain.User(context.Background(), "u1")
	require.NoError(t, err)
	assert.Nil(t, d.Usage, "no usage reader: counts only")
}
