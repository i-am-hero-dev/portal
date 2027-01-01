package reaction_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reaction"
)

// The task was opened again when another one was released, and let go two seconds
// later: such an interval ends before its From.
func TestClaudePick_ReopenedAndEndedSoon(t *testing.T) {
	reopened := clock(3, 10, 0)
	h := held{intervals: []eventmodel.Interval{interval(claude, eventmodel.StartAfter(reopened), reopened.Add(2*time.Second))}}
	h.usage = []eventmodel.SessionUsage{used(claude, said(reopened.Add(-10*time.Second), opus), said(reopened.Add(3*time.Second), sonnet))}
	h.usage[0].UpdatedAt = reopened.Add(time.Minute)
	got, err := h.pick(t, reopened.Add(time.Second))
	require.NoError(t, err)
	assert.Equal(t, sonnet, got, "the answer after its end is of no work on it")

	cut := reopened.Add(time.Second)
	h.usage[0].From = &cut
	_, err = h.pick(t, reopened.Add(time.Second))
	require.ErrorIs(t, err, reaction.ErrPickUnknown, "its first answers were left out")
}
