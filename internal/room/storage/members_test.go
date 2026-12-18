//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Joins and leaves are one record per session and room (the last word wins),
// tenants are separate, and the notification throttle hands out one slot
// per window even when several posts race for it.
func TestRoomStorage_MembershipsAndNoticeThrottle(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_room_members")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	require.NoError(t, store.EnsureIndexes(context.Background()), "indexes are idempotent")
	ctx := tenant.Set(context.Background(), "t1")
	other := tenant.Set(context.Background(), "t2")
	now := utc.Now()

	require.NoError(t, store.SetMembership(ctx, "HERO", "s1", true, now))
	require.NoError(t, store.SetMembership(ctx, "HERO", "s2", true, now))
	require.NoError(t, store.SetMembership(ctx, "HERO", "s1", false, now.Add(time.Second)))
	require.NoError(t, store.SetMembership(ctx, "HERO-1", "s1", true, now))
	require.NoError(t, store.SetMembership(other, "HERO", "s3", true, now))

	room, err := store.RoomMemberships(ctx, "HERO")
	require.NoError(t, err)
	state := map[string]bool{}
	for _, m := range room {
		state[m.Session] = m.Joined
	}
	assert.Equal(t, map[string]bool{"s1": false, "s2": true}, state, "one record per session; the other tenant is not listed")

	sess, err := store.SessionMemberships(ctx, "s1")
	require.NoError(t, err)
	assert.Len(t, sess, 2)

	// Throttle: the first call takes the slot, the next within the window do
	// not, after the window it is free again; rooms and sessions are separate.
	window := 10 * time.Minute
	ok, err := store.TakeNotice(ctx, "s1", "HERO", now, window)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = store.TakeNotice(ctx, "s1", "HERO", now.Add(time.Minute), window)
	require.NoError(t, err)
	assert.False(t, ok)
	ok, err = store.TakeNotice(ctx, "s1", "HERO-1", now.Add(time.Minute), window)
	require.NoError(t, err)
	assert.True(t, ok, "another room")
	ok, err = store.TakeNotice(other, "s1", "HERO", now.Add(time.Minute), window)
	require.NoError(t, err)
	assert.True(t, ok, "another tenant")
	ok, err = store.TakeNotice(ctx, "s1", "HERO", now.Add(window+time.Second), window)
	require.NoError(t, err)
	assert.True(t, ok, "after the window")

	// Racing posts: exactly one wins the slot.
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, tErr := store.TakeNotice(ctx, "racer", "HERO", now, window)
			if tErr == nil && got {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, 1, won)
}
