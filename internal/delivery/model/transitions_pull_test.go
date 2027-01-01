package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/actor"
)

func pullOf(state, merge string, holds ...PRHold) *PR {
	return &PR{
		Repo: repo, Number: 7, Title: "x", State: state, Branch: "hero/DEMO-1", HeadSHA: "b", MergeSHA: merge,
		OldHeads: []string{"a"}, HeadChanges: 1, Holds: holds, At: ago(time.Hour),
	}
}

func personHold() PRHold {
	return PRHold{ID: id(1), Reason: "why", ByID: "alice", ByType: actor.TypeUser, At: ago(time.Hour)}
}

func withPull(p *PR) func() *Delivery {
	return func() *Delivery {
		d := &Delivery{TaskKey: "DEMO-1", Branches: []Branch{{Repo: repo, Name: "hero/DEMO-1", LastSHA: "b", Old: []string{"a"}, At: ago(time.Hour)}}}
		if p == nil {
			return d
		}
		d.PRs = []PR{*p}
		d.PRs[0].Holds = append([]PRHold(nil), p.Holds...)
		if p.MergeSHA != "" {
			d.Commits = []Commit{{Repo: repo, SHA: p.MergeSHA, OnDefault: true, At: p.At}}
		}
		return d
	}
}

func pullState(d *Delivery) string {
	p := d.FindPR(repo, 7)
	if p == nil {
		return "unknown"
	}
	s := p.State
	if s == PRMerged && p.MergeSHA == "" {
		s = "merged, its commit is not known"
	}
	if p.Hold() != nil {
		s += ", on hold"
	}
	return s
}

func pullStates() map[string]func() *Delivery {
	return map[string]func() *Delivery{
		"unknown": withPull(nil),
		"open":    withPull(pullOf(PROpen, "")), "open, on hold": withPull(pullOf(PROpen, "", personHold())),
		"closed": withPull(pullOf(PRClosed, "")), "closed, on hold": withPull(pullOf(PRClosed, "", personHold())),
		"merged": withPull(pullOf(PRMerged, "m")), "merged, on hold": withPull(pullOf(PRMerged, "m", personHold())),
		"merged, its commit is not known": withPull(pullOf(PRMerged, "")),
	}
}

// same: each of these states stays as it is.
func same(states ...string) map[string]string {
	to := map[string]string{}
	for _, s := range states {
		to[s] = s
	}
	return to
}

var unmergedStates = []string{"open", "open, on hold", "closed", "closed, on hold"}

func pullTable() table {
	event := func(state, before, head string) func(d *Delivery) error {
		return func(d *Delivery) error {
			p := &PR{Repo: repo, Number: 7, Title: "x", State: state, Branch: "hero/DEMO-1", HeadSHA: head, At: noon}
			return told(d.FollowPR(p, &HeadEvent{Repo: repo, Before: before, Head: head, At: noon}))
		}
	}
	record := func(commit string) func(d *Delivery) error {
		return func(d *Delivery) error {
			f := &MergeFinish{Repo: repo, Number: 7, SHA: "b", MergeSHA: commit, By: lookA}
			return d.BeginFinish(f, &PR{Title: "x", Branch: "hero/DEMO-1"}, noon)
		}
	}
	land := func(d *Delivery) error {
		return told(d.LandWith(repo, 7, &Commit{Repo: repo, SHA: "v", OnDefault: true, At: noon}))
	}
	push := func(before, head string) func(d *Delivery) error {
		return func(d *Delivery) error {
			return told(d.PushOwn(&HeadEvent{Repo: repo, Before: before, Head: head, At: noon}))
		}
	}
	read := func(live Live, settled bool, eventCame bool) func(d *Delivery) error {
		return func(d *Delivery) error {
			p := d.FindPR(repo, 7)
			if p == nil {
				return ErrNotOpen // the read asks only about what the record has
			}
			asked := *p
			if eventCame {
				asked.At = ago(2 * time.Hour)
			}
			return d.Confirm(p, asked.ReadAs(live, settled), noon)
		}
	}
	toOpen := map[string]string{"unknown": "open", "open": "open", "closed": "open", "open, on hold": "open, on hold", "closed, on hold": "open, on hold"}
	readOpen := map[string]string{"open": "open", "closed": "open", "open, on hold": "open, on hold", "closed, on hold": "open, on hold"}
	toMerged := map[string]string{
		"unknown": "merged", "open": "merged", "closed": "merged", "merged, its commit is not known": "merged",
		"open, on hold": "merged, on hold", "closed, on hold": "merged, on hold",
	}
	const lost = "merged, its commit is not known"
	head := func(sha string) func(*testing.T, *Delivery) {
		return func(t *testing.T, d *Delivery) {
			if p := d.FindPR(repo, 7); p != nil && p.State == PROpen {
				assert.Equal(t, sha, p.HeadSHA)
				assert.Equal(t, sha, d.Branches[0].LastSHA)
			}
		}
	}
	return table{state: pullState, states: pullStates(), rows: []row{
		{name: "event of an open one", do: event(PROpen, "", "b"), rest: refused, to: toOpen, check: head("b")},
		{name: "event of a closed one", do: event(PRClosed, "", "b"), rest: refused, to: map[string]string{
			"unknown": "closed", "open": "closed", "closed": "closed", "open, on hold": "closed, on hold", "closed, on hold": "closed, on hold"}},
		{name: "event after the merge with a commit that is new", do: event(PROpen, "b", "c"), rest: "open", to: map[string]string{
			"open, on hold": "open, on hold", "closed, on hold": "open, on hold", "merged": "merged", "merged, on hold": "merged, on hold", lost: lost}},
		{name: "event of the merge", rest: refused, to: toMerged, do: func(d *Delivery) error {
			return told(d.MergePR(&PR{Repo: repo, Number: 7, Title: "x", State: PRMerged, Branch: "hero/DEMO-1", HeadSHA: "b", MergeSHA: "m", At: noon}))
		}},
		{name: "begin to finish the merge", do: record("m"), rest: "merged", to: map[string]string{
			"open, on hold": "merged, on hold", "closed, on hold": "merged, on hold", "merged, on hold": "merged, on hold"}},
		{name: "begin to finish the merge without its commit", do: record(""), rest: lost, to: map[string]string{
			"open, on hold": lost + ", on hold", "closed, on hold": lost + ", on hold", "merged": "merged", "merged, on hold": "merged, on hold"}},
		{name: "begin to finish the merge while it is held", do: record("m"), rest: refused, why: ErrBusy, setup: func(d *Delivery) {
			d.Unanswered = []UnansweredHold{{Repo: repo, Number: 7, By: lookA, Since: noon}}
		}},
		{name: "its commit gets known", do: func(d *Delivery) error {
			return told(d.MergeSeen(&MergeFinish{Repo: repo, Number: 7, SHA: "b", MergeSHA: "m"}))
		}, rest: refused, to: map[string]string{lost: "merged"}, setup: func(d *Delivery) {
			e := entryOf(AutoMergeMerged, noon)
			d.AutoMerges = []AutoMerge{e}
		}},
		{name: "it came to main with another one", do: land, rest: refused, to: same(lost)},
		{name: "it came to main with another one, from another branch", do: land, rest: refused, to: same(lost, "merged", "merged, on hold"), setup: func(d *Delivery) {
			for i := range d.Commits {
				d.Commits[i].OnDefault = false
			}
		}, check: func(t *testing.T, d *Delivery) {
			p := d.FindPR(repo, 7)
			assert.Equal(t, "v", p.LandedSHA)
			assert.Equal(t, "v", d.MergeCommit(p).SHA)
		}},
		{name: "push", do: push("b", "c"), check: head("c"), to: same("unknown", "open", "open, on hold", "closed", "closed, on hold", "merged", "merged, on hold", lost)},
		{name: "the same push again", do: push("a", "b"), rest: refused},
		{name: "a settled read says open", do: read(Live{SHA: "c", State: PROpen}, true, false), rest: refused, to: readOpen, check: head("c")},
		{name: "a settled read says merged", do: read(Live{SHA: "b", State: PRMerged}, true, false), rest: refused, to: map[string]string{
			"open": lost, "closed": lost, "open, on hold": lost + ", on hold", "closed, on hold": lost + ", on hold"}},
		{name: "a read says something else too soon", do: read(Live{SHA: "c", State: PROpen}, false, false), rest: refused},
		{name: "a read that an event overtook", do: read(Live{SHA: "c", State: PROpen}, true, true), rest: refused},
		{name: "a read says the same", do: read(Live{SHA: "b", State: PROpen}, true, false), rest: refused, to: map[string]string{
			"closed": "open", "closed, on hold": "open, on hold"}},
		{name: "told of the head", do: func(d *Delivery) error { return told(d.HeadsTold(repo, map[int]int{7: 1}, nil)) }, rest: refused, to: same(unmergedStates...)},
		{name: "looked at", do: func(d *Delivery) error { return told(d.HeadsTold(repo, nil, map[int]int{7: 1})) }, rest: refused, to: same(unmergedStates...)},
		{name: "told, nothing new", do: func(d *Delivery) error { return told(d.HeadsTold(repo, map[int]int{8: 1}, map[int]int{7: 0})) }, rest: refused},
		{name: "the label is off", do: func(d *Delivery) error { return told(d.LabelOff(repo, map[int]int{7: 1})) }, rest: refused, to: same(unmergedStates...)},
		{name: "the label is off, nothing new", do: func(d *Delivery) error { return told(d.LabelOff(repo, map[int]int{7: 0})) }, rest: refused},
		{name: "a check ended", do: func(d *Delivery) error { return told(d.CheckEnded(repo, "b", PRCheck{Name: "tests", At: noon})) }, rest: refused, to: same("open", "open, on hold")},
		{name: "a check of another commit ended", do: func(d *Delivery) error { return told(d.CheckEnded(repo, "a", PRCheck{Name: "tests", At: noon})) }, rest: refused},
		{name: "result of its check", do: func(d *Delivery) error { return d.TakeCI(repo, 7, "b", &CIResult{RunID: 1}) }, to: map[string]string{
			"unknown": refused, "open": "open", "open, on hold": "open, on hold", "closed": "closed", "closed, on hold": "closed, on hold",
			"merged": "merged", "merged, on hold": "merged, on hold", lost: lost,
		}},
		{name: "result at another head", do: func(d *Delivery) error { return d.TakeCI(repo, 7, "a", &CIResult{RunID: 1}) }, rest: refused, why: ErrOvertaken},
		{name: "list of its commits", do: func(d *Delivery) error { return d.ListCommits(repo, 7, "b", []string{"a", "b"}) },
			to: map[string]string{"unknown": refused, "open": "open", "open, on hold": "open, on hold", "closed": "closed", "closed, on hold": "closed, on hold",
				"merged": "merged", "merged, on hold": "merged, on hold", lost: lost}},
		{name: "list of the commits of another head", do: func(d *Delivery) error { return d.ListCommits(repo, 7, "a", []string{"a"}) }, rest: refused, why: ErrOvertaken},
	}}
}

func holdTable() table {
	hold := func(d *Delivery) error { return d.HoldPR(repo, 7, &PRHold{ID: id(2), Reason: "why", At: noon}) }
	clearing := func(of byte, agent bool) func(d *Delivery) error {
		return func(d *Delivery) error { return d.ClearHold(id(of), &Clearing{ByID: "bob", OfAgent: agent, At: noon}) }
	}
	merging := func(e *AutoMerge) func(*Delivery) {
		return func(d *Delivery) { d.AutoMerges = []AutoMerge{*e} }
	}
	under := attempt(attemptB, ago(time.Hour))
	under.Under = []AutoMerge{*attempt(attemptA, noon)}
	under.SHA = "a" // of another head
	merged := entryOf(AutoMergeMerged, noon)
	const lost = "merged, its commit is not known"
	cleared := map[string]string{"open, on hold": "open", "closed, on hold": "closed", "merged, on hold": "merged"}
	return table{state: pullState, states: pullStates(), rows: []row{
		{name: "put on hold", do: hold, rest: refused, to: map[string]string{"open": "open, on hold"}},
		{name: "put on hold, an attempt goes on under an older one", do: hold, rest: refused, setup: merging(under)},
		{name: "put on hold, its head is merged", do: hold, rest: refused, setup: merging(&merged)},
		{name: "put on hold, a merge got no answer", do: hold, rest: refused, setup: merging(attempt(attemptA, ago(mergeCall))), to: map[string]string{"open": "open, on hold"}},
		{name: "put on hold, a merge waits to be finished", do: hold, rest: refused, setup: func(d *Delivery) {
			d.Finishes = []MergeFinish{{Repo: repo, Number: 7, SHA: "a"}}
		}},
		{name: "put on hold in the record of another task", do: hold, rest: refused, setup: func(d *Delivery) { d.TaskKey = "DEMO-12" }},
		{name: "clear a hold", do: clearing(1, false), rest: refused, why: ErrGone, to: cleared},
		{name: "clear the hold of a person, as a run", do: clearing(1, true), rest: refused},
		{name: "clear a hold that is not there", do: clearing(3, false), rest: refused, why: ErrGone},
		{name: "copy the holds", do: func(d *Delivery) error {
			return told(d.CopyHolds(repo, 7, []PRHold{{ID: id(2), At: noon}}))
		}, rest: refused, to: map[string]string{
			"open": "open, on hold", "closed": "closed, on hold", "merged": "merged, on hold", lost: lost + ", on hold",
			"open, on hold": "open, on hold", "closed, on hold": "closed, on hold", "merged, on hold": "merged, on hold"}},
		{name: "copy a clear", do: func(d *Delivery) error {
			h, at := personHold(), noon
			h.ClearedAt = &at
			return told(d.CopyHolds(repo, 7, []PRHold{h}))
		}, rest: refused, to: map[string]string{
			"open": "open", "closed": "closed", "merged": "merged", lost: lost,
			"open, on hold": "open", "closed, on hold": "closed", "merged, on hold": "merged"}},
		{name: "copy nothing new", do: func(d *Delivery) error { return told(d.CopyHolds(repo, 7, nil)) }, rest: refused},
	}}
}
