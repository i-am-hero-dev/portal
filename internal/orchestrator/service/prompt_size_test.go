package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

// The hub writes the first message itself, so the limit for what a person types
// (runner/service.MaxMessage) is not its limit. A runner of any version reads
// an answer of up to 1 MB. The page of the session shows an event whole up to
// MaxSessionEventBytes: that is the limit here, with the rules in the message
// for an old runner, a full list of events and a long queue.
func TestPrompt_TheLongestIsShownWhole(t *testing.T) {
	for name, id := range map[string]func(n int) string{
		"the ids of Claude Code": func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) },
		"the longest ids":        func(n int) string { return fmt.Sprintf("%0128d", n) }, // agentevent/model takes no longer one
	} {
		t.Run(name, func(t *testing.T) {
			set, mv, w := &model.Settings{}, &orchestrator.Moves{NobodyRead: true}, &wakeUp{}
			for n := range model.MaxSessions {
				set.Sessions = append(set.Sessions, id(n))
				mv.Free = append(mv.Free, id(n))
			}
			for n := range 2 * maxNamed {
				key := fmt.Sprintf("DEMO-%d", 1000+n)
				mv.Nobody = append(mv.Nobody, orchestrator.Unassigned{TaskKey: key, Priority: "critical"})
				mv.Tasks = append(mv.Tasks, orchestrator.Handed{TaskKey: key, SessionID: id(n)})
				w.events = append(w.events, model.Event{Kind: model.EventUntaken, TaskKey: key, SessionID: id(n), Status: "in_progress"})
			}
			wake, _ := w.text()
			// JSON makes the title of the goal longer, twice.
			// Of each kind one cannot be read, which takes more words.
			open := &chosen{tasks: known{open: set.Sessions[:len(set.Sessions)-2], unread: true}, reviews: known{unread: true}}
			run, err := prompt("DEMO", open, &orchestrator.State{Settings: set}, &taskmodel.Task{Key: "DEMO-1", Title: strings.Repeat("<", 200)}, mv, &model.Run{Turn: model.Turn{State: strings.Repeat("s", maxState)}}, wake)
			require.NoError(t, err)
			assert.Contains(t, run, mv.Tasks[0].TaskKey+" waits unclaimed for session "+id(0))
			assert.Contains(t, run, "Nobody has: DEMO-1000 critical; DEMO-1001 critical; ")
			assert.Contains(t, run, " more: read `list_tasks` with `project_key` DEMO.\n")
			assert.Contains(t, run, "Free now: "+strings.Join(mv.Free, ", "))
			assert.Contains(t, run, "DEMO-1119 was not taken in time by session "+id(119), "the newest event stays")
			waits, events := strings.Count(run, " waits unclaimed for "), strings.Count(run, " was not taken in time ")
			assert.Contains(t, run, fmt.Sprintf("; %d more tasks wait like this: read work_in_flight. Free", 120-waits))
			assert.Contains(t, run, fmt.Sprintf(`"%d older events are not listed`, 120-events))
			if len(id(0)) < 128 { // no agent makes ids that long: there the rules count as the system prompt they are
				run = rules + "\n" + run
			}
			sent, err := json.Marshal(run)
			require.NoError(t, err)
			t.Logf("rules %d, run %d, sent %d, %d to move, %d events", len(rules), len(run), len(sent), waits, events)
			assert.Less(t, len(sent), proto.MaxSessionEventBytes-1024, "the event has fields around the text")
		})
	}
}

// What stands still and the events share one limit.
func TestWakeText_StaysWithinItsBytes(t *testing.T) {
	w := &wakeUp{goal: "DEMO-1", heartbeat: 30 * 60e9}
	for n := range 100 {
		w.stuck = append(w.stuck, model.Event{Kind: model.EventStuck, TaskKey: fmt.Sprintf("DEMO-%d", 100+n), SessionID: strings.Repeat("s", 128)})
	}
	text, _ := w.text()
	named := strings.Count(text, "may be stuck")
	assert.Contains(t, text, "DEMO-100 may be stuck", "the first ones stay")
	assert.Contains(t, text, fmt.Sprintf("; %d more are not listed: read work_in_flight", 100-named))
	assert.Less(t, len(text), maxWakeText+400)
}
