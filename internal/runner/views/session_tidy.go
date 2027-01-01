package views

import (
	"maps"
	"slices"
	"strings"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/model"
)

// tidy shows what several events say about one thing as one row: the answer of
// a turn comes as a message and again with the end of the turn, and the end of
// an agent as "stopped" and "exited". The newer row stays, so an open page gets
// it. It also finds the answer of the run. Events are the newest first.
func (d *SessionData) tidy() {
	gone := map[int]bool{}
	last, worked := -1, false
	for i := range d.Events {
		l := &d.Events[i]
		switch l.kind {
		case agent.EventSent, agent.EventText, agent.EventToolUse:
			worked = worked || last < 0
		case agent.EventExited:
			if j := d.before(i, agent.EventStopped, agent.EventStarted, agent.EventExited); j >= 0 {
				l.end(d.Events[j].Text)
				gone[j] = true
			}
		case agent.EventTurnEnd:
			// Only a text of this turn: not of an earlier process or request.
			said := d.before(i, agent.EventText, agent.EventTurnEnd, agent.EventSent, agent.EventStarted, agent.EventStopped, agent.EventExited)
			same := said >= 0 && strings.TrimSpace(d.Events[said].Text) == strings.TrimSpace(l.Text)
			if same {
				gone[said] = true
			}
			if last < 0 {
				last = i
				if strings.TrimSpace(l.Text) == "" && said >= 0 && !l.Failed {
					last = said // Codex ends a turn without its text
				}
				d.Events[last].Whole, d.Events[last].openedAt = true, l.Seq
			}
		}
	}
	if last >= 0 && !worked && !model.IsLive(d.Run.State) {
		d.Answer = answerOf(d.Events[last])
	}
	var rows []sessionLine
	for i := range d.Events {
		if !gone[i] {
			rows = append(rows, d.Events[i])
		} else if n := len(rows); n > 0 { // the row that took it in is newer
			rows[n-1].under = append(rows[n-1].under, d.Events[i].Seq)
		}
	}
	d.Events = rows
}

// answerOf returns nil when the last turn said nothing and did not fail.
func answerOf(l sessionLine) *sessionLine { //nolint:gocritic // a copy: the row keeps its own text
	if strings.TrimSpace(l.Text) == "" {
		if !l.Failed {
			return nil
		}
		l.Text = "The last turn ended with an error and gave no answer."
	}
	l.fold()
	return &l
}

// before finds the nearest older row of a kind, -1 when one of stops comes first.
func (d *SessionData) before(i int, kind agent.EventKind, stops ...agent.EventKind) int {
	for j := i + 1; j < len(d.Events); j++ {
		switch k := d.Events[j].kind; {
		case k == kind:
			return j
		case slices.Contains(stops, k):
			return -1
		}
	}
	return -1
}

// end names the end of an agent that was stopped on purpose. The row gets
// another id: a page that has it without the reason must not keep it.
func (l *sessionLine) end(why string) {
	switch why = strings.TrimSpace(why); why {
	case "detach":
		return // "detached" says it
	case "stop", "":
		why = "stopped"
	case "release":
		why = "released"
	case "close":
		why = "closed"
	}
	l.ID += "-end"
	l.Label = "ended (" + why + ")"
}

// keepHoles moves the gaps before a row that is not shown to the next newer one.
func (d *SessionData) keepHoles(missing map[int64][]model.MissingEvents) map[int64][]model.MissingEvents {
	out := maps.Clone(missing)
	for i := range d.Events {
		for _, seq := range d.Events[i].under {
			if holes := out[seq]; len(holes) > 0 {
				into := d.Events[i].Seq
				out[into] = slices.Concat(out[into], holes)
			}
		}
	}
	return out
}

// AnswerVersion changes with the answer on top of the page.
func (d *SessionData) AnswerVersion() string {
	if d.Answer == nil {
		return ""
	}
	return d.Answer.ID
}
