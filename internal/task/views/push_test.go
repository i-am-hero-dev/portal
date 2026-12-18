package views

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSheetTrigger_LiveTabsPushOthersDoNot(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"

	assert.Equal(t, "none", sheetTrigger("activity", id), "the log part refreshes itself")

	agent := sheetTrigger("agent", id)
	assert.Contains(t, agent, "agent-activity-"+id+" from:body")
	assert.Contains(t, agent, "fresh-refresh")
	assert.Contains(t, agent, "poll-offline-5m from:body", "slow poll only while the stream is down")
	assert.NotContains(t, agent, "[", "no hx-trigger filter: htmx would eval it")
	assert.NotContains(t, agent, "every 30s")

	sessions := sheetTrigger("sessions", id)
	assert.Equal(t, "agent-activity|any|#task-sheet details[open]", sheetSkip("sessions"), "an open transcript is not collapsed by a refresh")
	assert.Empty(t, sheetSkip("agent"))
	assert.Contains(t, sessions, "fresh-refresh")

	debug := sheetTrigger("debug", id)
	assert.NotContains(t, debug, "agent-activity")
}

// HERO-316 review: the guard looks at the add form the button shows; the
// old details[open] guard never blocked once the header stopped being one.
func TestScenarioPushTriggers_OpenFormBlocksThePush(t *testing.T) {
	tr := scenarioPushTriggers("abc")
	assert.Contains(t, tr, "task-changed-abc from:body")
	assert.NotContains(t, tr, "[", "no hx-trigger filter: htmx would eval it")
	assert.Equal(t, "task-changed|any|#scen-add:not([hidden])", scenarioPanelSkip)
	assert.NotContains(t, scenarioPanelSkip, "details[open]")
}
