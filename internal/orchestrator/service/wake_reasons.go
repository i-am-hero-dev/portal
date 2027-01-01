package service

import (
	"slices"

	"iamhero.dev/internal/orchestrator/model"
)

// leaveOut notes what text had no room for and what the run was therefore not told.
func (w *wakeUp) leaveOut(events []model.Event) {
	for i := range events {
		switch e := &events[i]; e.Kind {
		case model.EventUnanswered:
			w.unlisted = append(w.unlisted, e.Detail)
		case model.EventUnreviewed, model.EventAgreedAsked:
			w.unnamed = append(w.unnamed, e.TaskKey)
		}
	}
}

// reasons is the same for the log of the run, after text. An unanswered comment or a task in
// review that text did not list is none: else the heartbeat would take it for told.
func (w *wakeUp) reasons() []model.Reason {
	var out []model.Reason
	seats, others := w.split()
	for i := range others {
		r := reason(&others[i])
		r.Asks = w.asks(&others[i])
		out = append(out, r)
	}
	for i := range seats { // late: of a long list the first ones are not kept
		out = append(out, reason(&seats[i]))
	}
	if w.step != "" {
		out = append(out, model.Reason{Kind: w.step})
	}
	if w.silent() {
		out = append(out, model.Reason{Kind: model.EventHeartbeat})
		for i := range w.stuck { // last: of a long list the first ones are not kept
			out = append(out, reason(&w.stuck[i]))
		}
	}
	return slices.DeleteFunc(out, func(r model.Reason) bool {
		return r.Kind == model.EventUnanswered && slices.Contains(w.unlisted, r.Who) ||
			(r.Kind == model.EventUnreviewed || r.Kind == model.EventAgreedAsked) && slices.Contains(w.unnamed, r.TaskKey)
	})
}

func reason(e *model.Event) model.Reason {
	r := model.Reason{Kind: e.Kind, TaskKey: e.TaskKey}
	switch e.Kind {
	case model.EventReviewer, model.EventAsks, model.EventIdle, model.EventStuck, model.EventMessage:
		r.Who = e.SessionID
	case model.EventHoldsMain:
		r.Who = e.SHA
	case model.EventUnanswered, model.EventAgreedAsked:
		r.Who = e.Detail
	case model.EventUnreviewed: // a new next step is news, whenever the task was told before
		if e.ReportOnly {
			r.Who = "report only"
		} else if e.NoCommit {
			r.Who = "no commit"
		}
	case model.EventVerdict, model.EventBack:
		if r.Who = e.AssignedTo; e.Claimed {
			r.Who = "claimed"
		}
		if e.OnHold {
			r.Who = model.WhoHold
		}
	}
	return r
}
