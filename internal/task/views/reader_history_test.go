package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

func historyReaders() map[string]Reader {
	return map[string]Reader{
		"you":            {ID: "bob"},
		"Bob":            {ID: "alice", Names: map[string]string{"bob": "Bob"}},
		"another member": {ID: "alice"},
	}
}

// Link, source and hold entries follow their reader; agent, system and older ones read as stored.
func TestActivity_LinksAndHoldsFollowTheirReader(t *testing.T) {
	t0 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	at := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	task := &model.Task{CreatedAt: t0, LinkHistory: []model.LinkChange{
		{Label: "old", By: "you", At: at(1)},
		{Label: "bot", By: "work agent", At: at(2)},
		{Label: "spec", By: "you", ByID: "bob", At: at(3)},
		{Label: "call", Source: true, By: "you", ByID: "bob", At: at(4)},
	}, HeldLog: []model.HeldChange{
		{Text: "waits", By: "you", ByID: "bob", At: at(5)},
		{Ended: true, By: "system", At: at(6)},
	}}
	assert.Equal(t, []string{"bob"}, Others("alice", ActivityPeople(task, nil)))
	for want, reader := range historyReaders() {
		ev := BuildActivity(task, nil, reader)
		require.Len(t, ev, 7)
		var sources []string
		var agents []bool
		for _, e := range ev[:6] { // newest first; the last one is "created"
			sources, agents = append(sources, e.Source), append(agents, e.Agent)
		}
		assert.Equal(t, []string{"system", want, want, want, "work agent", "you"}, sources)
		assert.Equal(t, []bool{false, false, false, false, true, false}, agents)
		assert.Equal(t, want+" set source call", evTitle(ev[2]))
	}
}

func TestScenarioHistory_FollowsItsReader(t *testing.T) {
	t0 := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	task := &model.Task{Scenarios: []model.Scenario{{ID: "S1", Text: "Scenario: one\n  Then a"}}, ScenarioHistory: []model.ScenarioChange{
		{ID: "S1", Action: model.ScenarioAdded, By: "work agent", At: t0},
		{ID: "S1", Action: model.ScenarioEdited, By: "you", At: t0.Add(time.Minute)},
		{ID: "S1", Action: model.ScenarioAcceptedLog, By: "you", ByID: "bob", At: t0.Add(2 * time.Minute)},
	}}
	for want, reader := range historyReaders() {
		d := NewScenarioPageData(task, "S1", "history", t0)
		assert.Equal(t, []string{"bob"}, Others("alice", d.ScenarioPeople()))
		d.NameHistory(reader)
		rows := d.Sheet.History
		require.Len(t, rows, 3)
		assert.Equal(t, []string{want, "you", "work agent"}, []string{rows[0].By, rows[1].By, rows[2].By})
		assert.Equal(t, []bool{false, false, true}, []bool{rows[0].Agent, rows[1].Agent, rows[2].Agent})
	}
}
