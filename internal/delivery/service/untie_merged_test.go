package service

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	taskmodel "iamhero.dev/internal/task/model"
)

// oldMerge has #4 of the second task merged and, from before the rule, on the first one
// too, whose only merge it is. list are the commits in it.
func oldMerge(t *testing.T, fork bool, list ...prcommits.Commit) (*branchWorld, *closing, *readAtOnce) {
	t.Helper()
	w, c := closingWorld(t)
	r := &readAtOnce{w: w, closes: c, list: list}
	w.svc.SetPRTasks(r)
	w.oldTies(model.PR{Number: 4, Branch: "hero/DEMO-2", Fork: fork, HeadSHA: sha("b"), MergeSHA: sha("d"), Title: "fix: two after DEMO-1"})
	c.ok("DEMO-1", "a")
	return w, c, r
}

// Records from before the rule do not say whether a commit or only the title tied a merge.
// Its commits do.
func TestUntieStray_AnOldMergeIsReadFirst(t *testing.T) {
	two := commit("b", "fix: two (DEMO-2)")
	for name, fork := range map[string]bool{"": false, "from a fork": true} {
		t.Run("a commit of the task is in it "+name, func(t *testing.T) {
			w, c, r := oldMerge(t, fork, commit("a", "fix: one (DEMO-1)"), two)
			require.NoError(t, w.svc.UntieStray(t.Context()))
			require.Len(t, w.rec("DEMO-1").PRs, 1, "it is the only merge of the task")
			assert.Equal(t, sha("a"), w.rec("DEMO-1").PRs[0].Work)
			if !fork { // the merge of a fork's pull request closes no task by itself
				assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
			}

			reads := r.reads
			require.NoError(t, w.svc.UntieStray(t.Context()))
			assert.Equal(t, reads, r.reads, "it is proven now")
		})
	}
	t.Run("only the title names the task", func(t *testing.T) {
		w, _, _ := oldMerge(t, false, two)
		require.NoError(t, w.svc.UntieStray(t.Context()))
		assert.Empty(t, w.rec("DEMO-1").PRs)
		assert.Equal(t, taskmodel.StatusReview, w.status("DEMO-1"), "nothing of it was merged")
	})
}

func TestUntieStray_AnOldMergeThatCannotBeRead(t *testing.T) {
	for name, breaks := range map[string]func(r *readAtOnce){
		"GitHub does not answer":      func(r *readAtOnce) { r.err = errors.New("no answer") },
		"the list is of another head": func(r *readAtOnce) { r.more = 1 },
		"more commits than can be read": func(r *readAtOnce) {
			r.base, r.diff, r.older = sha("0"), []prcommits.Commit{commit("x", "x"), commit("b", "fix: two (DEMO-2)")}, 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, c, r := oldMerge(t, false, commit("a", "fix: one (DEMO-1)"), commit("b", "fix: two (DEMO-2)"))
			good := *r
			breaks(r)
			_ = w.svc.UntieStray(t.Context())
			require.Len(t, w.rec("DEMO-1").PRs, 1, "nobody knows yet")
			assert.Equal(t, model.PRMerged, w.rec("DEMO-1").PRs[0].State)

			*r = good
			require.NoError(t, w.svc.UntieStray(t.Context()))
			assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
		})
	}
	w, _, _ := oldMerge(t, false)
	w.svc.SetPRTasks(nil)
	require.NoError(t, w.svc.UntieStray(t.Context()))
	assert.Len(t, w.rec("DEMO-1").PRs, 1, "a hub that reads no commits")
}

// A branch that only has the key in its name ties nothing. A commit of the task in it does.
func TestService_OnlyTheExactBranchTies(t *testing.T) {
	for _, branch := range []string{"hero/DEMO-2-after-DEMO-1", "revert-3-hero/DEMO-1", "fix/DEMO-1-cart", "hero/demo-1"} {
		t.Run(branch, func(t *testing.T) {
			w := newBranchWorld(t)
			w.lists(commit("b", "Revert \"fix: one (DEMO-1)\""))
			w.pull(delivery.PullRequest{Number: 4, Action: "opened", HeadBranch: branch, HeadSHA: sha("b"), BaseBranch: "main"})
			assert.Empty(t, w.store)

			w.lists(commit("a", "fix: one (DEMO-1)"))
			w.pull(delivery.PullRequest{Number: 4, Action: "synchronize", HeadBranch: branch, HeadSHA: sha("a"), BaseBranch: "main"})
			assert.Equal(t, 1, w.open("DEMO-1"))
			w.merged(4, branch, "a", "c")
			_, all := w.rec("DEMO-1").AllMerged()
			assert.True(t, all)
		})
	}
}

// The end is told, or found, while the commits cannot be read: the record then only says
// closed. The next start still reads them before it takes anything out.
func TestUntieStray_AnOldTieThatEndedUnread(t *testing.T) {
	for name, message := range map[string]string{"with a commit of the task": "fix: one (DEMO-1)", "without one": "fix: two (DEMO-2)"} {
		t.Run(name, func(t *testing.T) {
			w, c, r := oldMerge(t, false, commit("a", message))
			w.rec("DEMO-1").PRs[0].State = model.PROpen
			r.live, r.more = &model.Live{SHA: sha("a"), State: model.PRMerged}, 1
			require.NoError(t, w.svc.UntieStray(t.Context()))
			require.True(t, r.behind)
			require.Equal(t, model.PRClosed, w.rec("DEMO-1").PRs[0].State)

			require.NoError(t, w.svc.UntieStray(t.Context()))
			require.Len(t, w.rec("DEMO-1").PRs, 1, "still not read")

			r.more = 0
			require.NoError(t, w.svc.UntieStray(t.Context()))
			if message == "fix: two (DEMO-2)" {
				assert.Empty(t, w.rec("DEMO-1").PRs)
				return
			}
			assert.Equal(t, model.PRMerged, w.rec("DEMO-1").PRs[0].State)
			assert.Equal(t, taskmodel.StatusDone, w.status("DEMO-1"), c.refused["DEMO-1"])
		})
	}
}

// A record of a branch that is not known may be the task's own pull request.
func TestUntieStray_AnUnknownBranchStays(t *testing.T) {
	w, _, r := oldMerge(t, false, commit("b", "wip"))
	p := &w.rec("DEMO-1").PRs[0]
	p.State, p.Branch = model.PROpen, ""
	r.live = &model.Live{SHA: sha("b"), State: model.PRMerged}
	require.NoError(t, w.svc.UntieStray(t.Context()))
	require.Len(t, w.rec("DEMO-1").PRs, 1)
	assert.Equal(t, model.PRMerged, w.rec("DEMO-1").PRs[0].State)
}
