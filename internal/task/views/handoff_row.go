package views

import (
	"fmt"
	"time"

	"iamhero.dev/internal/task/model"
)

// HandoffRow is one row of the task head: who was handed the task, or who is
// reviewing it.
type HandoffRow struct {
	Who, What, Title string
	Since, SinceISO  string
	Until, UntilISO  string
	ends             time.Time
}

func handoffRow(who, what, title string, from, until time.Time) *HandoffRow {
	return &HandoffRow{
		Who: who, What: what, Title: title, ends: until,
		Since: clock(from), SinceISO: isoTime(from), Until: clock(until), UntilISO: isoTime(until),
	}
}

// handedRow shows an assignment that waits for its session to claim the task or to settle its text.
func handedRow(t *model.Task, now time.Time) *HandoffRow {
	a := t.Assignment
	if !a.ActiveAt(now) {
		return nil
	}
	what := "waiting for it to claim the task"
	if a.Settles(now) {
		what = "waiting for it to settle the text a review sent back"
	}
	return handoffRow(a.Holder(), what, "session "+a.SessionID+" · times are UTC", a.AssignedAt, a.ExpiresAt)
}

// reviewingRow shows a review going on now.
func reviewingRow(t *model.Task, now time.Time) *HandoffRow {
	r := t.ReviewHold
	if !r.ActiveAt(now) {
		return nil
	}
	what, title := "reviewing commit "+r.ShortSHA(), "commit "+r.SHA+" · times are UTC"
	if !r.Report.IsZero() {
		what, title = "reviewing the report", "a hand-over without a commit · times are UTC"
	}
	return handoffRow(r.Holder(), what, title, r.StartedAt, r.ExpiresAt)
}

// maxTimeout bounds the delay of timeoutTrigger: a browser fires a timer of more
// than 24 days at once, and a page open longer than this asks again.
const maxTimeout = 24 * time.Hour

// timeoutTrigger is an extra trigger of a part that shows items: one refresh when
// the first of their handoff rows or dated holds is over, since nothing changes
// on the server then and no push comes.
func timeoutTrigger(now time.Time, items ...TaskItem) string {
	var first time.Time
	ends := func(at time.Time) {
		if first.IsZero() || at.Before(first) {
			first = at
		}
	}
	for i := range items {
		for _, r := range []*HandoffRow{items[i].Handed, items[i].Reviewing} {
			if r != nil {
				ends(r.ends)
			}
		}
		for _, h := range items[i].Hold {
			if h.Until != nil {
				ends(*h.Until)
			}
		}
	}
	if first.IsZero() {
		return ""
	}
	return fmt.Sprintf(", load delay:%ds", int(min(max(first.Sub(now), 0), maxTimeout)/time.Second)+1)
}

func isoTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
