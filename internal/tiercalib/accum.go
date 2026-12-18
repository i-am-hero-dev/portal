package tiercalib

import (
	"slices"
	"sort"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tierpredict"
)

// Accumulator builds the report from tasks fed one at a time, so the whole
// project never has to be in memory. Counts are always kept; the keys behind
// a number are kept only for the one group asked for (want), because that is
// the only list a page shows.
type Accumulator struct {
	want     *Group
	runs     map[string][]string // task id -> states of its split proposals
	labelled map[string]bool     // keys that have an owner label
	predicts map[string]string   // key -> predicted tier, for labelled tasks
	labels   []Label

	rep     Report
	rows    map[string]*TierRow
	changes map[[2]Ref]*OwnerChange
}

// NewAccumulator prepares a report. runs are the split proposals of the
// tenant (see tierpredict.Store.ListSplitRuns), labels the owner's labelled
// sample (nil when there is none), want the group whose keys to keep (nil =
// none).
func NewAccumulator(runs []*tierpredict.Run, labels []Label, want *Group) *Accumulator {
	a := &Accumulator{want: want, runs: map[string][]string{}, labelled: map[string]bool{}, predicts: map[string]string{},
		labels: labels, rows: map[string]*TierRow{}, changes: map[[2]Ref]*OwnerChange{}}
	for _, r := range runs {
		a.runs[r.TaskID] = append(a.runs[r.TaskID], r.State)
	}
	for _, l := range labels {
		a.labelled[l.TaskKey] = true
	}
	return a
}

// count adds a task to a number, and keeps its key when that number is the
// group asked for.
func (a *Accumulator) count(g Group, dst *Tasks, key string) {
	dst.N++
	if a.want != nil && *a.want == g {
		dst.Keys = append(dst.Keys, key)
		a.rep.Wanted.Keys = append(a.rep.Wanted.Keys, key)
	}
}

// Add takes one task. Only id, key, status and tier of it are read.
func (a *Accumulator) Add(t *taskmodel.Task) {
	key := t.Key
	if t.Tier != nil {
		if p := t.Tier.Predicted; p != "" && a.labelled[key] {
			a.predicts[key] = p
		}
		seen := map[[2]Ref]bool{} // a task counts once per kind of change
		for _, c := range ownerChanges(t.Tier) {
			pair := [2]Ref{c.from, c.to}
			if seen[pair] {
				continue
			}
			seen[pair] = true
			oc := a.changes[pair]
			if oc == nil {
				oc = &OwnerChange{From: c.from, To: c.to}
				a.changes[pair] = oc
			}
			a.count(Group{KindOwner, EncodeRef(c.from), EncodeRef(c.to)}, &oc.Tasks, key)
		}
	}
	done := map[string]bool{} // a task counts once per way a proposal ended
	for _, state := range a.runs[t.ID.Hex()] {
		if !done[state] {
			done[state] = true
			a.countSplit(state, key)
		}
	}
	if t.Status == taskmodel.StatusDone {
		a.count(Group{KindCoverage, "done", ""}, &a.rep.Done, key)
		a.addDone(t.Tier, key)
	}
}

func (a *Accumulator) countSplit(state, key string) {
	s := &a.rep.Splits
	switch state {
	case tierpredict.StateAccepted, tierpredict.StateAccepting:
		a.count(Group{KindSplit, "accepted", ""}, &s.Accepted, key)
	case tierpredict.StateRefused:
		a.count(Group{KindSplit, "refused", ""}, &s.Refused, key)
	case tierpredict.StateProposed:
		a.count(Group{KindSplit, "waiting", ""}, &s.Waiting, key)
	case tierpredict.StateSuperseded:
		a.count(Group{KindSplit, "replaced", ""}, &s.Replaced, key)
	}
}

// addDone sorts one done task into coverage and, when the diff decided it and
// it had a prediction, into the agreement of its predicted tier.
func (a *Accumulator) addDone(v *tasktier.Values, key string) {
	c := &a.rep.Coverage
	if v == nil {
		a.count(Group{KindCoverage, "unknown", ""}, &c.Unknown, key)
		return
	}
	act := v.Actual
	switch {
	case act.State == tasktier.StateComplete && len(act.Names) > 0:
		a.count(Group{KindCoverage, "decided", ""}, &c.Decided, key)
	case act.State == tasktier.StateComplete:
		// An empty complete diff falls back to the prediction in the effective
		// tier; counting that as agreement would measure nothing.
		a.count(Group{KindCoverage, "neutral", ""}, &c.Neutral, key)
		return
	default:
		a.count(Group{KindCoverage, "unknown", ""}, &c.Unknown, key)
		return
	}
	if v.Predicted == "" {
		a.count(Group{KindNoPred, "", ""}, &a.rep.Unpredicted, key)
		return
	}
	row := a.rows[v.Predicted]
	if row == nil {
		row = &TierRow{Predicted: v.Predicted}
		a.rows[v.Predicted] = row
	}
	res, dst, tot := "miss", &row.Miss, &a.rep.Total.Miss
	switch {
	case len(act.Names) == 1 && act.Names[0] == v.Predicted:
		res, dst, tot = "exact", &row.Exact, &a.rep.Total.Exact
	case slices.Contains(act.Names, v.Predicted):
		res, dst, tot = "contains", &row.Contains, &a.rep.Total.Contains
	}
	a.count(Group{KindAgree, v.Predicted, res}, dst, key)
	a.count(Group{KindTotal, "", res}, tot, key)
	// "all predicted" has no column of its own; a count of its own would
	// double the keys, so the list of it is asked for as the three together.
	if a.want != nil && *a.want == (Group{KindTotal, "", "all"}) {
		a.rep.Wanted.Keys = append(a.rep.Wanted.Keys, key)
	}
}

// Report finishes the report.
func (a *Accumulator) Report() Report {
	r := a.rep
	for _, row := range a.rows {
		r.ByTier = append(r.ByTier, *row)
	}
	sort.Slice(r.ByTier, func(i, j int) bool { return r.ByTier[i].Predicted < r.ByTier[j].Predicted })
	for _, c := range a.changes {
		r.OwnerChanges = append(r.OwnerChanges, *c)
	}
	sort.Slice(r.OwnerChanges, func(i, j int) bool {
		x, y := r.OwnerChanges[i], r.OwnerChanges[j]
		if x.N != y.N {
			return x.N > y.N
		}
		return EncodeRef(x.From)+EncodeRef(x.To) < EncodeRef(y.From)+EncodeRef(y.To)
	})
	r.Labels = labelReport(a.predicts, a.labels, a.want)
	r.Wanted.N = wantedN(&r, a.want)
	return r
}

// wantedN is the count of the wanted group, for the paging of its list.
func wantedN(r *Report, want *Group) int {
	if want == nil {
		return 0
	}
	return len(r.Wanted.Keys)
}

// Compute is the accumulator over a slice of tasks, for tests and small inputs.
func Compute(tasks []*taskmodel.Task, runs []*tierpredict.Run, labels []Label, want *Group) Report {
	a := NewAccumulator(runs, labels, want)
	for _, t := range tasks {
		a.Add(t)
	}
	return a.Report()
}
