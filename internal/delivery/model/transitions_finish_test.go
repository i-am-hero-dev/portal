package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func finishOf(commit string) *MergeFinish {
	return &MergeFinish{Repo: repo, Number: 7, SHA: "b", Checks: 2, MergeSHA: commit}
}

func begin(d *Delivery, commit string) error {
	f := finishOf(commit)
	f.By = lookB
	return d.BeginFinish(f, &PR{Title: "x", Branch: "hero/DEMO-1"}, noon)
}

const finishedNoCommit = "finished, its commit is not known"

// finishState names what the record says of the merge of pull request 7, sent at b.
func finishState(d *Delivery) string {
	f := d.FindFinish(repo, 7, "b")
	switch {
	case d.finished(repo, 7, "b") && d.FindPR(repo, 7).MergeSHA == "":
		return finishedNoCommit
	case d.finished(repo, 7, "b"):
		return "finished"
	case d.finishing(repo, 7, noon):
		return "finishing"
	case d.unansweredHeld(repo, 7, noon):
		return "held"
	case f != nil:
		return "to finish"
	}
	return "no answer"
}

func finishTable() table {
	sent := withEntry(attempt(attemptA, ago(time.Hour)))
	held := func(at time.Time) func() *Delivery {
		return func() *Delivery {
			d := sent()
			d.Unanswered = []UnansweredHold{{Repo: repo, Number: 7, By: lookA, Since: at}}
			return d
		}
	}
	taken := func(at time.Time) func() *Delivery { // by a look that did not know the commit
		return func() *Delivery {
			d := sent()
			d.PRs[0].State = PRMerged
			f := finishOf("")
			f.By, f.Since = lookA, at
			d.Finishes = []MergeFinish{*f}
			return d
		}
	}
	finished := func(commit string) func() *Delivery {
		return func() *Delivery {
			e := entryOf(AutoMergeMerged, ago(time.Hour))
			d := withEntry(&e)()
			d.PRs[0].State, d.PRs[0].MergeSHA = PRMerged, commit
			return d
		}
	}
	tell := func(by byte) func(d *Delivery) error {
		return func(d *Delivery) error { e := entryOf(AutoMergeMerged, noon); return d.TellMerged(&e, id(by)) }
	}
	seen := func(commit string) func(d *Delivery) error {
		return func(d *Delivery) error { return told(d.MergeSeen(finishOf(commit))) }
	}
	keep := func(d *Delivery) error { return d.KeepMerge(finishOf("m")) }
	learnt := map[string]string{"held": "held", "finishing": "finishing", "finished": refused, finishedNoCommit: "finished"}
	known := func(t *testing.T, d *Delivery) {
		if f := d.FindFinish(repo, 7, "b"); f != nil {
			assert.Equal(t, "m", f.MergeSHA)
		}
		if p := d.FindPR(repo, 7); p.State == PRMerged {
			assert.Equal(t, "m", p.MergeSHA)
			assert.True(t, d.HasCommit("m"))
		}
	}
	noCall := func(d *Delivery) { d.AutoMerges = nil }
	const lookedA, lookedB = 3, 4
	return table{
		state: finishState,
		states: map[string]func() *Delivery{
			"no answer": sent, "no answer: told too long": held(ago(mergeCall)), "held": held(ago(mergeCall - time.Millisecond)),
			"to finish":                func() *Delivery { d := sent(); d.Finishes = []MergeFinish{*finishOf("")}; return d },
			"to finish: its look died": taken(ago(mergeCall)), "finishing": taken(ago(mergeCall - time.Millisecond)),
			"finished": finished("m"), finishedNoCommit: finished(""),
		},
		rows: []row{
			{name: "begin to finish", do: func(d *Delivery) error { return begin(d, "m") }, rest: "finishing", check: func(t *testing.T, d *Delivery) {
				known(t, d)
				assert.Equal(t, PRMerged, d.FindPR(repo, 7).State)
				assert.Equal(t, lookB, d.Finishes[0].By)
			}, to: map[string]string{"held": refused, "finishing": refused, "finished": refused, finishedNoCommit: refused}},
			{name: "begin without the commit", do: func(d *Delivery) error { return begin(d, "") }, rest: "finishing", check: func(t *testing.T, d *Delivery) {
				assert.Equal(t, PRMerged, d.FindPR(repo, 7).State)
			}, to: map[string]string{"held": refused, "finishing": refused, "finished": refused, finishedNoCommit: refused}},
			{name: "begin, a verdict on another head is told", do: func(d *Delivery) error { return begin(d, "m") }, rest: refused, setup: func(d *Delivery) {
				e := teller(entryOf(AutoMergeNotMerged, noon), lookA)
				e.SHA = "a"
				d.AutoMerges = append(d.AutoMerges, *e)
			}},
			{name: "the merge was seen", do: seen("m"), rest: "to finish", to: learnt, check: known},
			{name: "the merge was seen, not its commit", do: seen(""), rest: refused, why: ErrUnchanged, to: map[string]string{
				"no answer": "to finish", "no answer: told too long": "to finish", "held": "held"}},
			{name: "keep our merge", do: keep, rest: "to finish", to: learnt, check: known},
			{name: "keep a merge that is not ours", do: keep, setup: noCall, rest: refused, why: ErrGone, to: map[string]string{
				"to finish": "to finish", "to finish: its look died": "to finish", "finishing": "finishing"}},
			{name: "the merge is told", do: tell(lookedA), rest: refused, to: map[string]string{
				"to finish: its look died": finishedNoCommit, "finishing": finishedNoCommit}},
			{name: "told by a look that was taken over", do: tell(lookedB), rest: refused},
			{name: "let the merge go", do: func(d *Delivery) error { return d.LeaveFinish(lookA) }, rest: refused, why: ErrGone, to: map[string]string{
				"to finish: its look died": "to finish", "finishing": "to finish"}},
			{name: "let the merge of another look go", do: func(d *Delivery) error { return d.LeaveFinish(lookB) }, rest: refused, why: ErrGone},
			{name: "hold", do: func(d *Delivery) error { return d.HoldUnanswered(repo, 7, lookB, noon) }, rest: refused, to: map[string]string{
				"no answer": "held", "no answer: told too long": "held"}},
			{name: "hold, GitHub said that it is merged", do: func(d *Delivery) error { return d.HoldUnanswered(repo, 7, lookB, noon) },
				rest: refused, why: ErrMerged, setup: func(d *Delivery) { d.PRs[0].State = PRMerged }},
			{name: "hold, no call was sent", do: func(d *Delivery) error { return d.HoldUnanswered(repo, 7, lookB, noon) }, rest: refused, setup: noCall},
			{name: "hold, another head is merging", do: func(d *Delivery) error { return d.HoldUnanswered(repo, 7, lookB, noon) }, rest: refused, setup: func(d *Delivery) {
				e := attempt(attemptB, noon)
				e.SHA = "a"
				d.AutoMerges = append(d.AutoMerges, *e)
			}},
			{name: "end the hold", do: func(d *Delivery) error { return d.LeaveUnanswered(lookA) }, rest: refused, why: ErrGone, to: map[string]string{
				"held": "no answer", "no answer: told too long": "no answer"}},
			{name: "end the hold of another look", do: func(d *Delivery) error { return d.LeaveUnanswered(lookB) }, rest: refused, why: ErrGone},
		},
	}
}

// A look died while it finished the merge, and another one has it now. The first one was
// only slow: what it says and lets go does not touch the second.
func TestTransitions_TheMergeWasTakenOver(t *testing.T) {
	d := withEntry(attempt(attemptA, ago(time.Hour)))()
	first := finishOf("")
	first.By = lookA
	require.NoError(t, d.BeginFinish(first, &PR{}, ago(mergeCall)))
	require.NoError(t, begin(d, "m"))
	e := entryOf(AutoMergeMerged, noon)
	require.ErrorIs(t, d.TellMerged(&e, lookA), ErrOvertaken)
	require.ErrorIs(t, d.LeaveFinish(lookA), ErrGone)
	assert.Equal(t, "finishing", finishState(d))
	require.NoError(t, d.TellMerged(&e, lookB))
	assert.Equal(t, "finished", finishState(d))
	assert.Empty(t, d.Finishes)
	require.ErrorIs(t, d.TellMerged(&e, lookB), ErrMerged)
}
