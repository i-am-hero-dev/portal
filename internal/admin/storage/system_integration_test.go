//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/admin/storage"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

// Runners count as paired until revoked and as online while they called the
// hub within the window; failed runs count only inside the 24 hours. The demo
// tenant is left out of both.
func TestSystem_RunnerAndFailedRunCounts(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_admin_system")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })

	now := utc.Now()
	runner := func(tenantID string, seen time.Duration, revoked bool) bson.D {
		d := bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "tenantID", Value: tenantID}, {Key: "lastSeenAt", Value: now.Add(-seen)}}
		if revoked {
			d = append(d, bson.E{Key: "revokedAt", Value: now})
		}
		return d
	}
	insert(t, ses, "runners",
		runner("t1", 10*time.Second, false), // online
		runner("t1", time.Hour, false),      // paired, offline
		runner("t2", 5*time.Second, true),   // revoked: neither
		runner(demomode.UserID, 0, false),   // demo: neither
	)
	run := func(tenantID, state string, age time.Duration) bson.D {
		return bson.D{{Key: "_id", Value: bson.NewObjectID()}, {Key: "tenantID", Value: tenantID}, {Key: "state", Value: state}, {Key: "updatedAt", Value: now.Add(-age)}}
	}
	insert(t, ses, "agent_runs",
		run("t1", "failed", time.Hour),
		run("t2", "failed", 23*time.Hour),
		run("t1", "failed", 25*time.Hour), // too old
		run("t1", "cleaned", time.Hour),   // not failed
		run(demomode.UserID, "failed", time.Hour),
	)
	st := storage.New(ses)
	rc, err := st.RunnerCounts(ctx, now)
	require.NoError(t, err)
	require.EqualValues(t, 2, rc.Paired)
	require.EqualValues(t, 1, rc.Online)
	n, err := st.FailedRuns(ctx, now.Add(-24*time.Hour))
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}

func TestTemporalSampleRoundTrip(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := c.Session("test_admin_temporal_sample")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })

	st := storage.New(ses)
	initial, err := st.TemporalSample(ctx)
	require.NoError(t, err)
	require.True(t, initial.At.IsZero())

	now := utc.Now().Truncate(time.Millisecond)
	count := int64(5)
	current := model.TemporalSample{At: now, Waiter: model.Waiter{Known: true, Pollers: 2}, FailedWorkflows: &count}
	require.NoError(t, st.SaveTemporalSample(ctx, current))
	require.NoError(t, st.SaveTemporalSample(ctx, model.TemporalSample{At: now.Add(-time.Minute)}))
	saved, err := st.TemporalSample(ctx)
	require.NoError(t, err)
	require.Equal(t, current, saved)

	next := model.TemporalSample{At: now.Add(time.Minute), Waiter: current.Waiter}
	require.NoError(t, st.SaveTemporalSample(ctx, next))
	saved, err = st.TemporalSample(ctx)
	require.NoError(t, err)
	require.Equal(t, next, saved)
}
