// Package web — contexts_live.go: /contexts keeps itself fresh and puts
// focus back after an edit (HERO-319 UI review).
package web

import (
	"encoding/json"
	"strconv"

	"github.com/gofiber/fiber/v3"
)

// contextsTrigger refreshes the contexts panel on gtd-changed (a local
// action, or the server's push when an agent creates, describes or merges
// a context over MCP), but never while an edit disclosure is open or focus
// is inside the panel: the swap would close the editor or drop focus. The
// panel was just re-rendered by the owner's own action in that case.
const contextsTrigger = "gtd-changed from:body, poll-offline-5m from:body"

// contextsSkip is the data-skip-while value that holds the push while an edit
// disclosure is open or focus is inside the panel (format: see skipWhile in
// internal/task/views/push.go).
// An open help sheet holds it too: the swap would close the dialog while it
// is read, wherever focus went inside it.
const contextsSkip = "gtd-changed poll-offline-5m|any|#contexts details[open], #contexts dialog[open], #contexts :focus"

// done tells the page what happened: gtd-changed for the sidebar, and
// ctx-done for app.js, which moves focus to the element with id focus and
// writes msg into the panel's status line (role=status).
func done(c fiber.Ctx, focus, msg string) {
	// ctx-done comes first on purpose: htmx fires the events in this order,
	// so focus is back inside the panel before gtd-changed, and the panel's
	// own trigger (which skips while focus is inside) does not re-fetch it.
	detail, err := json.Marshal(map[string]string{"focus": focus, "msg": msg})
	if err != nil { // a map of strings always marshals; keep the sidebar refresh anyway
		changed(c)
		return
	}
	c.Set("HX-Trigger-After-Settle", `{"ctx-done":`+string(detail)+`,"gtd-changed":null}`)
}

// usesText is "1 task" or "N tasks".
func usesText(n int64) string {
	if n == 1 {
		return "1 task"
	}
	return strconv.FormatInt(n, 10) + " tasks"
}
