package sessionpick

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/utc"
)

func sess(id, name, cwd, machine string, seen time.Time) eventmodel.Session {
	return eventmodel.Session{SessionID: id, Name: name, Cwd: cwd, Machine: machine, ChannelSeenAt: &seen}
}

func TestPick(t *testing.T) {
	now := utc.Now()
	live := now.Add(-5 * time.Second)
	sel := Selector{SessionID: "a", Name: "worker", Cwd: "/w", Machine: "mac"}

	t.Run("same id wins over a newer session with the same name", func(t *testing.T) {
		got := Pick([]eventmodel.Session{sess("b", "worker", "/w", "mac", now), sess("a", "x", "/x", "mac", live)}, sel, now)
		assert.Equal(t, "a", got.Session.SessionID)
		assert.Equal(t, StepID, got.Step)
	})
	t.Run("title wins over the name Claude Code gave", func(t *testing.T) {
		s := sess("b", "auto name", "/x", "mac", live)
		s.Title = "worker"
		assert.Equal(t, "b", Pick([]eventmodel.Session{s}, sel, now).Session.SessionID)
	})
	t.Run("folder needs the same machine", func(t *testing.T) {
		got := Pick([]eventmodel.Session{sess("b", "other", "/w", "laptop", live)}, sel, now)
		assert.Nil(t, got.Session)
		assert.Equal(t, []string{StepID, StepName, StepCwd}, got.Tried)
	})
	t.Run("a session that replaced a silent one wins over its id", func(t *testing.T) {
		late := now.Add(-2 * time.Minute)
		got := Pick([]eventmodel.Session{sess("a", "worker", "/w", "mac", late), sess("b", "worker", "/w", "mac", live)}, sel, now)
		assert.Equal(t, "b", got.Session.SessionID)
		assert.Equal(t, StepName, got.Step)
	})
	t.Run("a late session still matches when it is the only one", func(t *testing.T) {
		got := Pick([]eventmodel.Session{sess("a", "worker", "/w", "mac", now.Add(-2*time.Minute))}, sel, now)
		assert.Equal(t, "a", got.Session.SessionID)
	})
	t.Run("a session without a live channel never matches", func(t *testing.T) {
		got := Pick([]eventmodel.Session{sess("a", "worker", "/w", "mac", now.Add(-10*time.Minute))}, sel, now)
		assert.Nil(t, got.Session)
	})
	t.Run("an empty selector key is not tried", func(t *testing.T) {
		got := Pick(nil, Selector{SessionID: "a"}, now)
		assert.Equal(t, []string{StepID}, got.Tried)
	})
}
