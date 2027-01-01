package runnercli

import (
	"net/http"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// More unanswered tries than any limit on number would have allowed for.
func TestQAResult_LongOutage(t *testing.T) {
	away := slices.Repeat([]error{errAway, hubSays(http.StatusServiceUnavailable, "away"), hubSays(http.StatusTooManyRequests, "wait")}, 70)
	t.Run("the result of the walk", func(t *testing.T) {
		s := newQAStage(t, away...).work()
		require.Len(t, s.hub.posts, len(away)+1)
		assert.Equal(t, s.hub.posts[0], s.hub.posts[len(away)], "the same bytes")
		assert.Empty(t, s.reason())
		assert.False(t, s.hub.early, "exited only after the hub took it")
	})
	t.Run("the reason why there is no walk", func(t *testing.T) {
		s := newQAStage(t, away...)
		s.run.QA.Model = "codex"
		s.work()
		require.Len(t, s.hub.posts, len(away)+1)
		assert.NotEmpty(t, s.hub.result(t, len(away)).NotRun)
		assert.False(t, s.hub.early)
	})
}

func TestQAResult_EndedWhileAway(t *testing.T) {
	s := newQAStage(t, slices.Repeat([]error{errAway}, 100_000)...)
	s.hub.cancelAt = 3
	s.work()
	s.assertEndedByHeartbeat()
	assert.Contains(t, s.reason(), "the round is over")
	s.assertClean()
}

// assertEndedByHeartbeat: the runner went on until a heartbeat was told to cancel, and only
// then reported the run as exited.
func (s *qaStage) assertEndedByHeartbeat() {
	s.t.Helper()
	assert.GreaterOrEqual(s.t, len(s.hub.posts), s.hub.cancelAt)
	assert.Less(s.t, len(s.hub.posts), len(s.hub.answers), "the hub took none")
	assert.True(s.t, s.hub.ended, "the hub cancelled the run")
	assert.False(s.t, s.hub.left, "it did not exit before that")
}

// The runner does not give up on a hub that only fails: the hub ends the run.
func TestQAResult_HubThatKeepsFailing(t *testing.T) {
	for name, model := range map[string]string{"the result of the walk": "", "no walk": "codex"} {
		t.Run(name, func(t *testing.T) {
			s := newQAStage(t, slices.Repeat([]error{hubSays(http.StatusInternalServerError, "broken")}, 100_000)...)
			if model != "" {
				s.run.QA.Model = model
			}
			s.hub.cancelAt = 3
			s.work()
			s.assertEndedByHeartbeat()
			assert.NotEmpty(t, s.reason())
			s.assertClean()
		})
	}
}
