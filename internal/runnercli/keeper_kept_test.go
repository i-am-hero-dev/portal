package runnercli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// What the hub has of a Codex thread's usage is not counted again by the next runner.
func TestDrain_TheCountedUsageOutlivesTheRunner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, _ := eventPool(t, &eventHub{})
		f, _ := codexFollowed(t, nil)
		pub, err := p.publisher(f)
		require.NoError(t, err)
		used := []model.StepModel{{Model: "gpt-demo", In: 100}}
		pub.usage = func(context.Context) (codexTurn, error) { return codexTurn{models: used}, nil }
		require.NoError(t, pub.PublishAll(t.Context(), []agent.Event{{Seq: 1, Kind: agent.EventTurnEnd}}))

		next, err := p.publisher(f)
		require.NoError(t, err)
		assert.Equal(t, used, next.counted)
	})
}

// Kept events of two runners have a hole between them: all of them are sent.
func TestDrain_KeptEventsWithAHoleAreSent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{}
		p, _ := eventPool(t, hub)
		f, _ := codexFollowed(t, nil)
		pub, err := p.publisher(f)
		require.NoError(t, err)
		require.NoError(t, p.keep(f, pub, []agent.Event{{Seq: 1, Kind: agent.EventText}, {Seq: 2, Kind: agent.EventText}}, nil))
		require.NoError(t, p.keep(f, pub, []agent.Event{{Seq: 8, Kind: agent.EventText}, {Seq: 9, Kind: agent.EventTurnEnd}}, nil))
		require.NoError(t, p.sendKept(t.Context(), f, pub))
		assert.Equal(t, []int64{1, 2, 8, 9}, hub.seen())
		assert.NoFileExists(t, p.keptPath(f.run))
	})
}

// A delivery that failed while the runner goes on leaves the events for the next one.
func TestDrain_AFailedDeliveryKeepsTheEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{}
		p, _ := eventPool(t, hub)
		f, log := codexFollowed(t, nil)
		pub, err := p.publisher(f)
		require.NoError(t, err)
		log.Append(agent.Event{Kind: agent.EventText})
		p.drain(t.Context(), f, pub, &approvalRelay{codex: true}, errors.New("the hub is away"))
		kept, err := p.readKept(f.run)
		require.NoError(t, err)
		assert.Len(t, kept.Events, 1)
		assert.Empty(t, hub.seen())
	})
}

// A Codex session that did not come back is reported lost after its kept events.
func TestDrain_TheKeptEventsGoBeforeTheLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		posts := 0
		hub := &eventHub{events: func(context.Context) int {
			if posts++; posts < 3 {
				return http.StatusServiceUnavailable
			}
			return 0
		}}
		var storedAtLoss []int64
		hub.reply = func(_ string, body []byte) any {
			var rep proto.Report
			assert.NoError(t, json.Unmarshal(body, &rep))
			if rep.KeeperIssue != "" {
				storedAtLoss = hub.seen()
				return proto.ReportReply{State: model.RunFailed}
			}
			return proto.ReportReply{State: model.RunRunning}
		}
		p, _ := eventPool(t, hub)
		f, _ := codexFollowed(t, nil)
		pub, err := p.publisher(f)
		require.NoError(t, err)
		require.NoError(t, p.keep(f, pub, []agent.Event{{Seq: 1, Kind: agent.EventText}}, nil))
		a := &adoption{c: p.hub, data: p.data, log: p.log, beats: t.Context(), pool: p}
		told := make(chan struct{})
		a.lostAfterKept(grant{run: f.run, id: f.id, epoch: 7}, 10, f.s, func() { close(told) })
		<-told
		p.hub.later.Wait()
		assert.Equal(t, []int64{1}, storedAtLoss)
		time.Sleep(time.Minute)
	})
}
