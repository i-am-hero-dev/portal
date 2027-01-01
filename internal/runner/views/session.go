package views

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/a-h/templ"
	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/model"
)

// SessionData describes the session page.
type SessionData struct {
	Run      *model.Run
	Caps     agent.Capabilities
	Offline  bool
	LastSeen time.Time
	Cost     string
	Events   []sessionLine
	// Answer is what the run ended with, nil while it works or without one.
	Answer *sessionLine
	// SameAnswer: the page already shows it.
	SameAnswer bool
	// WokenBy says what started the run of an orchestrator, nil for another run.
	WokenBy       templ.Component
	Cursor, After int64
	// From is the oldest line the open page has.
	From      int64
	More      bool
	History   string
	Missing   map[int64][]model.MissingEvents
	Approvals ApprovalsData
	// SameApprovals: the page already shows these cards.
	SameApprovals bool
	// SameGoal: the page already shows this goal and what became of it.
	SameGoal bool
	// TakeOver is what the page offers; SameTakeOver: it already shows it.
	TakeOver     SessionTakeOverData
	SameTakeOver bool
	Messages     MessagesData
	// MessagesChange is what a refresh has to redraw of them.
	MessagesChange MessagesUpdate
}

// SessionListVersion is in every refresh. A page opened before the list changed
// its rows sends an older one and gets the whole list.
const SessionListVersion = "3"

// StoredSession uses only provider-neutral fields. Never render raw provider
// messages, tool arguments or partially decoded JSON.
func StoredSession(r *model.Run, rows []model.SessionEvent, caps agent.Capabilities, offline bool) SessionData {
	d := SessionData{Run: r, Caps: caps, Offline: offline}
	var recent float64
	for i := len(rows) - 1; i >= 0; i-- {
		row := rows[i]
		key := row.Key
		if key == "" {
			key = fmt.Sprintf("h:%d", row.Seq)
		}
		hash := sha256.Sum256([]byte(key))
		line := sessionLine{ID: fmt.Sprintf("row-%s-%x", r.ID.Hex(), hash[:16]), Seq: row.Seq, Label: "Event"}
		var e agent.Event
		switch {
		case row.Truncated:
			line.Text = "Event cut at the storage limit"
		case json.Unmarshal([]byte(row.Payload), &e) != nil:
			line.Text = "Event unavailable"
		default:
			line.kind = e.Kind
			line.describe(&e)
			if e.Kind == agent.EventTurnEnd && e.Turn != nil && e.Turn.CostUSD > 0 {
				recent += e.Turn.CostUSD
			}
		}
		d.Events = append(d.Events, line)
	}
	d.tidy()
	for i := range d.Events {
		d.Events[i].fold()
	}
	d.Cost = sessionCost(r, recent, len(rows))
	return d
}

func (d *SessionData) triggers() string {
	triggers := fmt.Sprintf("run-changed-%[1]s from:body, session-changed-%[1]s from:body, session-open from:body, run-changed from:body, fresh-refresh, poll-offline-30s from:body", d.Run.TaskID.Hex())
	if d.More {
		triggers += ", load delay:100ms"
	}
	return triggers
}

func sessionCost(r *model.Run, recent float64, n int) string {
	cost := model.CostOf(r.Steps)
	for _, s := range r.Steps {
		if s.CostUSD != nil && (s.Name == "agent" || s.Name == "review") {
			if cost.Unknown > 0 {
				return fmt.Sprintf("≥ $%.4f", cost.USD)
			}
			return fmt.Sprintf("$%.4f", cost.USD)
		}
	}
	// Turns that ended before the hub summed them are only in the events.
	if total := r.Hosted.CostUSD; total > 0 && total >= recent {
		if !r.Hosted.CostWhole {
			return fmt.Sprintf("≥ $%.4f", total)
		}
		return fmt.Sprintf("$%.4f", total)
	}
	if recent > 0 {
		if n == 1 {
			return fmt.Sprintf("$%.4f · from the last event", recent)
		}
		return fmt.Sprintf("$%.4f · from the last %d events", recent, n)
	}
	return "Not reported"
}

// Window locates missing history independently of the display order.
func (d *SessionData) Window(p model.SessionPage) {
	d.Cursor, d.More, d.Missing = p.Cursor, p.More, d.keepHoles(p.Missing)
	switch {
	case p.Expired && p.Start == 0:
		d.History = "Stored history expired."
	case p.Expired:
		d.History = fmt.Sprintf("History before #%d expired.", p.Start)
	case p.Start > 1:
		d.History = d.missingText(model.MissingEvents{First: 1, Last: p.Start - 1})
	case d.Offline && d.Run.KeeperSession && len(p.Rows) == 0:
		d.History = "No events received · runner offline"
	}
}

func (d *SessionData) missingText(g model.MissingEvents) string {
	label := fmt.Sprintf("Event #%d", g.First)
	if g.First != g.Last {
		label = fmt.Sprintf("Events #%d–#%d", g.First, g.Last)
	}
	label += " not received"
	if d.Offline {
		label += " · runner offline"
	}
	return label
}
