package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func full(letter string) string { return strings.Repeat(letter, 40) }

func minute(n int) time.Time { return time.Date(2026, 1, 2, 3, n, 0, 0, time.UTC) }

// twoRepos is a task with pull request #7 in two repos, both merged.
func twoRepos() *Delivery {
	return &Delivery{
		PRs: []PR{
			{Repo: "acme/app", Number: 7, State: PRMerged, Base: "main", HeadSHA: full("1"), MergeSHA: full("a"), At: minute(1)},
			{Repo: "acme/web", Number: 7, State: PRMerged, Base: "main", HeadSHA: full("2"), MergeSHA: full("b"), At: minute(2)},
		},
		Commits: []Commit{
			{Repo: "acme/app", SHA: full("a"), OnDefault: true, At: minute(1)},
			{Repo: "acme/web", SHA: full("b"), OnDefault: true, At: minute(2)},
		},
	}
}

func (d *Delivery) marked(at int, shas ...string) bool {
	set := map[string]bool{}
	for _, s := range shas {
		set[s] = true
	}
	return d.SetDeploy(Deploy{Env: EnvProduction, SHA: shas[0], At: minute(at)}, set)
}

// Each repo has its own release: that of one says nothing about the other.
func TestMergesLive(t *testing.T) {
	d := twoRepos()
	assert.True(t, d.AwaitsDeploy())
	d.marked(5, full("a"))
	_, live := d.MergesLive()
	assert.False(t, live, "the other repo is not released")
	assert.True(t, d.AwaitsDeploy())

	d.marked(9, full("f"), full("b")) // the head is a later commit of somebody else
	since, live := d.MergesLive()
	assert.True(t, live)
	assert.Equal(t, minute(9), since)
	assert.False(t, d.AwaitsDeploy())

	assert.False(t, d.marked(20, full("f"), full("b")), "the same marker")
	since, _ = d.MergesLive()
	assert.Equal(t, minute(9), since)

	assert.False(t, d.DropDeploy(EnvProduction, map[string]bool{full("b"): true}, minute(8)), "released after that")
	d.marked(12, full("f"), full("b"))
	assert.True(t, d.DropDeploy(EnvProduction, map[string]bool{full("b"): true}, minute(11)))
	since, live = d.MergesLive()
	assert.True(t, live && d.Live(), "the same release was marked again after the rollback")
	assert.Equal(t, minute(12), since)
	assert.True(t, d.DropDeploy(EnvProduction, map[string]bool{full("b"): true}, minute(12)))
	_, live = d.MergesLive()
	assert.False(t, live, "rolled back")
}

func TestMergesLive_WhatIsNoMergeOnProduction(t *testing.T) {
	d := twoRepos()
	d.Commits = append(d.Commits, Commit{Repo: "acme/app", SHA: full("e"), OnDefault: true, At: minute(3)})
	d.marked(5, full("e"), full("1"), full("2"))
	_, live := d.MergesLive()
	assert.False(t, live, "another commit of the task and the heads of the branches are not the merges")

	d = twoRepos()
	d.PRs[1].State = PROpen
	d.marked(5, full("a"), full("b"))
	_, live = d.MergesLive()
	assert.False(t, live, "another one is open")

	d.PRs[1].State = PRClosed
	_, live = d.MergesLive()
	assert.True(t, live, "closed without a merge: it brings nothing")

	d = twoRepos()
	d.PRs[0].Base, d.Commits[0].OnDefault = "release-1", false
	d.marked(5, full("b"))
	assert.False(t, d.AwaitsDeploy(), "a backport is not waited for")
	d = twoRepos()
	d.PRs, d.Commits = d.PRs[:1], nil
	d.PRs[0].Base = "next"
	assert.True(t, d.AwaitsDeploy(), "nothing of it is on the default branch")
	d.Commits = []Commit{{Repo: "acme/app", SHA: full("e"), OnDefault: true}}
	assert.False(t, d.AwaitsDeploy(), "the work went straight there, the pull request is a backport")

	d = &Delivery{Commits: []Commit{{Repo: "acme/app", SHA: full("a"), OnDefault: true, At: minute(1)}}}
	d.marked(5, full("a"))
	_, live = d.MergesLive()
	assert.False(t, live, "no pull request")
	assert.False(t, d.AwaitsDeploy(), "checked at the hand-over, as before")
}

func TestAllMerged(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(d *Delivery)
		merged int
		all    bool
	}{
		"both":                             {func(*Delivery) {}, 2, true},
		"one is open":                      {func(d *Delivery) { d.PRs[0].State = PROpen }, 1, false},
		"one was closed without a merge":   {func(d *Delivery) { d.PRs[0].State = PRClosed }, 1, true},
		"both were closed without a merge": {func(d *Delivery) { d.PRs[0].State, d.PRs[1].State = PRClosed, PRClosed }, 0, false},
		"an open one of a fork":            {func(d *Delivery) { d.PRs = append(d.PRs, PR{Repo: "acme/app", Number: 8, State: PROpen, Fork: true}) }, 2, true},
		"one went into another branch":     {func(d *Delivery) { d.PRs[0].Base, d.Commits[0].OnDefault = "release-1", false }, 1, true},
		"both went into another branch": {func(d *Delivery) {
			d.PRs[0].Base, d.PRs[1].Base, d.Commits = "release-1", "release-1", nil
		}, 0, false},
		"no pull request": {func(d *Delivery) { d.PRs = nil }, 0, false},
	} {
		d := twoRepos()
		tc.change(d)
		merged, all := d.AllMerged()
		assert.Len(t, merged, tc.merged, name)
		assert.Equal(t, tc.all, all, name)
	}
}

// Another check of the same head brings the same verdict: that is no news.
func TestSettle_KeepsWhenAVerdictWasNew(t *testing.T) {
	d := twoRepos()
	d.PRs[0].State = PROpen
	settle := func(at int, reason string) time.Time {
		a := &AutoMerge{Repo: "acme/app", Number: 7, SHA: full("1"), Outcome: AutoMergeCheckFailed, Reason: reason, At: minute(at)}
		assert.NoError(t, d.Settle(a))
		return d.FindAutoMerge("acme/app", 7, full("1")).SaidAt()
	}
	assert.Equal(t, minute(10), settle(10, "check tests failure"))
	assert.Equal(t, minute(10), settle(20, "check tests failure"))
	assert.Equal(t, minute(30), settle(30, "check lint failure"))
	assert.Equal(t, minute(30), d.UpdatedAt)
}

// More pushes than the record keeps do not take away when the first merge went live.
func TestMergesLive_AfterManyCommits(t *testing.T) {
	d := &Delivery{}
	d.MergePR(&PR{Repo: "Acme/App", Number: 7, State: PRMerged, HeadSHA: full("1"), MergeSHA: full("a"), At: minute(1)})
	d.marked(2, full("a"))
	for i := range MaxCommits + 5 {
		d.AddCommit(&Commit{Repo: "acme/app", SHA: fmt.Sprintf("%040d", i), At: minute(3)})
	}
	assert.Len(t, d.Commits, MaxCommits)
	assert.Equal(t, fmt.Sprintf("%040d", MaxCommits+4), d.Commits[MaxCommits-1].SHA, "the newest stay")
	d.MergePR(&PR{Repo: "acme/app", Number: 8, State: PRMerged, HeadSHA: full("2"), MergeSHA: full("b"), At: minute(4)})
	_, live := d.MergesLive()
	assert.False(t, live, "the second one is not deployed")
	d.marked(9, full("b"))
	since, live := d.MergesLive()
	assert.True(t, live)
	assert.Equal(t, minute(9), since)
}

func TestCheckedFrom(t *testing.T) {
	d := twoRepos()
	from := func(want time.Time, wantDeployed bool, why string) {
		t.Helper()
		since, deployed := d.CheckedFrom()
		assert.Equal(t, want, since, why)
		assert.Equal(t, wantDeployed, deployed, why)
	}
	from(time.Time{}, false, "no marker")
	assert.Equal(t, minute(2).Add(Unmarked), d.MarkerDue(), "a day after the last merge")
	d.marked(5, full("a"))
	from(time.Time{}, false, "the second merge is not deployed")
	assert.Equal(t, minute(2).Add(Unmarked), d.MarkerDue())
	d.marked(9, full("b"))
	from(minute(9), true, "both are live")
	assert.Zero(t, d.MarkerDue())
	d.PRs = nil
	from(time.Time{}, true, "straight to the default branch")
}

func TestInRepair(t *testing.T) {
	d := &Delivery{}
	p := &PR{Repo: "Acme/App", Number: 7}
	say := func(at int, head, outcome string) {
		d.SetAutoMerge(&AutoMerge{Repo: "acme/app", Number: 7, SHA: full(head), Outcome: outcome, At: minute(at)})
	}
	assert.False(t, d.InRepair(p))
	say(1, "1", AutoMergeCheckFailed)
	assert.True(t, d.InRepair(p))
	assert.False(t, d.InRepair(&PR{Repo: "acme/app", Number: 8}))
	say(2, "2", AutoMergeWaiting)
	assert.False(t, d.InRepair(p), "the checks of its next head passed")
	say(3, "1", AutoMergeConflict)
	assert.True(t, d.InRepair(p))
}
