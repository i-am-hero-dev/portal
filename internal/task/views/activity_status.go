package views

import (
	"strings"

	"iamhero.dev/internal/task/model"
)

// appendStatusAndClaims adds status changes and claim/release entries to
// the activity log, each named by who did it (HERO-66, HERO-67).
func appendStatusAndClaims(ev []ActivityEvent, t *model.Task) []ActivityEvent {
	for _, s := range t.StatusHistory { //nolint:gocritic // 128-byte entries, read-only loop
		text := strings.ReplaceAll(s.From, "_", " ") + " → " + strings.ReplaceAll(s.To, "_", " ")
		if s.Reason != "" {
			text += " (" + s.Reason + ")"
		}
		ev = append(ev, ActivityEvent{At: s.ChangedAt, Source: s.By(), Text: text, Agent: s.ActorType == "agent"})
	}
	for _, c := range t.ClaimLog {
		text := c.Action
		if c.Action == model.ClaimActionReleased && c.Holder != "" && c.Holder != c.Who() {
			text += " the claim of " + c.Holder
		}
		ev = append(ev, ActivityEvent{At: c.At, Source: c.Who(), Text: text, Agent: c.ByType == "agent"})
	}
	return ev
}
