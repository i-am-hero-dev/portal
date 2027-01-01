package runnercli

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
)

// The senders that come back again and again stay silent for the named time and then
// deliver all they have; hello, which the hub counts apart, goes on.
func TestHubPause_SendersRecoverAfterTheNamedTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		hub.refuse["lease"], hub.refuse["poll"] = "29", "29"
		hub.reply["events"] = `{"confirmed":1}`
		requireRefused(t, send(c, proto.PathLease))
		_, err := c.Poll(t.Context(), "secret")
		require.Error(t, err)

		ctx := t.Context()
		pub := &KeeperPublisher{hub: c, run: "run1", session: "session", epoch: 1}
		shipper := &LogShipper{Send: c, RunID: "run1", Mask: NewMasker(), Log: zap.NewNop(), Every: 10 * time.Second}
		stop := shipper.Start(ctx)
		shipper.Write("a line\n")
		var work sync.WaitGroup
		for _, do := range []func() error{
			func() error { return pub.Publish(ctx, &agent.Event{Seq: 1, Kind: agent.EventTurnEnd}) },
			func() error {
				beat, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				return c.ReportTest(beat, "job1", &proto.TestReport{State: proto.TestRunning})
			},
			func() error { _, e := c.Poll(ctx, "secret"); return e },
			func() error { _, e := c.RepoAccess(ctx, "acme/app"); return e },
		} {
			work.Go(func() { assert.NoError(t, askAgain(ctx, do)) })
		}
		work.Go(func() {
			(&Loop{Log: zap.NewNop()}).reportTest(ctx, c, &proto.TestJob{ID: "job2", Lease: 1},
				&proto.TestReport{State: proto.TestWaiting}, zap.NewNop())
		})
		_, err = c.Hello(ctx, &proto.Hello{})
		require.NoError(t, err)
		assert.Equal(t, []time.Duration{0}, hub.taken("hello"))
		work.Wait()
		time.Sleep(20 * time.Second)
		stop()

		for name, want := range map[string]int{"events": 1, "tests report": 2, "poll": 1, "repo-access": 1, "log": 1} {
			assert.Len(t, hub.taken(name), want, name)
		}
		calls := hub.all()
		for _, call := range calls[2:] { // after the two that were refused
			if call.name != "hello" {
				assert.GreaterOrEqual(t, call.at, 29*time.Second, call.name)
			}
		}
	})
}
