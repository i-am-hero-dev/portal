package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// touchOnly is a runner.Storage that accepts a hello and nothing else.
type touchOnly struct{ runner.Storage }

func (touchOnly) Touch(context.Context, bson.ObjectID, *model.Status, time.Time) error { return nil }

type recorded struct {
	tenant  string
	profile string
	l       *claudelimits.Limits
}

type fakeLimits struct {
	claudelimits.Storage
	got  []recorded
	fail error
}

func (f *fakeLimits) Record(_ context.Context, tenantID string, _ bson.ObjectID, profile string, l *claudelimits.Limits, _ time.Time) error {
	if f.fail != nil {
		return f.fail
	}
	f.got = append(f.got, recorded{tenantID, profile, l})
	return nil
}

func pct(v float64) *float64 { return &v }

func helloWith(t *testing.T, fl *fakeLimits, profiles []model.Profile) error {
	t.Helper()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	s := &Service{cfg: Config{Storage: touchOnly{}, Log: zap.NewNop()}, timeFn: func() time.Time { return now }}
	s.SetLimits(fl)
	r := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant-1"}
	return s.Hello(context.Background(), r, &model.Status{Version: "v1", Protocol: model.ProtocolVersion, Profiles: profiles})
}

// Each profile's reading is stored under the runner's own tenant and that
// profile's name; a profile with nothing reported stores nothing; a failed
// read is stored as its reason.
func TestHello_RecordsLimitsPerProfile(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	fl := &fakeLimits{}
	err := helloWith(t, fl, []model.Profile{
		{Name: "work", Exists: true, Limits: &claudelimits.Limits{
			Weekly: claudelimits.Window{Used: pct(40), ResetsAt: &reset, At: now}, FiveHour: claudelimits.Window{Used: pct(70), ResetsAt: &reset, At: now},
			Source: claudelimits.SourceCache,
		}},
		{Name: "old", Exists: true, Limits: &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}},
		{Name: "silent", Exists: true},
	})
	require.NoError(t, err)
	require.Len(t, fl.got, 2)
	require.Equal(t, "tenant-1", fl.got[0].tenant)
	require.Equal(t, "work", fl.got[0].profile)
	require.InDelta(t, 40, *fl.got[0].l.Weekly.Used, 0.001)
	require.InDelta(t, 70, *fl.got[0].l.FiveHour.Used, 0.001)
	require.Equal(t, "old", fl.got[1].profile)
	require.Equal(t, claudelimits.ReasonNotSignedIn, fl.got[1].l.Reason)
	require.Nil(t, fl.got[1].l.Weekly.Used, "a failed read is not a 0%")
}

// An impossible number from the runner is cleaned before it is stored.
func TestHello_CleansLimitsBeforeStoring(t *testing.T) {
	fl := &fakeLimits{}
	require.NoError(t, helloWith(t, fl, []model.Profile{{Name: "p", Exists: true, Limits: &claudelimits.Limits{Weekly: claudelimits.Window{Used: pct(999)}}}}))
	require.Len(t, fl.got, 1)
	require.Nil(t, fl.got[0].l.Weekly.Used)
	require.Equal(t, claudelimits.ReasonUnavailable, fl.got[0].l.Reason)
}

// The history is not part of "the runner is alive": a failing store does not fail the hello.
func TestHello_LimitsStoreFailureDoesNotFailHello(t *testing.T) {
	fl := &fakeLimits{fail: errors.New("mongo down")}
	require.NoError(t, helloWith(t, fl, []model.Profile{{Name: "p", Exists: true, Limits: &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}}}))
}
