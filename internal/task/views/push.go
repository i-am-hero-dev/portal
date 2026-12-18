package views

// Live cards (HERO-38) re-fetch themselves on server push instead of
// polling. The page's stream (static/js/app.js) re-fires the server's
// signals as body events named per task, so a card listens only for its
// own task. These helpers build the matching hx-trigger fragments; taskID
// is always a parsed hex id (never user text), so it is safe in a name.

// Live cards must not use hx-trigger filter expressions ("name[js]"): htmx
// evaluates them with new Function, which the CSP (no 'unsafe-eval') forbids.
// Two replacements, both in static/js/handlers.js:
//   - the slow poll while the stream is down is a body event that app code
//     fires on a timer only when window.iamStreamOff is set;
//   - "skip this push while an editor is open" is the data-skip-while
//     attribute: "events|mode|selector" (see skipWhile below).

// offlinePoll is the fallback when the push stream is down
// (window.iamStreamOff is set by app.js): a slow poll, instead of the
// 30-60 s polling the cards used before the stream existed.
const offlinePoll = "poll-offline-5m from:body"

// offlinePollFast is the same for the liveness line, whose "active" state
// is time-based and was refreshed every minute before.
const offlinePollFast = "poll-offline-60s from:body"

// skipWhile builds the data-skip-while value of a live card: the push events
// (space separated names; a name also matches "name-<id>") that handlers.js
// drops while the guard holds. mode is "any" (a selector matches), "free"
// (the same, and a skipped push is remembered for one catch-up refresh,
// window.iamFree) or "busy" (a form inside the selector is focused or
// edited, window.iamBusy). Clicks on the freshness dot are never skipped.
func skipWhile(events, mode, selector string) string {
	return events + "|" + mode + "|" + selector
}

// pushTriggers: the task changed, or an agent session stored an event for it.
func pushTriggers(taskID string) string {
	return "task-changed-" + taskID + " from:body, agent-activity-" + taskID + " from:body"
}

// sheetSkip is the data-skip-while value of the task sheet: on the sessions
// tab agent activity does not refresh it while a transcript is open.
func sheetSkip(tab string) string {
	if tab != "sessions" {
		return ""
	}
	return skipWhile("agent-activity", "any", "#task-sheet details[open]")
}

// scenarioPanelSkip and scenarioPageSkip are the data-skip-while values that
// hold the push while the add or edit form is open.
const (
	scenarioPanelSkip = "task-changed|any|#scen-add:not([hidden])"
	scenarioPageSkip  = "task-changed|any|#scen-split details.t-link-add[open], #scen-split details.t-scen-edit[open], #scen-split details.t-sp-ev[open]"
)

// scenarioPushTriggers refreshes the Scenarios block when the task changes
// (a machine check stored by the waiter, HERO-145), on the freshness dot
// (HERO-239) and by the slow poll while the stream is down, but not while
// the add form is open (scenarioPanelSkip): a refresh would drop what is
// being typed.
func scenarioPushTriggers(taskID string) string {
	// The add form is #scen-add, shown by its toggle button (HERO-316; it was
	// a <details> before, and the old guard then never blocked).
	return "fresh-refresh, task-changed-" + taskID + " from:body, " + offlinePoll
}

// scenarioPageTriggers refreshes the Scenarios page (HERO-239): the fresh
// dot, a task change pushed by the server (a machine check stored by the
// waiter, a verdict, an edit), or the slow poll while the stream is down.
// An open add or edit form blocks the push (scenarioPageSkip) so a refresh
// cannot drop typing.
func scenarioPageTriggers(taskID string) string {
	return "fresh-refresh, task-changed-" + taskID + " from:body, " + offlinePoll
}

// headTriggers refreshes a part of the task page (the head, the
// description) when the server says the task changed, on the slow poll
// while the stream is down, but never while an inline editor inside it is
// open: the edit forms replace the display with a <form>, so busy is the
// selector of such a form (HERO-320).
func headTriggers(taskID string) string {
	// Plain task-changed is what app.js fires once after the stream comes
	// back: anything may have changed while it was down.
	return "task-changed-" + taskID + " from:body, task-changed from:body, " + offlinePoll
}

// headSkip is the data-skip-while value of such a part: busy is the selector
// of its inline editor. iamFree (app.js) answers "nothing busy" and, when
// something is, remembers that a push was skipped, so the part refreshes once
// when focus leaves it (no pointless refresh otherwise).
func headSkip(busy string) string {
	return skipWhile("task-changed", "free", busy)
}

// linkPanelSkip holds a push while the add form of the Links panel is
// shown with a focused or edited field: a refresh would drop what is typed.
const linkPanelSkip = "task-changed|busy|#task-links"

// linkPushTriggers refreshes the Links panel when the task changes (every
// link path, MCP or web, publishes task.updated), on the freshness dot and
// by the slow poll while the stream is down. Plain task-changed is what
// app.js fires once after the stream comes back.
func linkPushTriggers(taskID string) string {
	return "fresh-refresh, task-changed-" + taskID + " from:body, task-changed from:body, " + offlinePoll
}

// panelTriggers wakes a part of the page on its own named push
// (task-panel-<panel>-<id>, internal/live), on plain "task-panel" (app.js
// fires it once after the stream comes back) and on the slow poll while the
// stream is down.
func panelTriggers(panel, taskID string) string {
	return "fresh-refresh, task-panel-" + panel + "-" + taskID + " from:body, task-panel from:body, " + offlinePoll
}

// tabPanel is the push that refreshes a task-page tab. History has no named
// push of its own: a status change is a plain task change.
func tabPanel(tab, taskID string) string {
	if tab == "history" {
		return "task-changed-" + taskID + " from:body, task-changed from:body, " + offlinePoll
	}
	return panelTriggers(tab, taskID)
}

// panelBusy holds a push while a form inside the part is focused or edited
// (window.iamBusy): the comment box, the reference or subtask add field.
func panelBusy(event, selector string) string {
	return skipWhile(event, "busy", selector)
}

// deliveryTriggers wakes the Delivery line on its named push, the
// recovery "task-panel" and the offline poll; lazy adds the first load.
func deliveryTriggers(taskID string, lazy bool) string {
	tr := "task-panel-" + PanelDelivery + "-" + taskID + " from:body, task-panel from:body, " + offlinePoll
	if lazy {
		return "load, " + tr
	}
	return tr
}

// PanelDelivery is the name of the Delivery line's push, the same string
// as live.PanelDelivery (views does not import the live package).
const PanelDelivery = "delivery"

// sourceSkip holds the Source row's push while it has a player (a refresh
// would stop the playback) or an expanded quote (it would fold).
const sourceSkip = "task-changed|any|#task-source audio, #task-source video, #task-source details[open]"
