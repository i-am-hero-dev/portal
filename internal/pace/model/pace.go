// Package model holds the numbers of a project's pace and the rules that count them.
package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const (
	// Min is how many tasks a verdict needs: fewer say nothing about a week.
	Min = 5
	// WeekLong is the length of a week that is counted, back from the moment of the count.
	WeekLong = 7 * 24 * time.Hour
)

// Row is the pace of a project as counted on one day.
type Row struct {
	TenantID  string        `bson:"tenantID"`
	ProjectID bson.ObjectID `bson:"projectID"`
	// Day is the UTC day of CountedAt, as 2006-01-02.
	Day string `bson:"day"`
	// CountedAt is when the count began. This ends there, Before ends a week earlier.
	CountedAt time.Time `bson:"countedAt"`
	// Begun is CountedAt in nanoseconds since 1970. The database keeps a time in
	// milliseconds, which is too coarse to say which of two counts began first.
	Begun  int64 `bson:"begun"`
	This   Week  `bson:"this"`
	Before Week  `bson:"before"`
}

// Stale: a count of that time is older than a day and a half, so the daily count stopped.
func Stale(countedAt, now time.Time) bool { return now.Sub(countedAt) > 36*time.Hour }

// Week is what happened in seven days.
type Week struct {
	// Done counts the tasks that were done, each once, in the week of its last move there.
	Done int `bson:"done"`
	// NotLive are those of Done that production does not have.
	NotLive int `bson:"notLive"`
	// Timed are those of Done whose way from the start to production is known, and
	// MedianHours is the median of their hours, nil for none.
	Timed       int      `bson:"timed"`
	MedianHours *float64 `bson:"medianHours,omitempty"`
	// Repairs are those of Done that are a bug or were opened again after they were done.
	Repairs int `bson:"repairs"`
	// Rollbacks of production, and Reopened: tasks opened again after they were done,
	// each once, in the week of the last time, whenever they were done.
	Rollbacks int `bson:"rollbacks"`
	Reopened  int `bson:"reopened"`
	// Enough: there are Min done tasks, so the share of repairs says something.
	Enough bool `bson:"enough"`
}

// TakenBack is what was live or done and is not any more.
func (w *Week) TakenBack() int { return w.Rollbacks + w.Reopened }

// RepairsOver: more than limit percent of Done were repairs, also by a part of a percent,
// and there are enough tasks to say so.
func (w *Week) RepairsOver(limit int) bool { return w.Enough && w.Repairs*100 > limit*w.Done }

// RepairsTenths is the share of Repairs in Done in tenths of a percent, rounded up: what
// is over a limit of whole percents then never reads as the limit itself.
func (w *Week) RepairsTenths() int {
	if w.Done == 0 {
		return 0
	}
	return (w.Repairs*1000 + w.Done - 1) / w.Done
}

// TakenBackOver: more than limit were taken back.
func (w *Week) TakenBackOver(limit int) bool { return w.TakenBack() > limit }

// EnoughTimed: there are Min known times, so the median says something.
func (w *Week) EnoughTimed() bool { return w.Timed >= Min }

// Since is the start of the week before the last one, for a count at the time at.
func Since(at time.Time) time.Time { return at.Add(-2 * WeekLong) }

// Count makes the row of a project at the time at. What happened later is left out, so
// an event that arrives while the inputs are read is in the next count.
func Count(projectID bson.ObjectID, at time.Time, tasks []taskmodel.Task, deliveries []deliverymodel.Delivery, rollbacks []time.Time) *Row {
	row := &Row{ProjectID: projectID, Day: at.UTC().Format(time.DateOnly), CountedAt: at.Truncate(time.Millisecond), Begun: at.UnixNano()}
	records := make(map[bson.ObjectID]*deliverymodel.Delivery, len(deliveries))
	for i := range deliveries {
		records[deliveries[i].TaskID] = &deliveries[i]
	}
	hours := map[*Week][]float64{}
	for i := range tasks {
		m := movesOf(&tasks[i], at)
		if w := row.week(m.reopened); w != nil {
			w.Reopened++
		}
		w := row.week(m.done)
		if w == nil {
			continue
		}
		w.Done++
		if tasks[i].Type == taskmodel.TypeBug || !m.reopened.IsZero() {
			w.Repairs++
		}
		live := records[tasks[i].ID].FirstLive()
		switch {
		case live.IsZero() || live.After(at):
			w.NotLive++
		case !m.started.IsZero() && !live.Before(m.started):
			hours[w] = append(hours[w], live.Sub(m.started).Hours())
		}
	}
	for _, first := range rollbacks {
		if w := row.week(first); w != nil {
			w.Rollbacks++
		}
	}
	for _, w := range []*Week{&row.This, &row.Before} {
		w.Enough = w.Done >= Min
		w.Timed, w.MedianHours = len(hours[w]), median(hours[w])
	}
	return row
}

// week is the one that t is in, nil for another time. The end belongs to a week, its
// start to the one before.
func (r *Row) week(t time.Time) *Week {
	switch ago := r.CountedAt.Sub(t); {
	case t.IsZero() || ago < 0 || ago >= 2*WeekLong:
		return nil
	case ago < WeekLong:
		return &r.This
	default:
		return &r.Before
	}
}

// moves are the times of a task that count: its first start, the last time it was done
// and the last time it was opened again after that. Zero for what did not happen.
type moves struct{ started, done, reopened time.Time }

func movesOf(t *taskmodel.Task, until time.Time) (m moves) {
	wasDone := false // also while it is cancelled after that
	for i := range t.StatusHistory {
		c := &t.StatusHistory[i]
		if c.ChangedAt.After(until) || c.From == c.To { // a snooze notes the same status again
			continue
		}
		// What a parent does because of its subtasks is counted with them.
		own := !c.OfSubtasks()
		switch {
		case c.To == taskmodel.StatusDone:
			wasDone = true
			if own {
				m.done = c.ChangedAt
			}
		case !taskmodel.IsClosed(c.To):
			if own && (wasDone || c.From == taskmodel.StatusDone) {
				m.reopened = c.ChangedAt
			}
			wasDone = false
		}
		// A step that the system took on the way of a direct close is no start of work.
		if own && !c.Auto && c.To == taskmodel.StatusInProgress && m.started.IsZero() {
			m.started = c.ChangedAt
		}
	}
	return m
}

// median is nil for no values, and between the two middle ones of an even number.
func median(values []float64) *float64 {
	n := len(values)
	if n == 0 {
		return nil
	}
	slices.Sort(values)
	m := (values[(n-1)/2] + values[n/2]) / 2
	return &m
}
