package model

import (
	"sort"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	runnermodel "iamhero.dev/internal/runner/model"
)

// Weeks is how many weeks the project page shows, this one included.
const Weeks = 8

// FirstWeek is the oldest week shown. Weeks start on Monday, UTC.
func FirstWeek(now time.Time) time.Time {
	return runnermodel.WeekStart(now).AddDate(0, 0, -7*(Weeks-1))
}

// ShownWeek reports whether start is the Monday of a week that is shown.
func ShownWeek(start, now time.Time) bool {
	return start.Equal(runnermodel.WeekStart(start)) && !start.Before(FirstWeek(now)) && !start.After(now)
}

// DoneTask is a done task as the weekly spend names it.
type DoneTask struct {
	ID         bson.ObjectID
	Key, Title string
	DoneAt     time.Time
}

// TaskSpend is a done task and the part of its spend that has a price.
type TaskSpend struct {
	DoneTask
	KnownUSD float64
}

// Total is what one task cost in all. Partial: some of its work has no price,
// so USD is a lower bound.
type Total struct {
	USD     float64
	Partial bool
}

// Week is what the tasks finished in one week cost. Every done task is in
// exactly one of three groups: Priced, Unknown or Untracked.
type Week struct {
	Start time.Time
	Done  int
	// USD is every known price of the week, the known part of the Unknown
	// tasks included; with Unknown tasks it is a lower bound.
	USD float64
	// Priced counts the tasks whose whole spend is known; MedianUSD is the
	// median over them and means nothing when there are none. A task whose
	// spend is known only in part would pull the median down, so it is left out.
	Priced    int
	MedianUSD float64
	// Unknown are the tasks with work that has no price (Total.Partial).
	Unknown []TaskSpend
	// Untracked counts the tasks no run and no session is linked to: nobody
	// knows whether an agent worked on them, so they are not a zero either.
	Untracked int
}

// SumWeek sums the spend of the tasks done in the week that starts at start.
// A task nothing ran on is missing from totals.
func SumWeek(start time.Time, tasks []DoneTask, totals map[bson.ObjectID]Total) *Week {
	w := &Week{Start: start, Done: len(tasks)}
	var priced []float64
	for i := range tasks {
		t, worked := totals[tasks[i].ID]
		switch {
		case !worked:
			w.Untracked++
			continue
		case t.Partial:
			w.Unknown = append(w.Unknown, TaskSpend{DoneTask: tasks[i], KnownUSD: t.USD})
		default:
			priced = append(priced, t.USD)
		}
		w.USD += t.USD
	}
	w.Priced, w.MedianUSD = len(priced), median(priced)
	return w
}

// median is the middle value, or the mean of the two middle ones; 0 for none.
func median(v []float64) float64 {
	n := len(v)
	if n == 0 {
		return 0
	}
	sort.Float64s(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}
