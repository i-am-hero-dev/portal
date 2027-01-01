package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func commitTable() table {
	with := func(c *Commit) func() *Delivery {
		return func() *Delivery {
			if c == nil {
				return &Delivery{}
			}
			d := &Delivery{Commits: []Commit{*c}}
			d.Commits[0].Repo, d.Commits[0].SHA = repo, "c"
			if !c.ReleasedAt.IsZero() {
				d.Deploys = []Deploy{{Env: EnvProduction, SHA: "c", At: c.ReleasedAt}}
			}
			return d
		}
	}
	add := func(onDefault bool) func(d *Delivery) error {
		return func(d *Delivery) error {
			return told(d.AddCommit(&Commit{Repo: repo, SHA: "c", OnDefault: onDefault, At: noon}))
		}
	}
	set := map[string]bool{"c": true}
	rollBack := func(d *Delivery) error { return told(d.DropDeploy(EnvProduction, set, noon)) }
	squash := func(d *Delivery) error { return told(d.DropSquash(repo, "c")) }
	byMessage := func(d *Delivery) {
		for i := range d.Commits {
			d.Commits[i].ByMessage = true
		}
	}
	landed := map[string]string{"unknown": "on the default branch", "on a branch": "on the default branch"}
	return table{
		states: map[string]func() *Delivery{
			"unknown": with(nil), "on a branch": with(&Commit{At: ago(time.Hour)}),
			"on the default branch": with(&Commit{OnDefault: true, At: ago(time.Hour)}),
			"released":              with(&Commit{OnDefault: true, At: ago(time.Hour), ReleasedAt: ago(time.Minute)}),
		},
		state: func(d *Delivery) string {
			switch {
			case len(d.Commits) == 0:
				return "unknown"
			case !d.Commits[0].ReleasedAt.IsZero():
				return "released"
			case d.Commits[0].OnDefault:
				return "on the default branch"
			}
			return "on a branch"
		},
		rows: []row{
			{name: "pushed to a branch", do: add(false), rest: refused, to: map[string]string{"unknown": "on a branch"}},
			{name: "pushed to the default branch", do: add(true), rest: refused, to: landed},
			{name: "the commit before it gets known", to: map[string]string{
				"unknown": "on a branch", "on a branch": "on a branch", "on the default branch": "on the default branch", "released": "released",
			}, do: func(d *Delivery) error { return told(d.AddCommit(&Commit{Repo: repo, SHA: "c", Prev: "b", At: noon})) }},
			{name: "landed", do: func(d *Delivery) error { return told(d.Land(repo, set, noon)) }, rest: refused, to: map[string]string{"on a branch": "on the default branch"}},
			{name: "deployed", do: func(d *Delivery) error { // the deploy itself is kept in every state, and the time of the marker
				d.SetDeploy(Deploy{Env: EnvProduction, SHA: "c", At: noon}, set)
				return nil
			}, to: map[string]string{"unknown": "unknown", "on a branch": "on a branch", "on the default branch": "released", "released": "released"},
				check: func(t *testing.T, d *Delivery) { assert.Equal(t, noon, d.Deploys[0].MarkedAt) }},
			{name: "rolled back", do: rollBack, rest: refused, to: map[string]string{"released": "on the default branch"}},
			{name: "rolled back, a marker came after that", do: rollBack, rest: refused, to: map[string]string{"released": "released"}, setup: func(d *Delivery) {
				for i := range d.Deploys {
					d.Deploys[i].MarkedAt, d.Commits[i].MarkedAt = noon.Add(time.Minute), noon.Add(time.Minute)
				}
			}},
			{name: "a branch has it too", do: add(false), rest: refused, setup: byMessage, to: map[string]string{
				"unknown": "on a branch", "on a branch": "on a branch", "on the default branch": "on the default branch", "released": "released",
			}, check: func(t *testing.T, d *Delivery) { assert.False(t, d.Commits[0].ByMessage) }},
			{name: "it is the merge of another task", do: squash, rest: refused},
			{name: "it is the merge of another task, only a message named this one", do: squash, rest: "unknown", setup: byMessage, to: map[string]string{"unknown": refused}},
			{name: "releases of the record it came from", do: func(d *Delivery) error {
				from := with(&Commit{OnDefault: true, At: ago(time.Hour), ReleasedAt: ago(time.Minute)})()
				return told(d.TakeReleases("c", from))
			}, rest: refused, to: map[string]string{"on the default branch": "released"}},
		},
	}
}

func TestTransitions_NothingNewIsNotSaved(t *testing.T) {
	d := &Delivery{TaskKey: "DEMO-1"}
	branch := Branch{Repo: repo, Name: "try/DEMO-1", LastSHA: "a", At: noon}
	assert.True(t, d.SetBranch(branch))
	branch.At = noon.Add(time.Hour)
	assert.False(t, d.SetBranch(branch))
	branch.LastSHA = "b"
	assert.True(t, d.SetBranch(branch))

	opened := &OpenedPR{Repo: repo, Number: 7}
	assert.True(t, d.AddOpened(opened))
	assert.False(t, d.AddOpened(opened))

	named := &PR{Repo: repo, Number: 8, State: PROpen, Branch: "try/DEMO-1", HeadSHA: "b", At: noon}
	e := &HeadEvent{Repo: repo, Head: "b"}
	assert.True(t, d.FollowPR(named, e))
	later := *named
	later.At = noon.Add(time.Hour)
	assert.False(t, d.FollowPR(&later, e), "nobody reads the time of one that is not the task's own")
	later.Title = "y"
	assert.True(t, d.FollowPR(&later, e))
	own := &PR{Repo: repo, Number: 9, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: "b", At: noon}
	assert.True(t, d.FollowPR(own, e))
	again := *own
	again.At = noon.Add(time.Hour)
	assert.True(t, d.FollowPR(&again, e), "a read that is under way has to see that an event came")
	assert.Equal(t, again.At, d.FindPR(repo, 9).At)
}
