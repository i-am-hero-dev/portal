package model

import (
	"slices"
	"strings"
	"time"
)

// What the record says of a commit, by CommitLive.
const (
	CommitWaits  = "waits" // known, and not on production: what waits for its deploy waits
	CommitIsLive = "live"
	CommitGone   = "gone" // not known any more, as a head that a forced push took away
)

// CommitState says what became of a commit, and when.
type CommitState struct {
	SHA   string    `bson:"sha"`
	State string    `bson:"state"`
	At    time.Time `bson:"at,omitempty"` // zero: from before the states were kept
	Save  int       `bson:"save"`         // the lines of one save have one number: two may have one time
}

// maxPastStates bounds the lines of States that say nothing of now, see trimStates. One
// save that ended more of them is kept whole.
const maxPastStates = 100

// Apply lets fn change the record and keeps what that did to its commits. It returns what fn
// does: whether there is something to save.
func (d *Delivery) Apply(now time.Time, fn func(*Delivery) bool) bool {
	if len(d.States) == 0 {
		d.keepStates(time.Time{})
	}
	if !fn(d) {
		return false
	}
	d.keepStates(now)
	return true
}

func (d *Delivery) keepStates(at time.Time) {
	at = at.Truncate(time.Millisecond) // what the database keeps
	save := 0
	if n := len(d.States); n > 0 {
		save = d.States[n-1].Save + 1
	}
	last := map[string]string{}
	for i := range d.States {
		last[d.States[i].SHA] = d.States[i].State
	}
	list, known := slices.Clone(d.States), map[string]bool{}
	look := func(sha string) {
		if sha == "" || known[sha] {
			return
		}
		known[sha] = true
		state := CommitWaits
		if live, _ := d.CommitLive(sha); live {
			state = CommitIsLive
		}
		if last[sha] != state {
			list = append(list, CommitState{SHA: sha, State: state, At: at, Save: save})
		}
	}
	for i := range d.Commits {
		look(d.Commits[i].SHA)
	}
	for i := range d.PRs {
		look(d.PRs[i].HeadSHA)
		look(d.PRs[i].MergeSHA)
	}
	for i := range d.States {
		if sha := d.States[i].SHA; !known[sha] && last[sha] != CommitGone {
			last[sha] = CommitGone
			list = append(list, CommitState{SHA: sha, State: CommitGone, At: at, Save: save})
		}
	}
	d.States = trimStates(list)
}

// namedBy is how many characters of a sha a ref has at least: BackWaits of a task
// takes no shorter one. Commits that differ in them are never named by one ref.
const namedBy = 7

// trimStates drops the past that ended the longest ago. A line is past since the next one
// of its commit, and one that says "gone" since itself. Commits that one ref may name are
// read together, so their lines stay all while one of them is known, and then go together.
func trimStates(list []CommitState) []CommitState {
	if len(list) <= maxPastStates {
		return list
	}
	last, groups := map[string]int{}, map[string]map[string]bool{}
	for i := range list {
		sha := list[i].SHA
		last[sha] = i
		name := sha[:min(len(sha), namedBy)]
		if groups[name] == nil {
			groups[name] = map[string]bool{}
		}
		groups[name][sha] = true
	}
	next, since := map[string]int{}, make([]int, len(list))
	var ends []int
	for i := len(list) - 1; i >= 0; i-- {
		sha := list[i].SHA
		if group := groups[sha[:min(len(sha), namedBy)]]; len(group) > 1 {
			since[i] = goneSince(list, last, group)
		} else if n, ok := next[sha]; ok {
			since[i] = n
		} else {
			since[i] = goneSince(list, last, group)
		}
		next[sha] = i
		if since[i] >= 0 {
			ends = append(ends, since[i])
		}
	}
	if len(ends) <= maxPastStates {
		return list
	}
	slices.Sort(ends)
	oldest := ends[len(ends)-maxPastStates]
	for oldest > 0 && list[oldest-1].Save == list[oldest].Save {
		oldest-- // what one save ended stays all, or goes all
	}
	kept := make([]CommitState, 0, len(list))
	for i := range list {
		if since[i] < 0 || since[i] >= oldest {
			kept = append(kept, list[i])
		}
	}
	return kept
}

// goneSince is the line since which none of the commits is known, -1 when one is.
func goneSince(list []CommitState, last map[string]int, shas map[string]bool) int {
	since := -1
	for sha := range shas {
		if list[last[sha]].State != CommitGone {
			return -1
		}
		since = max(since, last[sha])
	}
	return since
}

// WaitOver is when a wait for the deploy of the commit was last over: the commit came to
// production, the record stopped to know it (an unknown one holds nothing), or the date
// until comes first (nil: the wait has none), also while that date is still to come. sha
// may be shortened: then it waits while one of the commits that it names is known and none
// of them is live. Zero when nothing waited, or it still does and has no date.
func (d *Delivery) WaitOver(sha string, until *time.Time) time.Time {
	var last, from time.Time
	if sha == "" {
		return last
	}
	over := func(end time.Time) {
		if until != nil {
			if !from.Before(*until) {
				return // the date was over
			}
			if end.IsZero() || end.After(*until) {
				end = *until
			}
		}
		if end.After(last) {
			last = end
		}
	}
	states, waits := map[string]string{}, false
	for i := range d.States {
		s := &d.States[i]
		if strings.HasPrefix(s.SHA, sha) || strings.HasPrefix(sha, s.SHA) {
			states[s.SHA] = s.State
		}
		if i+1 < len(d.States) && d.States[i+1].Save == s.Save {
			continue // the rest of the same save
		}
		waited := waits
		if waits = anyWaits(states); waits && !waited {
			from = s.At
		} else if waited && !waits {
			over(s.At)
		}
	}
	if waits {
		over(time.Time{})
	}
	return last
}

func anyWaits(states map[string]string) bool {
	waits := false
	for _, s := range states {
		if s == CommitIsLive {
			return false
		}
		waits = waits || s == CommitWaits
	}
	return waits
}

// neverWaited takes the wait of the commit back that began after its release at.
func (d *Delivery) neverWaited(sha string, at time.Time) {
	d.States = slices.Clone(d.States)
	for i := len(d.States) - 1; i >= 0; i-- {
		if s := &d.States[i]; s.SHA == sha {
			if s.State == CommitWaits && s.At.After(at) {
				s.State = CommitIsLive
			}
			return
		}
	}
}
