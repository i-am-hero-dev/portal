//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/orchestrator"
)

const compaction = eventmodel.HookSessionStart + ":compact"

// What assign_task and the hand-out read, long after an idle session was summed up.
func TestMoves_ACompactionKeepsTheTurnState(t *testing.T) {
	for name, c := range map[string]struct {
		events []string
		free   bool
	}{
		"after the end of a turn":    {[]string{"UserPromptSubmit", eventmodel.HookStop, compaction}, true},
		"after a prompt with no end": {[]string{"UserPromptSubmit", compaction}, false},
	} {
		r := newHand(t)
		clock := r.now.Add(-time.Hour)
		hook := r.hooks(func() time.Time { return clock })
		store := eventstore.NewMongoStorage(r.ses)
		var ended time.Time
		for _, e := range c.events {
			clock = clock.Add(time.Minute)
			hook(e)
			if e == eventmodel.HookStop {
				ended = clock
			}
		}
		require.NoError(t, store.TouchChannels(r.ctx, []string{"new"}, r.now), name)
		at := r.now.Add(orchestrator.StaleTurnAfter)
		require.NoError(t, store.TouchChannels(r.ctx, []string{"new"}, at), name)

		free, err := r.events.Free(r.ctx, []string{"new"}, at)
		require.NoError(t, err, name)
		silent, err := r.events.Silent(r.ctx, []string{"new"}, at)
		require.NoError(t, err, name)
		assert.Equal(t, c.free, len(free) == 1, name)
		assert.Equal(t, c.free, silent["new"] == nil, "%s: refused as silent", name)
		if c.free {
			s, err := store.FindSession(r.ctx, "new")
			require.NoError(t, err, name)
			require.NotNil(t, s.RestingSince(), name)
			assert.WithinDuration(t, ended, *s.RestingSince(), time.Millisecond, name)
		}
	}
}
