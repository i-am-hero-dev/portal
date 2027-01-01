package testjob

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/settingscheck"
)

type resultReader func(context.Context, *eventmodel.Event) error

func (r resultReader) Publish(ctx context.Context, event *eventmodel.Event) error {
	return r(ctx, event)
}

func (resultReader) Close() error { return nil }

func TestPendingTestEndsWithItsResultOrItsTimeLimit(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	ctx, s := context.Background(), Starter{Results: settingscheck.Results{Redis: rdb}}
	pending := func(key string) string {
		require.NoError(t, s.Results.Save(ctx, pendingID("tenant", "user"), key))
		got, err := s.Pending(ctx, "tenant", "user")
		require.NoError(t, err)
		return got
	}
	key := bson.NewObjectID().Hex()
	require.Equal(t, key, pending(key))
	require.Empty(t, pending(bson.NewObjectIDFromTimestamp(time.Now().Add(-timeout-2*time.Second)).Hex()), "a lost test")
	require.NoError(t, finishTest(ctx, Input{TenantID: "tenant", UserID: "user", Key: key}, Result{Sent: 1}, nil, s.Results))
	require.Empty(t, pending(key))
}

func TestPushResultIsReadableWhenTheEventIsPublished(t *testing.T) {
	cache := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	results := settingscheck.Results{Redis: rdb}
	status := Starter{Results: results}
	in := Input{TenantID: "tenant", UserID: "user", Key: "0123456789abcdef01234567"}
	want := Result{Sent: 2, Gone: 1}
	published := false
	pub := resultReader(func(ctx context.Context, e *eventmodel.Event) error {
		published = true
		got, done, err := status.Status(ctx, in)
		require.NoError(t, err)
		require.True(t, done)
		require.False(t, got.At.IsZero())
		last, found, err := status.Last(ctx, "tenant", "user")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, got, last)
		got.At = want.At
		require.Equal(t, want, got)
		require.Equal(t, []live.Message{{Event: live.EventSettingsTestReady, Data: in.Key}}, live.MapEvent(e))
		_, done, err = status.Status(ctx, Input{TenantID: "tenant", UserID: "another-user", Key: in.Key})
		require.NoError(t, err)
		require.False(t, done)
		return nil
	})
	require.NoError(t, finishTest(context.Background(), in, want, pub, results))
	require.True(t, published)
	_, found, err := status.Last(context.Background(), "tenant", "another-user")
	require.NoError(t, err)
	require.False(t, found)
	cache.FastForward(24 * time.Hour)
	_, found, err = status.Last(context.Background(), "tenant", "user")
	require.NoError(t, err)
	require.True(t, found, "a later visit still sees the last test")
}

func TestResultLine(t *testing.T) {
	require.Equal(t, "Sent to 1 device.", Result{Sent: 1}.Line())
	require.Equal(t, "Sent to 2 devices, 1 failed.", Result{Sent: 2, Failed: 1}.Line())
	require.Equal(t, "No device got it, 1 failed, 2 expired and removed.", Result{Failed: 1, Gone: 2}.Line())
}
