// Package mcpserver — types_history.go returns who changed a task's status
// and who claimed or released it, so an agent can tell why its task moved
// or its claim is gone (HERO-66, HERO-67).
package mcpserver

import (
	"time"

	"iamhero.dev/internal/task/model"
)

// historyLimit bounds the history entries get_task returns.
const historyLimit = 10

// StatusChangeView is one status change in get_task.
type StatusChangeView struct {
	From string `json:"from"`
	To   string `json:"to"`
	// By is the agent name, "you" (the owner), "system", or "unknown" for
	// changes recorded before actors were stored.
	By     string `json:"by"`
	ByType string `json:"by_type,omitempty"`
	At     string `json:"at"`
	Reason string `json:"reason,omitempty"`
}

// ClaimEventView is one claim or release in get_task.
type ClaimEventView struct {
	Action string `json:"action"`
	By     string `json:"by"`
	ByType string `json:"by_type,omitempty"`
	Holder string `json:"holder,omitempty"`
	At     string `json:"at"`
}

// statusHistoryView returns the newest historyLimit changes, newest first.
func statusHistoryView(h []model.StatusChange) []StatusChangeView {
	var out []StatusChangeView
	for i := len(h) - 1; i >= 0 && len(out) < historyLimit; i-- {
		c := h[i]
		out = append(out, StatusChangeView{
			From: c.From, To: c.To, By: c.By(), ByType: c.ActorType,
			At: c.ChangedAt.UTC().Format(time.RFC3339), Reason: c.Reason,
		})
	}
	return out
}

// claimLogView returns the newest historyLimit claim events, newest first.
func claimLogView(log []model.ClaimEvent) []ClaimEventView {
	var out []ClaimEventView
	for i := len(log) - 1; i >= 0 && len(out) < historyLimit; i-- {
		e := log[i]
		out = append(out, ClaimEventView{
			Action: e.Action, By: e.Who(), ByType: e.ByType, Holder: e.Holder,
			At: e.At.UTC().Format(time.RFC3339),
		})
	}
	return out
}
