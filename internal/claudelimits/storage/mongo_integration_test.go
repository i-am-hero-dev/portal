//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/claudelimits/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func pct(v float64) *float64 { return &v }

func newStore(t *testing.T) *storage.Mongo {
	t.Helper()
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_claude_limits")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	s := storage.New(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s
}

// A reading with both windows is stored for that profile only; a second
// reading in the same 10 minutes replaces it, a later one adds a sample; a
// failed read is stored as its reason with no numbers; another tenant sees
// nothing.
func TestMongo_Record_PerProfileBucketsAndReasons(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	runner := bson.NewObjectID()
	at := time.Date(2026, 12, 18, 10, 2, 0, 0, time.UTC)
	reset5 := at.Add(2 * time.Hour)
	reset7 := at.Add(72 * time.Hour)
	both := &claudelimits.Limits{
		Weekly:   claudelimits.Window{Used: pct(40), ResetsAt: &reset7, At: at},
		FiveHour: claudelimits.Window{Used: pct(70), ResetsAt: &reset5, At: at},
		Source:   claudelimits.SourceCache,
	}
	require.NoError(t, s.Record(ctx, "t1", runner, "work", both, at))

	got, err := s.History(ctx, "t1", runner, "work", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.InDelta(t, 40, *got[0].Weekly.Used, 0.001)
	require.InDelta(t, 70, *got[0].FiveHour.Used, 0.001)
	require.Equal(t, reset7, got[0].Weekly.ResetsAt.UTC())
	require.Equal(t, reset5, got[0].FiveHour.ResetsAt.UTC())
	require.Equal(t, at, got[0].MeasuredAt.UTC())

	other, err := s.History(ctx, "t1", runner, "personal", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Empty(t, other, "the other profile has no sample")
	foreign, err := s.History(ctx, "t2", runner, "work", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Empty(t, foreign, "another tenant sees nothing")

	// Same bucket (10:08): replaced. Next bucket (10:12): a new sample.
	again := *both
	again.Weekly = claudelimits.Window{Used: pct(41), ResetsAt: &reset7, At: at.Add(6 * time.Minute)}
	require.NoError(t, s.Record(ctx, "t1", runner, "work", &again, at.Add(6*time.Minute)))
	next := *both
	next.Weekly = claudelimits.Window{Used: pct(42), ResetsAt: &reset7, At: at.Add(10 * time.Minute)}
	require.NoError(t, s.Record(ctx, "t1", runner, "work", &next, at.Add(10*time.Minute)))
	got, err = s.History(ctx, "t1", runner, "work", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.InDelta(t, 41, *got[0].Weekly.Used, 0.001)
	require.InDelta(t, 42, *got[1].Weekly.Used, 0.001)

	// A failed read: the reason is stored, the numbers stay unknown (not 0).
	failed := &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}
	require.NoError(t, s.Record(ctx, "t1", runner, "old", failed, at))
	got, err = s.History(ctx, "t1", runner, "old", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, claudelimits.ReasonNotSignedIn, got[0].Reason)
	require.Nil(t, got[0].Weekly.Used)
	require.Nil(t, got[0].FiveHour.Used)

	// Nothing to store stores nothing.
	require.NoError(t, s.Record(ctx, "t1", runner, "empty", &claudelimits.Limits{}, at))
	got, err = s.History(ctx, "t1", runner, "empty", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestMongo_RecordChanged_DoesNotWriteUnchangedReadings(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	runner := bson.NewObjectID()
	at := utc.Now().Truncate(claudelimits.BucketSize).Add(time.Second)
	readings := []claudelimits.Reading{
		{Profile: "work", Limits: &claudelimits.Limits{Weekly: claudelimits.Window{Used: pct(40), At: at}}},
		{Profile: "old", Limits: &claudelimits.Limits{Reason: claudelimits.ReasonNotSignedIn}},
	}
	first, stats := mg.WithOpStats(ctx)
	require.NoError(t, s.RecordChanged(first, "t1", runner, readings, at))
	require.EqualValues(t, 2, stats.Ops(), "one read and one batch write")

	same, stats := mg.WithOpStats(ctx)
	require.NoError(t, s.RecordChanged(same, "t1", runner, readings, at.Add(time.Second)))
	require.EqualValues(t, 1, stats.Ops(), "only the comparison read")

	readings[0].Limits.Weekly.Used = pct(41)
	changed, stats := mg.WithOpStats(ctx)
	require.NoError(t, s.RecordChanged(changed, "t1", runner, readings, at.Add(time.Second)))
	require.EqualValues(t, 2, stats.Ops())
	history, err := s.History(ctx, "t1", runner, "work", at.Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.InDelta(t, 41, *history[0].Weekly.Used, 0.001)
}
