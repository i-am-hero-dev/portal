package reaction_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// oldActor handed the task over at 3:39 under an id that no session names. In the pause of
// its claim, at 3:15, the session answered with another model.
func oldActor(ivs ...eventmodel.Interval) *held {
	const id = "tok#1-2"
	return &held{
		intervals: ivs,
		claims:    []taskmodel.ClaimSpan{{ActorID: id, From: clock(3, 0, 0), To: clock(3, 40, 0), Own: true}},
		by:        []reaction.Reporter{{ID: id, At: clock(3, 39, 0)}},
		usage: []eventmodel.SessionUsage{used(claude,
			said(clock(3, 0, 0), opus), said(clock(3, 15, 0), sonnet), said(clock(3, 29, 0), opus), said(clock(3, 45, 0), opus))},
	}
}

func TestAuthors_AnOldActorID(t *testing.T) {
	for name, ivs := range map[string][]eventmodel.Interval{
		"one interval": {interval(claude, clock(3, 0, 0), clock(3, 40, 0))},
		"a pause":      {interval(claude, clock(3, 0, 1), clock(3, 10, 0)), interval(claude, clock(3, 20, 0), clock(3, 40, 1))},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := oldActor(ivs...).authors(t, clock(3, 30, 0))
			require.NoError(t, err)
			assert.ElementsMatch(t, []string{opus, sonnet}, got.Main, "what was answered in a pause counts")
		})
	}
}

func TestAuthors_AnOldActorIDThatNothingTies(t *testing.T) {
	for name, change := range map[string]func(h *held){
		"no session held the task": func(h *held) { h.intervals = nil },
		"two sessions held it": func(h *held) {
			h.intervals = append(h.intervals, interval(codex, clock(2, 0, 0), clock(4, 0, 0)))
		},
		"an older interval that was never closed": func(h *held) {
			h.intervals = []eventmodel.Interval{{SessionID: claude, From: clock(1, 0, 0)}}
		},
		"the interval is still open":   func(h *held) { h.intervals[0].To = nil },
		"the interval started later":   func(h *held) { h.intervals[0].From = clock(3, 10, 0) },
		"the interval ended earlier":   func(h *held) { h.intervals[0] = interval(claude, clock(3, 0, 0), clock(3, 39, 30)) },
		"the claim is another actor's": func(h *held) { h.claims[0].ActorID = "tok#1-20" },
		"the actor gave no name":       func(h *held) { h.claims[0].ActorID, h.by[0].ID = "tok", "tok" },
		"the claim ran out":            func(h *held) { h.claims[0].Own = false },
		"handed over after the claim":  func(h *held) { h.by[0].At = clock(3, 41, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			h := oldActor(interval(claude, clock(3, 0, 0), clock(3, 40, 0)))
			change(h)
			_, err := h.authors(t, clock(3, 30, 0))
			require.ErrorIs(t, err, reaction.ErrAuthorUnknown)
		})
	}
}
