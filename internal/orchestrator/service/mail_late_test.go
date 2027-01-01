package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
)

// The message has a time before the last look, and its write ended after it.
func TestWake_AMessageStoredLateIsStillRead(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	tick := model.Turn{Session: bson.NewObjectID()}
	done := model.Turn{Session: tick.Session, Done: true}
	for name, c := range map[string]struct {
		given, read, stopped bool
		turn                 model.Turn
	}{
		"no run was given it":      {},
		"a finished run was":       {given: true, read: true},
		"a stopped run was":        {given: true, stopped: true}, // handled for its events, never exited well
		"a finished tick was":      {given: true, read: true, turn: done},
		"done, and stopped later":  {given: true, read: true, stopped: true, turn: model.Turn{Done: true}},
		"the turn of a tick never": {given: true, turn: tick}, // though its session ended well later
	} {
		t.Run(name, func(t *testing.T) {
			r := newMailRig(t, now.Add(-time.Hour))
			before := model.Run{RunID: bson.NewObjectID(), At: now.Add(-time.Minute), Through: now.Add(-time.Minute), Turn: c.turn}
			if c.given {
				id, err := bson.ObjectIDFromHex(message(1, now, "").Detail)
				require.NoError(t, err)
				before.Letters = []bson.ObjectID{id}
			}
			r.runs, r.handled = []model.Run{before}, []bson.ObjectID{before.RunID}
			r.stopped = c.stopped
			r.look(t)
			if c.read {
				assert.Empty(t, r.prompts)
				return
			}
			require.Len(t, r.prompts, 1)
			assert.Contains(t, r.prompts[0], `"text":"please look"`)
		})
	}
}

// The settings are read again before the start: by then they are another person's.
func TestWake_ANewOwnerDoesNotGetTheMessagesOfTheOld(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	r := newMailRig(t, now.Add(-time.Minute))
	r.onRead = func() { r.set.OwnerID = "bob" }
	next := r.look(t)
	assert.Empty(t, r.prompts)
	assert.Empty(t, r.runs, "no run is recorded")
	assert.Equal(t, now.Add(settle), next.At, "looked at again at once")
}
