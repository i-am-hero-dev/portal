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
	t.Run("a session without a live channel never matches", func(t *testing.T) {
		got := Pick([]eventmodel.Session{sess("a", "worker", "/w", "mac", now.Add(-time.Minute))}, sel, now)
		assert.Nil(t, got.Session)
	})
	t.Run("an empty selector key is not tried", func(t *testing.T) {
		got := Pick(nil, Selector{SessionID: "a"}, now)
		assert.Equal(t, []string{StepID}, got.Tried)
	})
}
