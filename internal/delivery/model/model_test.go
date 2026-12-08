package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStage(t *testing.T) {
	var d *Delivery
	assert.Equal(t, StageNone, d.Stage())
	d = &Delivery{}
	d.SetBranch(Branch{Repo: "a/b", Name: "f/HERO-1"})
	assert.Equal(t, StageBranch, d.Stage())
	d.SetPR(&PR{Repo: "a/b", Number: 1, State: PROpen})
	assert.Equal(t, StagePR, d.Stage())
	d.SetPR(&PR{Repo: "a/b", Number: 1, State: PRMerged})
	assert.Equal(t, StageMerged, d.Stage())
	assert.Len(t, d.PRs, 1, "same PR updated, not added")
	d.Deploys = append(d.Deploys, Deploy{Env: "production"})
	assert.Equal(t, StageDeployed, d.Stage())
}

func TestAddCommit_DedupAndCap(t *testing.T) {
	d := &Delivery{}
	d.AddCommit(Commit{Repo: "a/b", SHA: "1"})
	d.AddCommit(Commit{Repo: "a/b", SHA: "1", OnDefault: true})
	assert.Len(t, d.Commits, 1)
	assert.Equal(t, StageMerged, d.Stage(), "a commit on main means merged")
	for i := range MaxCommits + 5 {
		d.AddCommit(Commit{Repo: "a/b", SHA: string(rune('a' + i))})
	}
	assert.Len(t, d.Commits, MaxCommits)
}

func TestDelivery_SetAutoMerge_ReplacesBySha_AndKeepsTheNewest(t *testing.T) {
	d := &Delivery{}
	d.SetAutoMerge(AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeMerging})
	d.SetAutoMerge(AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeMerged})
	require.Len(t, d.AutoMerges, 1)
	require.Equal(t, AutoMergeMerged, d.FindAutoMerge("a/b", 1, "s1").Outcome)
	require.Nil(t, d.FindAutoMerge("a/b", 2, "s1"))
	for i := 0; i < MaxAutoMerges+5; i++ {
		d.SetAutoMerge(AutoMerge{Repo: "a/b", Number: 100 + i, SHA: "x"})
	}
	require.Len(t, d.AutoMerges, MaxAutoMerges)
	require.Equal(t, 100+MaxAutoMerges+4, d.AutoMerges[MaxAutoMerges-1].Number)
}

// HERO-293: a merge after the last deploy is not live until the next deploy.
func TestLive_MergeAfterTheDeployIsNotLive(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 23, 34, 0, 0, time.UTC)
	d := &Delivery{
		Commits: []Commit{{Repo: "a/b", SHA: "old", OnDefault: true, At: t0.Add(-time.Hour)}},
		Deploys: []Deploy{{Env: EnvProduction, SHA: "4e97bd7", At: t0}},
	}
	if !d.Live() || d.Stage() != StageDeployed {
		t.Fatalf("deployed work: live %v stage %q", d.Live(), d.Stage())
	}
	d.AddCommit(Commit{Repo: "a/b", SHA: "c0642cc", OnDefault: true, At: t0.Add(9 * time.Hour)})
	if d.Live() || d.Stage() != StageMerged {
		t.Fatalf("a newer merge: want not live and merged, got live %v stage %q", d.Live(), d.Stage())
	}
	if d.LiveIn("staging") {
		t.Fatal("no staging deploy")
	}
	d.SetDeploy(Deploy{Env: EnvProduction, SHA: "c0642cc", At: t0.Add(10 * time.Hour)})
	if !d.Live() {
		t.Fatal("the next deploy makes it live again")
	}
	// A branch commit (not on the default branch) after the deploy changes nothing.
	d.AddCommit(Commit{Repo: "a/b", SHA: "wip", At: t0.Add(11 * time.Hour)})
	if !d.Live() {
		t.Fatal("unmerged work does not undo live")
	}
}
