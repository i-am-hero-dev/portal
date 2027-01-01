package model

import (
	"math"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// EstimateMin is how many done tasks with a known spend an estimate needs.
const EstimateMin = 5

// ClosedTask is a done task as the estimate sees it.
type ClosedTask struct {
	DoneTask
	// Tiers and Version are what the task had when it was closed.
	Tiers   []string
	Version string
	// AgentWorked: an agent claimed the task or its commits were read. Without
	// recorded spend such a task is unknown, not free.
	AgentWorked bool
}

// Estimate is what the done tasks of one tier of a project cost. Known counts
// the tasks in Tasks; the quartiles mean nothing without Enough.
type Estimate struct {
	ProjectID bson.ObjectID `bson:"projectID"`
	Tier      string        `bson:"tier"`
	Known     int           `bson:"known"`
	MedianUSD float64       `bson:"medianUSD"`
	P25USD    float64       `bson:"p25USD"`
	P75USD    float64       `bson:"p75USD"`
	// LeftOut counts the tasks whose spend is not known.
	LeftOut int `bson:"leftOut"`
	// Tasks are what the numbers are made of, the last finished first.
	Tasks     []EstimateTask `bson:"tasks"`
	CountedAt time.Time      `bson:"countedAt"`
}

// EstimateTask is one done task of an Estimate.
type EstimateTask struct {
	Key     string    `bson:"key"`
	Title   string    `bson:"title"`
	USD     float64   `bson:"usd"`
	DoneAt  time.Time `bson:"doneAt"`
	Version string    `bson:"version"`
}

// Enough says whether there are tasks enough to show a number.
func (e *Estimate) Enough() bool { return e.Known >= EstimateMin }

// NewEstimates makes one Estimate for every tier of the closed tasks of a
// project. A task closed with several tiers counts in each. Spend that is not
// known leaves the task out; a task that no agent touched is a known zero.
func NewEstimates(projectID bson.ObjectID, closed []ClosedTask, totals map[bson.ObjectID]Total) []Estimate {
	closed = slices.Clone(closed)
	slices.SortStableFunc(closed, func(a, b ClosedTask) int { return b.DoneAt.Compare(a.DoneAt) })
	at := map[string]int{}
	var out []Estimate
	for i := range closed {
		t := &closed[i]
		total, recorded := totals[t.ID]
		unknown := total.Partial || (!recorded && t.AgentWorked)
		for _, tier := range t.Tiers {
			n, ok := at[tier]
			if !ok {
				n = len(out)
				at[tier] = n
				out = append(out, Estimate{ProjectID: projectID, Tier: tier, Tasks: []EstimateTask{}})
			}
			if unknown {
				out[n].LeftOut++
				continue
			}
			out[n].Tasks = append(out[n].Tasks, EstimateTask{Key: t.Key, Title: t.Title, USD: total.USD, DoneAt: t.DoneAt, Version: t.Version})
		}
	}
	for i := range out {
		e := &out[i]
		usd := make([]float64, len(e.Tasks))
		for j := range e.Tasks {
			usd[j] = e.Tasks[j].USD
		}
		slices.Sort(usd)
		e.Known = len(usd)
		e.P25USD, e.MedianUSD, e.P75USD = quantile(usd, 0.25), quantile(usd, 0.5), quantile(usd, 0.75)
	}
	return out
}

// quantile reads the value at q of sorted values, between two of them in
// proportion; q 0.5 is the median. 0 for none.
func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := q * float64(len(sorted)-1)
	low := int(math.Floor(pos))
	high := min(low+1, len(sorted)-1)
	return sorted[low] + (sorted[high]-sorted[low])*(pos-float64(low))
}
