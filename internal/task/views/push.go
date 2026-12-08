package views

// Live cards (HERO-38) re-fetch themselves on server push instead of
// polling. The page's stream (static/js/app.js) re-fires the server's
// signals as body events named per task, so a card listens only for its
// own task. These helpers build the matching hx-trigger fragments; taskID
// is always a parsed hex id (never user text), so it is safe in a name.

// offlinePoll is the fallback when the push stream is down
// (window.iamStreamOff is set by app.js): a slow poll, instead of the
// 30-60 s polling the cards used before the stream existed.
const offlinePoll = "every 5m [window.iamStreamOff]"

// offlinePollFast is the same for the liveness line, whose "active" state
// is time-based and was refreshed every minute before.
const offlinePollFast = "every 60s [window.iamStreamOff]"

// pushTriggers: the task changed, or an agent session stored an event for it.
func pushTriggers(taskID string) string {
	return "task-changed-" + taskID + " from:body, agent-activity-" + taskID + " from:body"
}

// pushTriggersIdle is pushTriggers for cards that would lose reader state
// on refresh: the agent-activity refresh is skipped while a session
// transcript is open in the sheet (it would collapse under the reader).
func pushTriggersIdle(taskID string) string {
	return "task-changed-" + taskID + " from:body, agent-activity-" + taskID +
		"[!document.querySelector('#task-sheet details[open]')] from:body"
}

// scenarioPushTriggers refreshes the Scenarios block when the task changes
// (a machine check stored by the waiter, HERO-145), on the freshness dot
// (HERO-239) and by the slow poll while the stream is down, but not while
// the add form is open: a refresh would drop what is being typed.
func scenarioPushTriggers(taskID string) string {
	// The add form is #scen-add, shown by its toggle button (HERO-316; it was
	// a <details> before, and the old guard then never blocked).
	return "fresh-refresh, task-changed-" + taskID + "[!document.querySelector('#scen-add:not([hidden])')] from:body, " + offlinePoll
}

// scenarioPageTriggers refreshes the Scenarios page (HERO-239): the fresh
// dot, a task change pushed by the server (a machine check stored by the
// waiter, a verdict, an edit), or the slow poll while the stream is down.
// An open add or edit form blocks the push so a refresh cannot drop typing.
func scenarioPageTriggers(taskID string) string {
	return "fresh-refresh, task-changed-" + taskID +
		"[!document.querySelector('#scen-split details.t-link-add[open], #scen-split details.t-scen-edit[open]')] from:body, " + offlinePoll
}

// headTriggers refreshes a part of the task page (the head, the
// description) when the server says the task changed, on the slow poll
// while the stream is down, but never while an inline editor inside it is
// open: the edit forms replace the display with a <form>, so busy is the
// selector of such a form (HERO-320).
func headTriggers(taskID, busy string) string {
	// iamFree (app.js) answers "nothing busy" and, when something is,
	// remembers that a push was skipped, so the part refreshes once when
	// focus leaves it (HERO-320 review: no pointless refresh otherwise).
	guard := "[iamFree('" + busy + "')]"
	// Plain task-changed is what app.js fires once after the stream comes
	// back: anything may have changed while it was down.
	return "task-changed-" + taskID + guard + " from:body, task-changed" + guard + " from:body, " + offlinePoll
}
