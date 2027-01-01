package views

import (
	"strings"

	"iamhero.dev/internal/task/model"
)

// appendStatusAndClaims adds status changes and claim/release entries to
// the activity log, each named by who did it, as reader sees them.
func appendStatusAndClaims(ev []ActivityEvent, t *model.Task, reader Reader) []ActivityEvent {
	for i := range t.StatusHistory {
		s := &t.StatusHistory[i]
		text := strings.ReplaceAll(s.From, "_", " ") + " → " + strings.ReplaceAll(s.To, "_", " ")
		if s.Reason != "" {
			text += " (" + s.Reason + ")"
		}
		ev = append(ev, ActivityEvent{At: s.ChangedAt, Source: reader.label(statusPerson(s), s.By()), Text: text, Agent: s.ActorType == "agent"})
	}
	for i := firstShownClaim(t); i < len(t.ClaimLog); i++ { // the whole log says who a holder was
		c := &t.ClaimLog[i]
		text := c.Action
		if of, other := releasedOf(t.ClaimLog, i); other {
			text += " the claim of " + reader.label(of, c.Holder)
		}
		ev = append(ev, ActivityEvent{At: c.At, Source: reader.label(eventPerson(c), c.Who()), Text: text, Agent: c.ByType == "agent"})
	}
	return ev
}
