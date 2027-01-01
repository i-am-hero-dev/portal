package model

import (
	"maps"
	"slices"
)

// asksForStep: a run that is woken by it has something to do on the task, or a reason to
// write down. EventReady and EventReview do when Reason.Asks says so. The other kinds are
// news, or iamhero acts on them by itself.
var asksForStep = map[EventKind]bool{
	EventVerdict: true, EventBack: true, EventAnswer: true, EventCommand: true, EventPosition: true, EventUntaken: true, EventDeclined: true, EventNoVerdict: true, EventRead: true, EventUnread: true, EventUnanswered: true, EventAgreedAsked: true,
	EventStuck: true, EventRunOver: true, EventUnreviewed: true, EventUnclosed: true, EventUnclaimed: true, EventNobody: true, EventParked: true, EventHoldsMain: true,
}

// keepsBusy are the tools that give a session work on a task, by the tool that ends it: a
// task can be assigned and reviewed at once. A run of its own (start_run) takes no session.
var keepsBusy = map[string]string{"assign_task": "unassign_task", "start_review": "end_review"}

// work is what a session has: a task, and the tool that ends it.
type work struct{ task, endedBy string }

// asking returns the tasks of the reasons that ask for a step, each once, those that are
// only ready to start apart. A task that came back and that somebody has asks for nothing;
// of one that is on hold only the back itself does not.
func asking(woke []Reason) (asks, ready []string) {
	with := map[string]bool{}
	woke = slices.DeleteFunc(slices.Clone(woke), func(r Reason) bool {
		return (r.Kind == EventVerdict || r.Kind == EventBack) && r.Who == WhoHold
	})
	for _, r := range woke {
		if (r.Kind == EventVerdict || r.Kind == EventBack) && r.Who != "" {
			with[r.TaskKey] = true
		}
	}
	asks = []string{} // not nil: it is known that there are none
	for _, r := range woke {
		if r.TaskKey != "" && (asksForStep[r.Kind] || r.Asks && r.Kind != EventReady) && !with[r.TaskKey] && !slices.Contains(asks, r.TaskKey) {
			asks = append(asks, r.TaskKey)
		}
	}
	for _, r := range woke {
		if r.TaskKey != "" && r.Asks && r.Kind == EventReady && !with[r.TaskKey] && !slices.Contains(asks, r.TaskKey) && !slices.Contains(ready, r.TaskKey) {
			ready = append(ready, r.TaskKey)
		}
	}
	return asks, ready
}

// MissedBy returns the tasks that asked the run of the log for a step and that are not
// among the explained ones. A ready task is with them only when one of the sessions
// that were free got no work in these steps: else nobody was left for it.
func (l *Log) MissedBy(steps []Step, explained map[string]bool) []string {
	asks := l.Asks
	if asks == nil {
		asks, _ = asking(l.Woke)
	}
	works := map[work]string{} // the session
	for i := range steps {
		switch s := &steps[i]; {
		case s.Error != "":
		case keepsBusy[s.Tool] != "":
			works[work{s.TaskKey, keepsBusy[s.Tool]}] = s.SessionID
		default:
			delete(works, work{s.TaskKey, s.Tool})
		}
	}
	busy := slices.Collect(maps.Values(works))
	if slices.ContainsFunc(l.FreeSessions, func(id string) bool { return !slices.Contains(busy, id) }) {
		asks = slices.Concat(asks, l.Ready)
	}
	var out []string
	for _, key := range asks {
		if !explained[key] {
			out = append(out, key)
		}
	}
	return out
}
