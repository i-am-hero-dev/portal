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
	assert.Equal(t, "task-panel-liveness agent-activity task-changed|any|#task-sheet details[open]", sheetSkip("sessions"))
	assert.Contains(t, sessions, "task-panel-liveness-"+id+" from:body")
	assert.Equal(t, "task-panel-agentnotes task-panel-liveness agent-activity task-changed|busy|#task-sheet", sheetSkip("agent"))
	assert.Equal(t, "task-panel-head task-changed|busy|#task-sheet", sheetSkip("assistant"))
	assert.Contains(t, agent, "task-panel-agentnotes-"+id+" from:body")
	assert.Contains(t, sessions, "fresh-refresh")

	assistant := sheetTrigger("assistant", id)
	assert.Contains(t, assistant, "task-panel-head-"+id+" from:body")
	assert.NotContains(t, assistant, "agent-activity")
}

// HERO-316 review: the guard looks at the add form the button shows; the
// old details[open] guard never blocked once the header stopped being one.
func TestScenarioPushTriggers_OpenFormBlocksThePush(t *testing.T) {
	tr := scenarioPushTriggers("abc")
	assert.Contains(t, tr, "task-changed-abc from:body")
	assert.NotContains(t, tr, "[", "no hx-trigger filter: htmx would eval it")
	assert.Equal(t, "task-panel-scenarios task-changed|any|#scen-add:not([hidden]), #help-scenarios[open]", scenarioPanelSkip)
	assert.NotContains(t, scenarioPanelSkip, "details[open]")
}

func TestQuestionsGuardHoldsNamedPush(t *testing.T) {
	const id = "65f1a2b3c4d5e6f708192a3b"
	assert.Contains(t, questionsTriggers(id), "task-panel-questions-"+id+" from:body")
	assert.Equal(t, "task-panel-questions task-changed|busy|#task-questions", questionsSkip)
}
