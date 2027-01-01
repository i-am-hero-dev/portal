package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStrayPR(t *testing.T) {
	d := &Delivery{TaskKey: "DEMO-1"}
	for branch, stray := range map[string]bool{
		"hero/DEMO-1": false, "fix/DEMO-1-cart": true, "demo-1": true, "hero/DEMO-2-after-DEMO-1": true, "revert-3-hero/DEMO-1": true,
		"":            false, // not known, an old record
		"hero/DEMO-2": true, "hero/DEMO-12": true, "hero/DEMO-": true, "hero/XDEMO-1": true, "patch-1": true, "main": true,
	} {
		p := PR{Repo: "acme/app", Number: 7, State: PROpen, Branch: branch, Title: "after DEMO-1"}
		assert.Equal(t, stray, d.StrayPR(&p), branch)
		assert.False(t, (&Delivery{}).StrayPR(&p), "no task known, nothing to compare")
	}
}

func TestLeaveAndDrop(t *testing.T) {
	of := func(p *PR) bool { return p.Repo == "acme/app" }
	own := PR{Repo: "acme/web", Number: 3, State: PROpen, Branch: "hero/DEMO-1"}
	d := &Delivery{
		TaskKey:    "DEMO-1",
		PRs:        []PR{{Repo: "acme/app", Number: 3, State: PROpen, Branch: "hero/DEMO-2", Work: "a"}, own},
		AutoMerges: []AutoMerge{{Repo: "Acme/App", Number: 3}, {Repo: "acme/web", Number: 3}},
	}
	changed, look := d.Leave(of)
	assert.True(t, changed && look)
	assert.Equal(t, []*PR{&d.PRs[1]}, d.OpenPRs())
	changed, look = d.Leave(of)
	assert.False(t, changed)
	assert.True(t, look, "still there: the look may not have been asked for")

	assert.True(t, d.Drop(of))
	assert.Equal(t, []PR{own}, d.PRs)
	assert.Equal(t, []AutoMerge{{Repo: "acme/web", Number: 3}}, d.AutoMerges)
	assert.False(t, d.Drop(of), "nothing more to do")

	d.PRs = []PR{{Repo: "acme/app", Number: 4, State: PRMerged, MergeSHA: "m"}, {Repo: "acme/app", Number: 5, State: PRMerged, MergeSHA: "n"}, {Repo: "acme/app", Number: 6, State: PRMerged, Base: "staging", MergeSHA: "o"}}
	d.Commits = []Commit{{Repo: "acme/app", SHA: "m", Title: "Go on after DEMO-1 (#4)", OnDefault: true}, {Repo: "acme/app", SHA: "n", Title: "fix: x (DEMO-1) (#5)", OnDefault: true}, {Repo: "acme/app", SHA: "o"}}
	changed, look = d.Leave(of)
	assert.True(t, changed && look)
	assert.True(t, d.Commits[0].Mention, "the merge is the work of others")
	assert.True(t, d.Commits[1].Mention, "whatever its title says")
	assert.True(t, d.Commits[2].Mention, "also in another branch than the default one")
	_, all := d.AllMerged()
	assert.False(t, all, "the merge of others makes nothing ready")
	d.AddCommit(&Commit{Repo: "acme/app", SHA: "m", OnDefault: true})
	assert.False(t, d.Commits[0].Mention, "found to be its work after all")
}
