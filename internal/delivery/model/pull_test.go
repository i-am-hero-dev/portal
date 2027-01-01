package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSetPR_KeepsTheEarlierHeads(t *testing.T) {
	d := &Delivery{}
	for _, head := range []string{"a", "a", "b", "", "c"} {
		d.SetPR(&PR{Repo: "acme/app", Number: 1, State: PROpen, HeadSHA: head})
	}
	pr := d.FindPR("acme/app", 1)
	assert.Equal(t, []string{"a", "b"}, pr.OldHeads)
	d.MergePR(&PR{Repo: "acme/app", Number: 1, State: PRMerged, HeadSHA: "c", MergeSHA: "m"})
	pr.Commits = []string{"b", "x", "c"}
	assert.Equal(t, []string{"a", "b", "x"}, pr.Others())
}

func TestSetPR_KeepsTheHeadsOfALongPullRequest(t *testing.T) {
	d := &Delivery{}
	head := func(i int) string { return fmt.Sprintf("%040x", i) }
	for i := range 1500 {
		d.SetPR(&PR{Repo: "acme/app", Number: 1, State: PROpen, HeadSHA: head(i)})
	}
	pr := d.FindPR("acme/app", 1)
	assert.Contains(t, pr.OldHeads, head(0))
	assert.Len(t, pr.Others(), 1499)
	for i := range 20 { // back and forth
		d.SetPR(&PR{Repo: "acme/app", Number: 1, State: PROpen, HeadSHA: head(i % 2)})
	}
	assert.Len(t, d.FindPR("acme/app", 1).OldHeads, 1500)
}

func TestPR_OfTask(t *testing.T) {
	for branch, want := range map[string]bool{
		"hero/DEMO-1": true, "demo-1": false, "hero/demo-1": false, "fix/DEMO-1-cart": false, "revert-3-hero/DEMO-1": false, "hero/DEMO-1-cart": false,
		"hero/DEMO-2-after-DEMO-1": false, "hero/DEMO-12": false, "hero/": false, "fix": false, "": false,
	} {
		assert.Equal(t, want, (&PR{Branch: branch}).OfTask("DEMO-1"), branch)
	}
	assert.False(t, (&PR{Branch: "hero/DEMO-1"}).OfTask("nokey"))
	assert.False(t, (&PR{Branch: "hero/"}).OfTask(""))
}

// A merge is known before its commit: a late event of the open pull request does not
// undo it, and the event of the merge adds the commit but no second time.
func TestSetPR_AMergeWithoutItsCommitIsFinal(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{TaskKey: "DEMO-1"}
	d.MergePR(&PR{Repo: "acme/app", Number: 1, State: PRMerged, Branch: "hero/DEMO-1", HeadSHA: "b", At: at})
	for _, state := range []string{PROpen, PRClosed} {
		late := &PR{Repo: "acme/app", Number: 1, Title: "late " + state, State: state, Branch: "hero/DEMO-1", HeadSHA: "a", At: at.Add(time.Second)}
		d.FollowPR(late, &HeadEvent{Repo: "acme/app", Head: "a", At: late.At})
		pr := d.FindPR("acme/app", 1)
		assert.Equal(t, PRMerged, pr.State)
		assert.Equal(t, "b", pr.HeadSHA)
		assert.Equal(t, late.Title, pr.Title)
	}
	assert.Empty(t, d.Commits)

	d.MergePR(&PR{Repo: "acme/app", Number: 1, State: PRMerged, Branch: "hero/DEMO-1", HeadSHA: "b", MergeSHA: "m", At: at.Add(time.Minute)})
	pr := d.FindPR("acme/app", 1)
	assert.Equal(t, "m", pr.MergeSHA)
	assert.Equal(t, at, pr.At)
	assert.True(t, d.HasCommit("m"))
	d.MergePR(&PR{Repo: "acme/app", Number: 1, State: PRMerged, At: at.Add(time.Hour)})
	assert.Equal(t, "m", d.FindPR("acme/app", 1).MergeSHA, "who does not know the commit takes none away")
}

// GitHub was read before the event of the merge came: the merge is as new as that
// read, and not as old as the last push.
func TestConfirm_AMergeHasTheTimeItWasFound(t *testing.T) {
	pushed := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	found := pushed.Add(48 * time.Hour)
	for _, head := range []string{"a", "b"} {
		d := &Delivery{TaskKey: "DEMO-1"}
		d.SetPR(&PR{Repo: "acme/app", Number: 1, State: PROpen, Branch: "hero/DEMO-1", HeadSHA: "a", At: pushed})
		pr := d.FindPR("acme/app", 1)
		assert.NoError(t, d.Confirm(pr, pr.ReadAs(Live{SHA: head, State: PRMerged}, true), found))
		assert.Equal(t, found, d.FindPR("acme/app", 1).At)
		d.MergePR(&PR{Repo: "acme/app", Number: 1, State: PRMerged, Branch: "hero/DEMO-1", HeadSHA: head, MergeSHA: "m", At: found.Add(time.Minute)})
		assert.Equal(t, found, d.FindPR("acme/app", 1).At)
		assert.True(t, d.HasCommit("m"))
	}
}
