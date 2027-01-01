package model

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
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
	d.AddCommit(&Commit{Repo: "a/b", SHA: "1"})
	d.AddCommit(&Commit{Repo: "a/b", SHA: "1", OnDefault: true})
	assert.Len(t, d.Commits, 1)
	assert.Equal(t, StageMerged, d.Stage(), "a commit on main means merged")
	for i := range MaxCommits + 5 {
		d.AddCommit(&Commit{Repo: "a/b", SHA: string(rune('a' + i))})
	}
	assert.Len(t, d.Commits, MaxCommits)
}

func TestDelivery_SetAutoMerge_ReplacesBySha_AndKeepsTheNewest(t *testing.T) {
	d := &Delivery{}
	d.SetAutoMerge(&AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeMerging})
	d.SetAutoMerge(&AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeMerged})
	require.Len(t, d.AutoMerges, 1)
	require.Equal(t, AutoMergeMerged, d.FindAutoMerge("a/b", 1, "s1").Outcome)
	require.Nil(t, d.FindAutoMerge("a/b", 2, "s1"))
	for i := 0; i < MaxAutoMerges+5; i++ {
		d.SetAutoMerge(&AutoMerge{Repo: "a/b", Number: 100 + i, SHA: "x"})
	}
	require.Len(t, d.AutoMerges, MaxAutoMerges)
	require.Equal(t, 100+MaxAutoMerges+4, d.AutoMerges[MaxAutoMerges-1].Number)
}

// HERO-293: a merge after the last deploy is not live until the next deploy.
func TestLive_MergeAfterTheDeployIsNotLive(t *testing.T) {
	t0 := time.Date(2026, 12, 3, 23, 34, 0, 0, time.UTC)
	d := &Delivery{
		Commits: []Commit{{Repo: "a/b", SHA: "old", OnDefault: true, At: t0.Add(-time.Hour)}},
		Deploys: []Deploy{{Env: EnvProduction, SHA: "a1b2c3d", At: t0}},
	}
	if !d.Live() || d.Stage() != StageDeployed {
		t.Fatalf("deployed work: live %v stage %q", d.Live(), d.Stage())
	}
	d.AddCommit(&Commit{Repo: "a/b", SHA: "d4c3b2a", OnDefault: true, At: t0.Add(9 * time.Hour)})
	if d.Live() || d.Stage() != StageMerged {
		t.Fatalf("a newer merge: want not live and merged, got live %v stage %q", d.Live(), d.Stage())
	}
	if d.LiveIn("staging") {
		t.Fatal("no staging deploy")
	}
	d.SetDeploy(Deploy{Env: EnvProduction, SHA: "d4c3b2a", At: t0.Add(10 * time.Hour)}, nil)
	if !d.Live() {
		t.Fatal("the next deploy makes it live again")
	}
	// A branch commit (not on the default branch) after the deploy changes nothing.
	d.AddCommit(&Commit{Repo: "a/b", SHA: "wip", At: t0.Add(11 * time.Hour)})
	if !d.Live() {
		t.Fatal("unmerged work does not undo live")
	}
}

// A look takes back only its own "merging" entry, wherever it lies, and what was
// there before the looks comes back when the last of them stops.
func TestStopMerging(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	look := func(n int) AutoMerge { // all of one millisecond
		return AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeMerging, Checks: n, At: at, Attempt: bson.NewObjectID()}
	}
	waits := AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeWaiting, At: at}
	other := AutoMerge{Repo: "a/b", Number: 2, SHA: "s2", Outcome: AutoMergeMerging, At: at}
	for _, order := range [][]int{{0, 1, 2}, {2, 1, 0}, {1, 0, 2}, {1, 2, 0}} {
		d := &Delivery{AutoMerges: []AutoMerge{waits, other}}
		looks := []AutoMerge{look(0), look(1), look(2)}
		for i := range looks {
			assert.NoError(t, d.StartMerging(&looks[i]))
		}
		for i, n := range order {
			assert.Equal(t, AutoMergeMerging, d.FindAutoMerge("a/b", 1, "s1").Outcome, "%v: %d still merge", order, 3-i)
			assert.NoError(t, d.StopMerging(&looks[n]))
			assert.Error(t, d.StopMerging(&looks[n]), "only once")
			if i == 1 {
				assert.Equal(t, order[2], d.FindAutoMerge("a/b", 1, "s1").Checks, "the one that goes on is the one that did not stop")
			}
		}
		assert.Equal(t, []AutoMerge{waits, other}, d.AutoMerges)
	}
}

// Too many attempts at once: the new one is not started, and no call that may be
// on its way is dropped. Calls that GitHub never answered do not count.
func TestStartMerging_Full(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	look := func(when time.Time) *AutoMerge {
		return &AutoMerge{Repo: "a/b", Number: 1, SHA: "s1", Outcome: AutoMergeMerging, At: when, Attempt: bson.NewObjectID()}
	}
	d := &Delivery{}
	for range 2 * maxMerging {
		require.NoError(t, d.StartMerging(look(at)))
		at = at.Add(mergeCall)
	}
	assert.Len(t, d.FindAutoMerge("a/b", 1, "s1").Under, 1, "of the calls without an answer the newest stays")

	assert.False(t, d.Busy("a/b", 1, "s1", at), "no answer came")

	first := look(at)
	require.NoError(t, d.StartMerging(first))
	later := make([]*AutoMerge, 0, maxMerging-1)
	for range maxMerging - 1 {
		later = append(later, look(at))
		require.NoError(t, d.StartMerging(later[len(later)-1]))
	}
	late := look(at)
	assert.Error(t, d.StartMerging(late))
	assert.Error(t, d.StopMerging(late), "it wrote nothing")
	for _, l := range later {
		assert.NoError(t, d.StopMerging(l))
	}
	assert.True(t, d.Busy("a/b", 1, "s1", at))
	assert.Equal(t, first.Attempt, d.FindAutoMerge("a/b", 1, "s1").Attempt, "the oldest is still there")
	assert.NoError(t, d.StartMerging(late), "there is room again")
}

func TestSetBranch_KeepsTheOldEnds(t *testing.T) {
	d := &Delivery{TaskKey: "DEMO-1"}
	push := func(shas ...string) []string {
		for _, sha := range shas {
			d.SetBranch(Branch{Repo: "acme/shop", Name: "hero/DEMO-1", LastSHA: sha})
		}
		return d.Branches[0].Old
	}
	if got := push("a", "a"); len(got) != 0 {
		t.Fatalf("the same end again: %v", got)
	}
	if got := push("b", "a", "b"); !slices.Equal(got, []string{"a", "b"}) {
		t.Fatalf("each once: %v", got)
	}
	for i := range 2 * maxOld {
		push(strconv.Itoa(i))
	}
	if got := d.Branches[0].Old; len(got) != maxOld || got[maxOld-1] != strconv.Itoa(2*maxOld-2) {
		t.Fatalf("the newest stay: %v", got)
	}
}

func TestPushOwn_TheFirstPushToldKeepsWhatItReplaced(t *testing.T) {
	d := &Delivery{TaskKey: "DEMO-1"}
	for _, e := range []HeadEvent{{Head: "a"}, {Before: "x", Head: "b"}, {Before: "b", Head: "c"}} {
		e.Repo = "acme/shop"
		d.PushOwn(&e)
	}
	if got := d.Branches[0].Old; !slices.Equal(got, []string{"a", "x", "b"}) {
		t.Fatalf("old ends: %v", got)
	}
}
