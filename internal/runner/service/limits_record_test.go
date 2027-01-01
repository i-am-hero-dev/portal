package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	limitmocks "iamhero.dev/internal/claudelimits/mocks"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

type recorded struct {
	tenant  string
	profile string
	l       *claudelimits.Limits
}

// history is the store of the readings of the profiles.
type history struct {
	got  []recorded
	fail error
}

func (f *history) mock(t *testing.T) *limitmocks.Storage {
	t.Helper()
	m := limitmocks.NewStorage(t)
	m.EXPECT().RecordChanged(mock.Anything, "tenant-1", mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, tenantID string, _ bson.ObjectID, readings []claudelimits.Reading, _ time.Time) error {
			if f.fail != nil {
				return f.fail
			}
			for _, reading := range readings {
				f.got = append(f.got, recorded{tenantID, reading.Profile, reading.Limits})
			}
			return nil
		})
	return m
}

func pct(v float64) *float64 { return &v }

func helloWith(t *testing.T, fl *history, profiles []model.Profile) error {
	t.Helper()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	r := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant-1"}
	runners := mocks.NewStorage(t)
	runners.EXPECT().Touch(mock.Anything, r.ID, mock.Anything, now).Return(nil)
	s := &Service{cfg: Config{Storage: runners, Log: zap.NewNop()}, timeFn: func() time.Time { return now }}
	s.SetLimits(fl.mock(t))
	return s.Hello(context.Background(), r, &model.Status{Version: "v1", Protocol: model.ProtocolVersion, Profiles: profiles})
}

// Each profile's reading is stored under the runner's own tenant and that
// profile's name; a profile with nothing reported stores nothing; a failed
// read is stored as its reason.
func TestHello_RecordsLimitsPerProfile(t *testing.T) {
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	reset := now.Add(24 * time.Hour)
	fl := &history{}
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
	fl := &history{}
	require.NoError(t, helloWith(t, fl, []model.Profile{{Name: "p", Exists: true, Limits: &claudelimits.Limits{Weekly: claudelimits.Window{Used: pct(999)}}}}))
	require.Len(t, fl.got, 1)
	require.Nil(t, fl.got[0].l.Weekly.Used)
	require.Equal(t, claudelimits.ReasonUnavailable, fl.got[0].l.Reason)
}

// The history is not part of "the runner is alive": a failing store does not fail the hello.
func TestHello_LimitsStoreFailureDoesNotFailHello(t *testing.T) {
	fl := &history{fail: errors.New("mongo down")}
	require.NoError(t, helloWith(t, fl, []model.Profile{{Name: "p", Exists: true, Limits: &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}}}))
}
