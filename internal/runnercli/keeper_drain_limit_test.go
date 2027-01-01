package runnercli

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A stop while the hub takes nothing, with a turn that ended at the usage limit: the limit
// is noted, and the next runner sends the events once without counting that turn's usage.
func TestDrain_ATurnAtTheUsageLimitKeepsItsNotes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		blocked := true
		hub := &eventHub{events: func(ctx context.Context) int {
			if blocked {
				<-ctx.Done()
			}
			return 0
		}}
		p, stop := eventPool(t, hub)
		file := filepath.Join(t.TempDir(), "passes.json")
		f, log := codexFollowed(t, &reviewPasses{file: file})
		p.follow(f, "")
		log.Append(agent.Event{Kind: agent.EventText, Text: "before"})
		time.Sleep(3 * time.Second) // its send hangs
		log.Append(reviewVerdict)
		log.Append(agent.Event{Kind: agent.EventTurnEnd, Err: "You've hit your usage limit. Try again at 5:00 PM.",
			Turn: &agent.TurnResult{IsError: true}})
		synctest.Wait()
		stop()

		passes, err := loadPasses(file)
		require.NoError(t, err)
		require.NotNil(t, passes, "the verdict is not noted")
		assert.True(t, passes.Posted)
		limit, err := readLimit(keeperBase(p.data, f.run))
		require.NoError(t, err)
		require.NotNil(t, limit, "the limit is not noted")
		assert.EqualValues(t, 3, limit.Seq)

		blocked = false
		require.NoError(t, p.loadLimit(f))
		next, err := p.publisher(f)
		require.NoError(t, err)
		counted := 0
		next.usage = func(context.Context) (codexTurn, error) { counted++; return codexTurn{}, nil }
		require.NoError(t, p.sendKept(context.WithoutCancel(t.Context()), f, next))
		assert.Equal(t, []int64{1, 2, 3}, hub.seen())
		assert.Zero(t, counted, "a turn that goes on is counted with the next one")
		assert.NoFileExists(t, p.keptPath(f.run))
	})
}
