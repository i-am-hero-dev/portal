package apps

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/pkg/utc"
)

// Two hubs run on one Redis while a deploy switches from the old one to the
// new one. Each has browsers of its own, so each must get every event.
func TestLiveFeed_EveryHubGetsEveryEvent(t *testing.T) {
	t.Parallel()
	uri := "redis://" + miniredis.RunT(t).Addr()
	opts, err := redis.ParseURL(uri)
	require.NoError(t, err)
	log := zap.NewNop()

	const tenantID, events = "tenant-1", 10
	tabs := make([]*live.Subscription, 0, 2)
	for range 2 {
		app := fiber.New()
		_, streams, openErr := openRedis(app, uri, log)
		require.NoError(t, openErr)
		tab, subErr := wireLive(app, streams, true, log).Subscribe(tenantID)
		require.NoError(t, subErr)
		t.Cleanup(func() { tab.Close(); _ = app.Shutdown() })
		tabs = append(tabs, tab)
	}
	rdb := redis.NewClient(opts)
	t.Cleanup(func() { _ = rdb.Close() })
	pub, err := event.NewWatermillPublisher(rdb, log)
	require.NoError(t, err)
	publish := func(n int, id string) {
		require.NoError(t, pub.Publish(context.Background(), &eventmodel.Event{
			EventID: fmt.Sprint(n), EventType: "task.updated", TenantID: tenantID, Timestamp: utc.Now(),
			Data: []byte(`{"id":"` + id + `"}`),
		}))
	}
	// A reader gets what is published after its first read began: ask until both
	// hubs answer, then take what the asking left behind.
	probe := bson.NewObjectID().Hex()
	heard := make([]bool, len(tabs))
	require.Eventually(t, func() bool {
		publish(0, probe)
		for i, tab := range tabs {
			heard[i] = heard[i] || len(tab.C) > 0
		}
		return heard[0] && heard[1]
	}, 5*time.Second, 20*time.Millisecond, "both hubs read the events")
	last := bson.NewObjectID().Hex()
	publish(0, last)
	for _, tab := range tabs {
		for ids := changedTasks(tab, 1); len(ids) == 1 && ids[0] != last; {
			ids = changedTasks(tab, 1)
		}
	}
	want := make([]string, 0, events)
	for i := range events {
		id := bson.NewObjectID().Hex()
		want = append(want, id)
		publish(i+1, id)
	}
	for i, tab := range tabs {
		assert.Equal(t, want, changedTasks(tab, events), "hub %d", i+1)
	}
}

// changedTasks reads the ids of n task-changed messages, or fewer when no
// more come.
func changedTasks(tab *live.Subscription, n int) []string {
	var ids []string
	timeout := time.After(5 * time.Second)
	for len(ids) < n {
		select {
		case m := <-tab.C:
			if m.Event == live.EventTaskChanged {
				ids = append(ids, m.Data)
			}
		case <-timeout:
			return ids
		}
	}
	return ids
}
