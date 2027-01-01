package views

import (
	"cmp"
	"slices"
	"time"

	eventmodel "iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
	taskviews "iamhero.dev/internal/task/views"
	"iamhero.dev/pkg/actor"
)

// Held is a row of the list of who has a task.
type Held struct {
	*taskmodel.Task
	Holders []holder
}

// holder is one line of who has the task and since when.
type holder struct {
	what, who, machine string
	at                 time.Time
	expired            bool
	late               string // what expired means here
	session            string // its id, "" when it is not known
}

// HolderIDs are the session ids and the actor ids that the tasks are held under.
func HolderIDs(tasks []*taskmodel.Task) (sessions, actors []string) {
	for _, t := range tasks {
		if t.Assignment != nil {
			sessions = append(sessions, t.Assignment.SessionID)
		}
		if t.Claim != nil {
			actors = append(actors, t.Claim.ActorID)
		}
		if t.ReviewHold != nil && t.ReviewHold.SessionID != "" {
			sessions = append(sessions, t.ReviewHold.SessionID)
		}
	}
	return unique(sessions), unique(actors)
}

func unique(ids []string) []string {
	slices.Sort(ids)
	return slices.Compact(ids)
}

// statusOrder: what is being worked on first, then what waits. A status of the
// project's own comes after these.
var statusOrder = []string{taskmodel.StatusInProgress, taskmodel.StatusReview, taskmodel.StatusHold, taskmodel.StatusTodo}

// NewWork names the holders by their sessions, the likeliest first, and puts the
// tasks in order: by status, then the one that changed hands last.
func NewWork(tasks []*taskmodel.Task, sessions []eventmodel.Session, now time.Time) []Held {
	out := make([]Held, len(tasks))
	for i, t := range tasks {
		out[i] = Held{Task: t, Holders: holders(t, sessions, now)}
	}
	slices.SortStableFunc(out, func(a, b Held) int {
		return cmp.Or(cmp.Compare(rank(a.Status), rank(b.Status)), cmp.Compare(a.Status, b.Status), b.since().Compare(a.since()))
	})
	return out
}

func rank(status string) int {
	if i := slices.Index(statusOrder, status); i >= 0 {
		return i
	}
	return len(statusOrder)
}

// since is when the task last changed hands.
func (h *Held) since() time.Time {
	var at time.Time
	for _, o := range h.Holders {
		if o.at.After(at) {
			at = o.at
		}
	}
	return at
}

// look is the status of the task in words and its dot. Who has it stands beside
// it, so a claimed task keeps its workflow status here.
func (h *Held) look() (label, dot string) { return taskviews.WorkflowLook(h.Status) }

const reviewedBy = "reviewed by"

func holders(t *taskmodel.Task, sessions []eventmodel.Session, now time.Time) []holder {
	var out []holder
	add := func(h holder, is func(*eventmodel.Session) bool) {
		if i := slices.IndexFunc(sessions, func(s eventmodel.Session) bool { return is(&s) }); i >= 0 {
			s := &sessions[i]
			h.session, h.machine = s.SessionID, s.Machine
			h.who = cmp.Or(s.DisplayName(), "session "+short(s.SessionID))
		}
		out = append(out, h)
	}
	if a := t.Assignment; a != nil {
		what, late := "handed to", "not taken in time"
		if a.Settle != nil {
			what, late = "text handed to", "text not settled in time"
		}
		add(holder{what: what, late: late, who: cmp.Or(a.SessionName, "session "+short(a.SessionID)), at: a.AssignedAt, expired: !a.ExpiresAt.After(now), session: a.SessionID},
			func(s *eventmodel.Session) bool { return s.SessionID == a.SessionID })
	}
	if c := t.Claim; c.ActiveAt(now) {
		add(holder{what: "claimed by", who: claimant(c), at: c.ClaimedAt},
			func(s *eventmodel.Session) bool { return s.Holds(c.ActorID) })
	}
	if r := t.ReviewHold; r != nil {
		add(holder{what: reviewedBy, late: "no verdict in time", who: r.Reviewer, at: r.StartedAt, expired: !r.ExpiresAt.After(now), session: r.SessionID},
			func(s *eventmodel.Session) bool { return r.SessionID != "" && s.SessionID == r.SessionID })
	}
	return out
}

// claimant names a holder whose session is not known, without the ids of its
// key and its process.
func claimant(c *taskmodel.Claim) string {
	name := c.HolderName()
	if taskmodel.ClaimActorType(c.ActorType) != actor.TypeAgent {
		return name
	}
	return taskviews.ClaimShort(name) + ", session not known"
}

// busy counts the sessions of ids that hold something now; how: only in this way.
func (v *CardView) busy(ids []string, how string) int {
	n := 0
	for _, id := range ids {
		if slices.ContainsFunc(v.Work, func(h Held) bool {
			return slices.ContainsFunc(h.Holders, func(o holder) bool { return o.session == id && !o.expired && (how == "" || o.what == how) })
		}) {
			n++
		}
	}
	return n
}
