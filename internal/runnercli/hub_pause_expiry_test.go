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
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A token queued under a long refusal goes out before the polls that wake when it ends.
func TestHubPause_AQueuedTokenBeatsThePolls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		hub.refuse["lease"], hub.slow["pull-token"] = "29", 3*time.Second
		hub.reply["pull-token"] = `{"token":"ghs_demo"}`
		requireRefused(t, send(c, proto.PathLease))

		var polls sync.WaitGroup
		for range 5 {
			polls.Go(func() {
				assert.NoError(t, askAgain(t.Context(), func() error { return send(c, proto.PathLease) }))
			})
		}
		time.Sleep(5 * time.Second)
		token, err := c.PullToken(t.Context(), "run1", "acme/app")
		require.NoError(t, err)
		assert.Equal(t, "ghs_demo", token)
		polls.Wait()

		tokenAt := hub.taken("pull-token")
		require.Len(t, tokenAt, 1)
		assert.GreaterOrEqual(t, tokenAt[0], 29*time.Second)
		polled := hub.taken("lease")
		require.Len(t, polled, 5, "every poll goes on")
		for _, at := range polled {
			assert.GreaterOrEqual(t, at, tokenAt[0]+3*time.Second, "no poll before the token is answered")
		}
	})
}

// The commands, rules, settlement and run reports of a session meet a long refusal: none
// goes out early, each reaches the hub once, and no request is left to a person.
func TestHubPause_StateChangesSurviveAPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, hub := timedClient(t)
		hub.refuse["lease"], hub.refuse["report"] = "29", "29"
		hub.reply["approval rules"] = `{"rules":["allow Bash"]}`
		requireRefused(t, send(c, proto.PathLease))
		run := bson.NewObjectID().Hex()
		_, err := c.reportOnce(t.Context(), run, &proto.Report{State: model.RunPreparing})
		requireRefused(t, err)

		ctx := proto.WithLeaseEpoch(t.Context(), 1)
		p := &keeperPool{hub: c, log: zap.NewNop()}
		s, relay := &askingSession{}, &approvalRelay{codex: true}
		relay.learn(&agent.Event{})
		relay.observe(&agent.Event{Kind: agent.EventApproval, Approval: &agent.Approval{ID: "req-1"}})
		command := func(op string) func() error {
			return func() error {
				call, cancel := context.WithTimeout(ctx, 15*time.Second)
				defer cancel()
				_, e := p.commandExchange(call, run, "session", &proto.CommandRequest{Op: op})
				return e
			}
		}
		var work sync.WaitGroup
		for _, do := range []func() error{
			func() error { _, e := c.PullToken(ctx, run, "acme/app"); return e },
			command(proto.CommandOpen),
			command(proto.CommandReceipt),
			func() error {
				c.closeLostCommands(ctx, run, "session", 1, 0, zap.NewNop(), nil)
				return nil
			},
			func() error { return relay.applyRules(ctx, p, s, run, "session", 1) },
		} {
			work.Go(func() { assert.NoError(t, askAgain(ctx, do)) })
		}
		work.Go(func() { // the start, exit and cleanup of a run come one after another
			_, e := c.Report(ctx, run, &proto.Report{State: model.RunPreparing, Step: "start"})
			assert.NoError(t, e)
			assert.NoError(t, p.reportExit(ctx, run, &proto.Report{SessionID: "session"}))
			assert.NoError(t, p.reportCleaned(ctx, run, "session", ""))
		})
		work.Wait()
		c.later.Wait()

		for name, want := range map[string]int{
			"pull-token": 1, "commands open": 1, "commands receipt": 1, "commands close": 1,
			"approval rules": 1, "approval settle": 1, "report": 3,
		} {
			taken := hub.taken(name)
			assert.Len(t, taken, want, name)
			for _, at := range taken {
				assert.GreaterOrEqual(t, at, 29*time.Second, name)
			}
		}
		require.Len(t, s.got, 1)
		assert.True(t, s.got[0].Allow, "the rule decided, not a person")
	})
}
