package service

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
)

// toldOf are the comments that the run of this wake counts as told, each one listed in it.
func toldOf(t *testing.T, w *wakeUp) []string {
	t.Helper()
	text, log := w.say()
	var out []string
	for _, r := range log.Woke {
		if r.Kind == model.EventUnanswered {
			assert.Contains(t, text, r.Who)
			out = append(out, r.Who)
		}
	}
	return out
}

// A request that the message has no room for is not told: the heartbeat still has it.
func TestPrompt_AnUnlistedUnansweredDecisionIsNotTold(t *testing.T) {
	at := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var all []model.Event
	for n := range 11 {
		all = append(all, model.Event{Kind: model.EventUnanswered, TaskKey: "DEMO-1", Detail: fmt.Sprintf("%024d", n), At: at.Add(time.Duration(n))})
	}
	woke := toldOf(t, &wakeUp{events: all})
	require.NotEmpty(t, woke)
	require.Less(t, len(woke), len(all))
	ran := []model.Run{{Through: at.Add(time.Hour), Log: &model.Log{}}}
	_, ran[0].Log = (&wakeUp{events: all}).say()
	left := slices.DeleteFunc(slices.Clone(all), func(e model.Event) bool { return knows(ran, &e) })
	require.Len(t, left, len(all)-len(woke))
	beat := toldOf(t, &wakeUp{stuck: left, heartbeat: time.Hour})
	require.NotEmpty(t, beat)
	assert.Less(t, len(woke)+len(beat), len(all), "one is still to be told")
}
