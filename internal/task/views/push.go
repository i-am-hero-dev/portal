package views

import "iamhero.dev/pkg/utc"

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
// drops while the guard holds. mode is "any" (a selector matches) or
// "busy" (a form inside the selector is focused or
// edited, window.iamBusy). Clicks on the freshness dot are never skipped.
func skipWhile(events, mode, selector string) string {
	return events + "|" + mode + "|" + selector
}

// sheetSkip holds live pushes while a session row is open or a form in the
// Agent or Assistant tab is in use. The held refresh is replayed when the guard clears.
func sheetSkip(tab string) string {
	const events = "task-panel-liveness agent-activity task-changed"
	switch tab {
	case "sessions":
		return skipWhile(events, "any", "#task-sheet details[open]")
	case "agent":
		return skipWhile("task-panel-agentnotes "+events, "busy", "#task-sheet")
	case "assistant": // a message being written, or its files on their way
		return skipWhile("task-panel-head task-changed", "busy", "#task-sheet")
	default:
		return ""
	}
}

// scenarioPanelSkip and scenarioPageSkip are the data-skip-while values that
// hold the push while the add or edit form is open. The page also waits for a verdict: from
// the note being typed to the refusal shown, or new answers would slip under the owner's click.
const (
	scenarioPanelSkip = "task-panel-scenarios task-changed|any|#scen-add:not([hidden]), #help-scenarios[open]"
	scenarioPageSkip  = "task-panel-scenarios task-changed|any|#scen-split details.t-link-add[open], #scen-split details.t-scen-edit[open], #scen-split details.t-sp-ev[open], " +
		".t-scen-judge .t-scen-vin:not(:placeholder-shown), .t-scen-judge.htmx-request, .t-scen-judge .t-form-error, .t-hold-dlg[open]"
)

// scenarioPushTriggers refreshes the Scenarios block when the task changes
// (a machine check stored by the waiter, HERO-145), on the freshness dot
// (HERO-239) and by the slow poll while the stream is down, but not while
// the add form is open (scenarioPanelSkip): a refresh would drop what is
// being typed.
func scenarioPushTriggers(taskID string) string {
	// The add form is #scen-add, shown by its toggle button (HERO-316; it was
	// a <details> before, and the old guard then never blocked).
	return fieldTriggers("scenarios", taskID)
}

// scenarioPageTriggers refreshes the Scenarios page (HERO-239): the fresh
// dot, a task change pushed by the server (a machine check stored by the
// waiter, a verdict, an edit), or the slow poll while the stream is down.
// An open add or edit form blocks the push (scenarioPageSkip) so a refresh
// cannot drop typing.
func scenarioPageTriggers(taskID string) string {
	return fieldTriggers("scenarios", taskID)
}

// HeadTriggers refreshes a part of the task page (the head, the
// description) when the server says the task changed, on the slow poll
// while the stream is down, but never while an inline editor inside it is
// open: the edit forms replace the display with a <form>, so busy is the
// selector of such a form (HERO-320).
func HeadTriggers(taskID string) string {
	return fieldTriggers("head", taskID)
}

// fieldTriggers refreshes a fragment on its named push or the task fallback.
func fieldTriggers(panel, taskID string) string {
	// Plain task-changed is what app.js fires once after the stream comes
	// back: anything may have changed while it was down.
	return "fresh-refresh, task-panel-" + panel + "-" + taskID + " from:body, task-changed-" + taskID + " from:body, task-changed from:body, " + offlinePoll
}

// HeadSkip is the data-skip-while value of such a part: busy is the selector
// of its inline editor. The push is replayed after focus leaves the editor.
func HeadSkip(busy string) string {
	return skipWhile("task-panel-head task-panel-description task-panel-dependency task-changed", "any", busy)
}

// linkPanelSkip holds a push while the add form of the Links panel is
// shown with a focused or edited field: a refresh would drop what is typed.
const linkPanelSkip = "task-panel-links task-changed|busy|#task-links"

// linkPushTriggers refreshes the Links panel when the task changes (every
// link path, MCP or web, publishes task.updated), on the freshness dot and
// by the slow poll while the stream is down. Plain task-changed is what
// app.js fires once after the stream comes back.
func linkPushTriggers(taskID string) string {
	return fieldTriggers("links", taskID)
}

// panelTriggers wakes a part of the page on its own named push
// (task-panel-<panel>-<id>, internal/live), on plain "task-panel" (app.js
// fires it once after the stream comes back) and on the slow poll while the
// stream is down.
func panelTriggers(panel, taskID string) string {
	return "fresh-refresh, task-panel-" + panel + "-" + taskID + " from:body, task-panel from:body, " + offlinePoll
}

// subtaskTriggers adds the push that says that the tier file of a listed
// subtask's project was read (the rows show tier chips), and the pushes of the
// tasks that open subtasks wait for.
func subtaskTriggers(parentID string, subtasks []TaskItem) string {
	out := panelTriggers("subtasks", parentID) + waitTriggers(subtasks...) + timeoutTrigger(utc.Now(), subtasks...)
	seen := map[string]bool{}
	for i := range subtasks {
		if p := subtasks[i].ProjectID; subtasks[i].Tier != nil && p != "" && !seen[p] {
			seen[p] = true
			out += ", tiers-changed-" + p + " from:body"
		}
	}
	if len(seen) > 0 {
		out += ", tiers-changed from:body"
	}
	return out
}

// tabPanel is the push that refreshes a task-page tab. History also accepts
// the legacy task change from older publishers.
func tabPanel(tab, taskID string) string {
	if tab == "history" {
		return fieldTriggers("history", taskID)
	}
	return panelTriggers(tab, taskID)
}

// panelBusy holds a push while a form inside the part is focused or edited
// (window.iamBusy): the comment box, the reference or subtask add field.
func panelBusy(event, selector string) string {
	return skipWhile(event, "busy", selector)
}

// deliveryTriggers wakes the Delivery line on its named push, the
// recovery "task-panel" and the offline poll.
func deliveryTriggers(taskID string) string {
	return "task-panel-" + PanelDelivery + "-" + taskID + " from:body, task-panel from:body, " + offlinePoll
}

// PanelDelivery is the name of the Delivery line's push, the same string
// as live.PanelDelivery (views does not import the live package).
const PanelDelivery = "delivery"

// sourceSkip holds the Source row's push while it has a player (a refresh
// would stop the playback) or an expanded quote (it would fold).
const sourceSkip = "task-panel-source task-changed|any|#task-source audio, #task-source video, #task-source details[open]"
