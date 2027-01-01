package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// A busy session that asks gets a run at once, one for each request that is news.
func TestWake_ASessionAsksForWork(t *testing.T) {
	s := newAsking(t)
	got := s.ask("s1", 2)
	assert.Equal(t, "DEMO", got.ProjectKey)
	assert.False(t, got.Earlier)
	s.stored("s1", 2)
	s.look()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "session s1 asks for work (2)")
	s.end(false) // it died: the next one is told again
	s.skip += 2 * time.Minute
	s.wake()
	require.Len(t, s.texts, 3)
	assert.Contains(t, s.woke(), "session s1 asks for work (2)")
	s.end(true)

	// It got nothing and asks again too soon.
	s.skip += 3 * time.Minute
	s.told = true
	assert.True(t, s.ask("s1", 1).Earlier)
	s.look()
	require.Len(t, s.texts, 3)
	s.skip += 10 * time.Minute
	assert.False(t, s.ask("s1", 1).Earlier)
	s.stored("s1", 1)
	s.look()
	require.Len(t, s.texts, 4)
	assert.Contains(t, s.woke(), "session s1 asks for work (1)")

	// It got a task: the next request is a new one, however soon.
	s.skip += time.Second
	s.got = 1
	s.end(true)
	s.skip += soon
	assert.False(t, s.ask("s1", 1).Earlier)
	s.stored("s1", 1)
	s.look()
	require.Len(t, s.texts, 5)
}

// A request that nobody would answer is refused with the reason, and nothing is stored: the
// mock takes no Put.
func TestAsk_NobodyGivesWork(t *testing.T) {
	s := newAsking(t)
	set := func(change func(*model.Settings)) []model.Settings {
		out := s.set
		out.Sessions = []string{"s1"}
		change(&out)
		return []model.Settings{out}
	}
	for want, using := range map[string][]model.Settings{
		"is paused by the owner":       set(func(x *model.Settings) { x.Paused = true }),
		"is off":                       set(func(x *model.Settings) { x.On = false }),
		"only for reviews":             set(func(x *model.Settings) { x.Sessions, x.Reviewers = nil, []string{"s1"} }),
		"no orchestrator lists this s": {},
	} {
		s.using = using
		_, err := s.svc.RequestWork(s.ctx, "s1", 1)
		require.ErrorContains(t, err, want)
	}
	s.using = nil
	for _, slots := range []int{-1, 0, 6} {
		_, err := s.svc.RequestWork(s.ctx, "s1", slots)
		require.ErrorContains(t, err, "1 to 5")
	}
	assert.Empty(t, s.put)
}

// A request from before the orchestrator was switched off and on is made anew: nothing
// older than that is read.
func TestWake_ASessionAsksForWorkAndRenewsAClaim(t *testing.T) {
	s := newAsking(t)
	s.ask("s1", 1)
	s.stored("s1", 1)
	s.skip += time.Second
	assert.True(t, s.ask("s1", 1).Earlier, "it got nothing: the request stands")
	s.look()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), "session s1 asks for work (1)")
	s.end(true)

	s.skip += time.Minute
	s.set.OnAt, s.read.own = s.now(), nil // no own run since it is on again
	s.skip += time.Second
	assert.False(t, s.ask("s1", 1).Earlier)
	s.putWas(s.project, "s1", 1)
}
