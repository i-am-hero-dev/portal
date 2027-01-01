package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The input of a transition may be the stored entry itself, as RerunOf, FindAutoMerge and
// FindFinish return it. A refusal changes nothing then either.
func TestTransitions_InputFromTheRecord(t *testing.T) {
	stored := func(d *Delivery) *Rerun { return d.RerunOf(&Rerun{Repo: repo, Number: 7, SHA: "b", Check: "tests"}) }
	entry := func(d *Delivery) *AutoMerge { return d.FindAutoMerge(repo, 7, "b") }
	finish := func(d *Delivery) *MergeFinish { return d.FindFinish(repo, 7, "b") }
	other := &Rerun{Try: id(9)}
	for _, tc := range []struct {
		name    string
		states  map[string]func() *Delivery
		has     func(d *Delivery) bool
		do      func(d *Delivery) error
		refused int // in at least so many states
	}{
		{"try, none seen", rerunTable().states, func(d *Delivery) bool { return stored(d) != nil }, func(d *Delivery) error { return d.StartRerun(stored(d), nil) }, 6},
		{"try, another one seen", rerunTable().states, func(d *Delivery) bool { return stored(d) != nil }, func(d *Delivery) error { return d.StartRerun(stored(d), other) }, 6},
		{"try, itself seen", rerunTable().states, func(d *Delivery) bool { return stored(d) != nil }, func(d *Delivery) error { return d.StartRerun(stored(d), stored(d)) }, 6},
		{"take back the try of another look", rerunTable().states, func(d *Delivery) bool { return stored(d) != nil }, func(d *Delivery) error { r := *stored(d); r.Try = id(9); return d.DropRerun(&r, stored(d)) }, 6},
		{"start a merge", entryTable().states, func(d *Delivery) bool { return entry(d) != nil }, func(d *Delivery) error { return d.StartMerging(entry(d)) }, 1},
		{"take an attempt back", entryTable().states, func(d *Delivery) bool { return entry(d) != nil }, func(d *Delivery) error { return d.StopMerging(entry(d)) }, 1},
		{"record a verdict", entryTable().states, func(d *Delivery) bool { return entry(d) != nil }, func(d *Delivery) error { return d.Settle(entry(d)) }, 1},
		{"the task was told", entryTable().states, func(d *Delivery) bool { return entry(d) != nil }, func(d *Delivery) error { return d.Told(entry(d)) }, 1},
		{"the verdict is not told", entryTable().states, func(d *Delivery) bool { return entry(d) != nil }, func(d *Delivery) error { return d.Unsettle(entry(d), entry(d)) }, 1},
		{"tell the merge", finishTable().states, func(d *Delivery) bool { return entry(d) != nil }, func(d *Delivery) error { return d.TellMerged(entry(d), id(9)) }, 1},
		{"finish a merge", finishTable().states, func(d *Delivery) bool { return finish(d) != nil }, func(d *Delivery) error { return d.BeginFinish(finish(d), &PR{}, noon) }, 1},
		{"the merge was seen", finishTable().states, func(d *Delivery) bool { return finish(d) != nil }, func(d *Delivery) error { return told(d.MergeSeen(finish(d))) }, 1},
		{"keep the merge", finishTable().states, func(d *Delivery) bool { return finish(d) != nil }, func(d *Delivery) error { return d.KeepMerge(finish(d)) }, 1},
	} {
		refusals := 0
		for s, build := range tc.states {
			before, d := build(), build()
			if !tc.has(d) || tc.do(d) == nil {
				continue
			}
			refusals++
			assert.Equal(t, before, d, "%s, %s", tc.name, s)
		}
		assert.GreaterOrEqual(t, refusals, tc.refused, tc.name)
	}
}

// The try that the caller holds is its own: the record gets a copy.
func TestTransitions_StartRerunKeepsItsInput(t *testing.T) {
	d := &Delivery{}
	try := Rerun{Repo: repo, Number: 7, SHA: "b", Check: "tests", Try: id(1), At: noon, Asked: true, Again: true}
	given := try
	require.NoError(t, d.StartRerun(&try, nil))
	assert.Equal(t, given, try)
	assert.False(t, d.RerunOf(&try).Asked)
	assert.False(t, d.RerunOf(&try).Again)

	seen := *d.RerunOf(&try)
	second := Rerun{Repo: repo, Number: 7, SHA: "b", Check: "tests", Try: id(2), At: noon.Add(CIStartGrace), Asked: true}
	given = second
	require.NoError(t, d.StartRerun(&second, &seen))
	assert.Equal(t, given, second)
	assert.True(t, d.RerunOf(&second).Again)
	assert.False(t, d.RerunOf(&second).Asked)
}

// The stored finish goes while its commit is still needed, and another one takes its place.
func TestTransitions_TheStoredFinishWasSeen(t *testing.T) {
	merged := entryOf(AutoMergeMerged, ago(time.Hour))
	d := withEntry(&merged)()
	d.PRs[0].State = PRMerged
	next := MergeFinish{Repo: repo, Number: 8, SHA: "c", MergeSHA: "other"}
	d.Finishes = []MergeFinish{*finishOf("m"), next}
	require.True(t, d.MergeSeen(d.FindFinish(repo, 7, "b")))
	assert.Equal(t, "m", d.FindPR(repo, 7).MergeSHA)
	assert.Equal(t, []MergeFinish{next}, d.Finishes)
}

func TestTransitions_SettleTheStoredVerdict(t *testing.T) {
	e := entryOf(AutoMergeWaiting, noon)
	e.Since = ago(time.Hour)
	d := withEntry(&e)()
	require.NoError(t, d.Settle(d.FindAutoMerge(repo, 7, "b")))
	assert.Equal(t, ago(time.Hour), d.FindAutoMerge(repo, 7, "b").SaidAt(), "the same words are no news")
}
