package service

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// A task in review whose line had no room in the message is not in the log either, so the
// next heartbeat names it, however many runs cut it.
func TestWakeText_ACutStepIsNotTold(t *testing.T) {
	now := utc.Now()
	cut := model.Event{Kind: model.EventUnreviewed, TaskKey: "DEMO-2", ReportOnly: true, At: now.Add(-time.Hour)}
	var newer []model.Event
	for n := range 80 {
		newer = append(newer, model.Event{Kind: model.EventVerdict, TaskKey: fmt.Sprintf("DEMO-%d", 100+n), Detail: "ok"})
	}
	var still []model.Event
	for n := range 19 {
		still = append(still, model.Event{Kind: model.EventUnreviewed, TaskKey: fmt.Sprintf("DEMO-%d", 100+n), ReportOnly: true})
	}
	for name, c := range map[string]struct {
		w     wakeUp
		named bool
	}{
		"cut by newer events": {w: wakeUp{events: append([]model.Event{cut}, newer...)}},
		"cut in a heartbeat":  {w: wakeUp{stuck: append(still, cut), mail: post{block: strings.Repeat("x", 2000)}}},
		"listed":              {w: wakeUp{stuck: []model.Event{cut}}, named: true},
	} {
		text, log := c.w.say()
		assert.Equal(t, c.named, strings.Contains(text, "DEMO-2 is in review"), name)
		run := model.Run{Through: now, Log: log}
		before := model.Run{Through: now.Add(-time.Minute), Log: &model.Log{Woke: []model.Reason{{Kind: cut.Kind, TaskKey: cut.TaskKey}}}}
		assert.Equal(t, c.named, knows([]model.Run{before, run, run}, &cut), name)
	}
}

// A run stores the moment it read up to in milliseconds, so the same millisecond is the cutoff.
func TestKeptBack_TheMillisecondOfTheCutoff(t *testing.T) {
	ms := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	at := ms.Add(300 * time.Microsecond)
	assert.True(t, keptBack(&model.Event{Kind: model.EventUnreviewed, At: ms}, at))
	assert.False(t, keptBack(&model.Event{Kind: model.EventUnreviewed, At: ms.Add(-time.Millisecond)}, at))
	assert.False(t, keptBack(&model.Event{Kind: model.EventHoldsMain, At: ms.Add(time.Hour)}, at))
}
