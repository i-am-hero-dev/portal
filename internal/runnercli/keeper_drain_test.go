package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// reviewVerdict is the result of a call of review_task, as Codex tells it.
var reviewVerdict = agent.Event{Kind: agent.EventToolResult, Tool: &agent.ToolCall{Input: json.RawMessage(`{"item":{"tool":"review_task"}}`)}}

// A runner that stops while the hub takes nothing: every accepted event of a Codex session
// is confirmed or kept, and what the events say is on disk.
func TestDrain_AStopKeepsWhatTheHubDoesNotTake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{events: func(ctx context.Context) int {
			<-ctx.Done()
			return 0
		}}
		p, stop := eventPool(t, hub)
		file := filepath.Join(t.TempDir(), "passes.json")
		f, log := codexFollowed(t, &reviewPasses{file: file})
		p.follow(f, "")
		log.Append(agent.Event{Kind: agent.EventText, Text: "before"})
		time.Sleep(3 * time.Second) // its send hangs
		log.Append(reviewVerdict)
		log.Append(agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}})
		log.Append(agent.Event{Kind: agent.EventText, Text: "after"})
		synctest.Wait()
		stop()

		assert.Empty(t, hub.seen())
		kept, err := p.readKept(f.run)
		require.NoError(t, err)
		require.Len(t, kept.Events, 4)
		for i := range kept.Events {
			assert.EqualValues(t, i+1, kept.Events[i].Seq)
		}
		passes, err := loadPasses(file)
		require.NoError(t, err)
		assert.True(t, passes.Posted, "the verdict is noted before it is sent")
		turn, err := p.readTurn(f.run)
		require.NoError(t, err)
		assert.EqualValues(t, 3, turn.Seq)
	})
}

// A send that takes longer than a second, but answers, is not cut off by the stop.
func TestDrain_ASlowHubGetsAllBeforeTheStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := &eventHub{events: func(context.Context) int {
			time.Sleep(1500 * time.Millisecond)
			return 0
		}}
		p, stop := eventPool(t, hub)
		f, log := codexFollowed(t, nil)
		p.follow(f, "")
		for range 3 {
			log.Append(agent.Event{Kind: agent.EventTurnEnd, Turn: &agent.TurnResult{Text: "done"}})
		}
		synctest.Wait()
		stop()
		assert.Equal(t, []int64{1, 2, 3}, hub.seen())
		assert.NoFileExists(t, p.keptPath(f.run))
	})
}

// The next runner sends what was kept before anything new, once also when an answer is
// lost. A run that has ended takes nothing: the file is dropped.
func TestDrain_WhatIsKeptGoesFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		first     int
		stored    []int64
		confirmed int64
	}{
		"a lost answer": {http.StatusBadGateway, []int64{1, 2, 3}, 9},
		"the run ended": {http.StatusConflict, nil, 9},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				posts := 0
				hub := &eventHub{events: func(context.Context) int {
					if posts++; posts == 1 || tc.first == http.StatusConflict {
						return tc.first
					}
					return 0
				}}
				p, _ := eventPool(t, hub)
				f, _ := codexFollowed(t, nil)
				old, err := p.publisher(f)
				require.NoError(t, err)
				require.NoError(t, p.keep(f, old, []agent.Event{{Seq: 1, Kind: agent.EventText}, {Seq: 2, Kind: agent.EventTurnEnd}}, []int64{2}))
				require.NoError(t, p.keep(f, old, []agent.Event{{Seq: 2, Kind: agent.EventTurnEnd}, {Seq: 3, Kind: agent.EventText}}, nil))

				f.next = 10 // the new log starts here
				pub, err := p.publisher(f)
				require.NoError(t, err)
				require.NoError(t, p.sendKept(t.Context(), f, pub))
				assert.Equal(t, tc.stored, hub.seen())
				assert.Equal(t, tc.confirmed, pub.confirmed, "new events go on from the new log")
				assert.NoFileExists(t, p.keptPath(f.run))
			})
		})
	}
}

// The note that a verdict was posted is on disk before anything is sent.
func TestTake_NotesAPostedVerdictBeforeItIsSent(t *testing.T) {
	file := filepath.Join(t.TempDir(), "passes.json")
	passes := &reviewPasses{file: file}
	f := &followed{run: limitedRun, s: &hostedCodex{passes: passes}}
	p := &keeperPool{log: zap.NewNop()}
	posted := reviewVerdict
	posted.Seq = 2
	_, _, err := p.take(f, &approvalRelay{codex: true}, []agent.Event{{Seq: 1, Kind: agent.EventText}, posted})
	require.NoError(t, err)
	saved, err := loadPasses(file)
	require.NoError(t, err)
	assert.True(t, saved.Posted)
}
