package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const stateRepo = "acme/shop"

func hour(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }

// numbered gives commits that no short ref mixes up.
func numbered(i int) string { return fmt.Sprintf("%07x%033d", i, i) }

func shaOf(c string) string { return strings.Repeat(c, 40) }

// save changes the record as delivery.Change does.
func (d *Delivery) save(at time.Time, fn func()) {
	d.Apply(at, func(*Delivery) bool { fn(); return true })
}

func (d *Delivery) push(sha string, at time.Time) {
	d.AddCommit(&Commit{Repo: stateRepo, SHA: sha, OnDefault: true, At: at})
}

func (d *Delivery) release(sha string, at time.Time) {
	d.SetDeploy(Deploy{Env: EnvProduction, SHA: sha, At: at}, map[string]bool{sha: true})
}

func TestDelivery_WaitOver(t *testing.T) {
	sha, other := shaOf("c"), shaOf("d")
	until := func(h int) *time.Time { u := hour(h); return &u }
	line := func(sha, state string, h int) CommitState {
		return CommitState{SHA: sha, State: state, At: hour(h), Save: h}
	}
	waits, live, gone := line(sha, CommitWaits, 1), line(sha, CommitIsLive, 3), line(sha, CommitGone, 3)
	for name, tc := range map[string]struct {
		states []CommitState
		until  *time.Time
		want   time.Time
	}{
		"nothing waited":             {},
		"it still waits":             {states: []CommitState{waits}},
		"live":                       {states: []CommitState{waits, live}, want: hour(3)},
		"not known any more":         {states: []CommitState{waits, gone}, want: hour(3)},
		"live when it became known":  {states: []CommitState{live}},
		"another commit":             {states: []CommitState{line(other, CommitWaits, 1), line(other, CommitIsLive, 3)}},
		"live before the date":       {states: []CommitState{waits, live}, until: until(5), want: hour(3)},
		"live after the date":        {states: []CommitState{waits, line(sha, CommitIsLive, 8)}, until: until(5), want: hour(5)},
		"not live at the date":       {states: []CommitState{waits}, until: until(5), want: hour(5)},
		"known at the date":          {states: []CommitState{line(sha, CommitWaits, 5)}, until: until(5)},
		"rolled back after the date": {states: []CommitState{waits, live, line(sha, CommitWaits, 6)}, until: until(5), want: hour(3)},
		"live again":                 {states: []CommitState{waits, live, line(sha, CommitWaits, 6), line(sha, CommitIsLive, 7)}, want: hour(7)},
		"from before the states":     {states: []CommitState{{SHA: sha, State: CommitWaits}, live}, until: until(5), want: hour(3)},
	} {
		t.Run(name, func(t *testing.T) {
			d := &Delivery{States: tc.states}
			assert.Equal(t, tc.want, d.WaitOver(sha[:9], tc.until))
			assert.Equal(t, tc.want, d.WaitOver(sha, tc.until))
		})
	}
	d := &Delivery{States: []CommitState{waits, live}}
	assert.Zero(t, d.WaitOver("", nil), "no commit")
	assert.Zero(t, d.WaitOver(sha[:8]+"d", nil), "one character is another")
}

// The short sha names a live commit. A head with the same first characters comes and goes.
func TestDelivery_WaitOver_ASharedPrefix(t *testing.T) {
	live, other := shaOf("c"), shaOf("c")[:9]+strings.Repeat("d", 31)
	d := &Delivery{}
	d.save(hour(1), func() { d.push(live, hour(1)); d.release(live, hour(1)) })
	d.save(hour(2), func() { d.PRs = []PR{{Repo: stateRepo, Number: 7, State: PROpen, HeadSHA: other}} })
	d.save(hour(3), func() { d.PRs[0].HeadSHA = shaOf("e") })
	assert.Zero(t, d.WaitOver(live[:9], nil), "one that it names was live all the time")
	assert.Equal(t, hour(3), d.WaitOver(other, nil))
}

// More commits wait than past lines are kept. What ended last is there all the same.
func TestDelivery_States_KeepTheNewestEndings(t *testing.T) {
	head := func(i int) PR {
		return PR{Repo: stateRepo, Number: i, State: PROpen, HeadSHA: numbered(i)}
	}
	d, now := &Delivery{}, hour(1)
	for i := range 2 * maxPastStates {
		now = now.Add(time.Minute)
		d.save(now, func() { d.PRs = append(d.PRs, head(i)) })
	}
	gone := d.PRs[0].HeadSHA
	end := now.Add(time.Minute)
	d.save(end, func() { d.PRs[0].HeadSHA = shaOf("a") })
	d.save(end.Add(time.Minute), func() { d.PRs = append(d.PRs, head(9999)) })
	assert.Equal(t, end, d.WaitOver(gone, nil))

	for i := range 4 * maxPastStates { // the first head goes to and fro
		d.save(end.Add(time.Duration(i+2)*time.Minute), func() { d.PRs[0].HeadSHA = numbered(10_000 + i) })
	}
	assert.LessOrEqual(t, len(d.States), len(d.PRs)+maxPastStates)
	assert.Zero(t, d.WaitOver(gone, nil), "too long ago")
	assert.Equal(t, end.Add((4*maxPastStates+1)*time.Minute), d.WaitOver(numbered(10_000+4*maxPastStates-2), nil))
}

// One deploy ends more waits than past lines are kept.
func TestDelivery_States_OneSaveIsCutWhole(t *testing.T) {
	d, prs := &Delivery{PRs: []PR{{Repo: stateRepo, Number: 999, State: PROpen}}}, maxPastStates/2+1
	d.save(hour(1), func() {
		for i := range prs {
			head, merge := numbered(2*i), numbered(2*i+1)
			d.PRs = append(d.PRs, PR{Repo: stateRepo, Number: i, State: PRMerged, HeadSHA: head, MergeSHA: merge})
			d.Commits = append(d.Commits, Commit{Repo: stateRepo, SHA: merge, OnDefault: true, At: hour(1)})
		}
	})
	d.save(hour(2), func() { d.release(numbered(1), hour(2)) })
	for i := range 2 * prs {
		assert.Equal(t, hour(2), d.WaitOver(numbered(i), nil), i)
	}
	for i := range maxPastStates {
		d.save(hour(3).Add(time.Duration(i)*time.Minute), func() { d.PRs[0].HeadSHA = numbered(1000 + i) })
	}
	for i := range 2 * prs {
		assert.Zero(t, d.WaitOver(numbered(i), nil), i)
	}
	assert.LessOrEqual(t, len(d.States), 2*prs+maxPastStates+2)
}

// Two saves in one millisecond are two, and the time of neither moves.
func TestDelivery_States_TwoSavesInOneMillisecond(t *testing.T) {
	head, other := shaOf("c"), shaOf("d")
	at := hour(1).Add(100 * time.Microsecond)
	start := func() *Delivery { return &Delivery{PRs: []PR{{Repo: stateRepo, Number: 7, State: PROpen}}} }
	d := start()
	for i, sha := range []string{head, other, head} {
		d.save(at.Add(time.Duration(i)*time.Microsecond), func() { d.PRs[0].HeadSHA = sha })
	}
	assert.Equal(t, hour(1), d.WaitOver(head, nil), "it went and came back")

	d, until := start(), hour(1).Add(time.Millisecond)
	d.save(at, func() { d.PRs[0].HeadSHA = other })
	d.save(at.Add(400*time.Microsecond), func() { d.push(head, at) })
	assert.Equal(t, until, d.WaitOver(head, &until), "it waited before the date")
}

// The history is cut while a ref names a live commit and one that waits.
func TestDelivery_States_WhatARefNamesIsCutTogether(t *testing.T) {
	a, b := shaOf("c"), shaOf("c")[:9]+strings.Repeat("d", 31)
	until := hour(5)
	d := &Delivery{PRs: []PR{{Repo: stateRepo, Number: 7, State: PROpen}, {Repo: stateRepo, Number: 8, State: PROpen}}}
	d.save(hour(1), func() { d.push(a, hour(1)); d.release(a, hour(1)) })
	d.save(hour(2), func() { d.PRs[0].HeadSHA = b })
	d.save(hour(6), func() { d.DropDeploy(EnvProduction, map[string]bool{a: true}, hour(6)) })
	churn := func(from int) {
		for i := range maxPastStates {
			d.save(hour(from).Add(time.Duration(i)*time.Second), func() { d.PRs[1].HeadSHA = numbered(100*from + i) })
		}
	}
	churn(7)
	assert.Zero(t, d.WaitOver(a[:9], &until), "one that it names was live until the date")

	d.save(hour(8), func() { d.PRs[0].HeadSHA, d.Commits = "", nil })
	assert.Equal(t, hour(8), d.WaitOver(a[:9], nil))
	churn(9)
	assert.LessOrEqual(t, len(d.States), maxPastStates+2, "both are gone, and their lines")
	assert.Zero(t, d.WaitOver(a[:9], nil))
}

// The commit that brought the pull request is recorded first, and in a second save that it
// was live long before: nothing waited for it. The pull request did wait.
func TestDelivery_States_LandedWithALiveCommit(t *testing.T) {
	head, merge, via := shaOf("c"), shaOf("d"), shaOf("e")
	from, d := &Delivery{}, &Delivery{}
	from.push(via, hour(2))
	from.release(via, hour(3))
	d.save(hour(1), func() {
		d.PRs = []PR{{Repo: stateRepo, Number: 7, State: PRMerged, Base: "epic", HeadSHA: head, MergeSHA: merge}}
	})
	d.save(hour(5), func() { require.True(t, d.LandWith(stateRepo, 7, &from.Commits[0])) })
	d.save(hour(6), func() { require.True(t, d.TakeReleases(via, from)) })
	assert.Zero(t, d.WaitOver(via, nil))
	assert.Equal(t, hour(6), d.WaitOver(head, nil))
}
