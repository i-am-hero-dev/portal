package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/delivery"
)

func (w *branchWorld) merged(number int, branch, head, squash string) {
	w.t.Helper()
	w.pull(delivery.PullRequest{Number: number, Title: "x", Action: "closed", Merged: true, HeadBranch: branch, HeadSHA: sha(head), BaseBranch: "main", MergeSHA: sha(squash)})
}

func (w *branchWorld) requireLive(want map[string]bool, when string) {
	w.t.Helper()
	d := w.rec("DEMO-1")
	for c, yes := range want {
		assert.Equal(w.t, yes, isLive(d, sha(c)), "%s: commit %s", when, c)
	}
}

// Two pushes, a merge of the second one's head and a push after the merge. The
// same commits are live in whatever order GitHub tells them.
func TestService_MergeAndItsPushesInAnyOrder(t *testing.T) {
	const branch = "hero/DEMO-1"
	steps := map[string]func(*branchWorld){
		"push ab": func(w *branchWorld) {
			w.pushAfter("", branch, delivery.PushCommit{SHA: sha("a"), Message: "one"}, delivery.PushCommit{SHA: sha("b"), Message: "two"})
		},
		"push c": func(w *branchWorld) {
			w.pushAfter(sha("b"), branch, delivery.PushCommit{SHA: sha("c"), Message: "three"})
		},
		"merge": func(w *branchWorld) { w.merged(3, branch, "c", "e") },
		"push d": func(w *branchWorld) {
			w.pushAfter(sha("c"), branch, delivery.PushCommit{SHA: sha("d"), Message: "four"})
		},
	}
	var orders [][]string
	var add func(order []string)
	add = func(order []string) {
		if len(order) == len(steps) {
			orders = append(orders, order)
			return
		}
	next:
		for name := range steps {
			for _, had := range order {
				if had == name {
					continue next
				}
			}
			add(append(append([]string{}, order...), name))
		}
	}
	add(nil)
	assert.Len(t, orders, 24)
	for _, order := range orders {
		w := newBranchWorld(t)
		for _, name := range order {
			steps[name](w)
		}
		w.deploy(sha("e"))
		w.requireLive(map[string]bool{"a": true, "b": true, "c": true, "e": true, "d": false}, "told as "+order[0]+", "+order[1]+", "+order[2]+", "+order[3])
	}
}

// The branch is deleted by the merge and made again from main for a second pull
// request: its commits wait for that one.
func TestService_BranchMadeAgainAfterTheMerge(t *testing.T) {
	for _, toldFirst := range []string{"merge", "push"} {
		w := newBranchWorld(t)
		w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "one"})
		if toldFirst == "merge" {
			w.merged(3, "hero/DEMO-1", "a", "b")
		}
		w.pushAfter("", "hero/DEMO-1", delivery.PushCommit{SHA: sha("c"), Message: "two"})
		w.merged(3, "hero/DEMO-1", "a", "b")
		w.deploy(sha("b"))
		w.requireLive(map[string]bool{"a": true, "c": false}, "first merge, told first: "+toldFirst)
		w.merged(4, "hero/DEMO-1", "c", "d")
		w.deploy(sha("d"))
		w.requireLive(map[string]bool{"a": true, "c": true}, "second merge, told first: "+toldFirst)
	}
}

// A forced push takes commits off the branch, and GitHub names the old head as
// the one before. What was replaced did not go in with the merge, on a branch of
// any name and whenever the merge is told.
func TestService_ForcedPushReplacesCommits(t *testing.T) {
	for _, branch := range []string{"hero/DEMO-1", "cart"} {
		for _, mergeFirst := range []bool{false, true} {
			w := newBranchWorld(t)
			w.lists(commit("b", "fix: other (DEMO-1)"), commit("c", "fix: more (DEMO-1)"))
			w.push(branch, delivery.PushCommit{SHA: sha("a"), Message: "fix: one (DEMO-1)"})
			forced := &delivery.Push{Before: sha("a"), Forced: true, Ref: "refs/heads/" + branch, Commits: []delivery.PushCommit{
				{SHA: sha("b"), Message: "fix: other (DEMO-1)"}, {SHA: sha("c"), Message: "fix: more (DEMO-1)"},
			}}
			if mergeFirst {
				w.merged(3, branch, "c", "e")
			}
			w.send(forced)
			w.merged(3, branch, "c", "e")
			w.deploy(sha("e"))
			w.requireLive(map[string]bool{"a": false, "b": true, "c": true, "e": true}, branch)
		}
	}
}

// On a branch without the key only the commits that name the task are in the
// record. GitHub's list tells that all of them went in, also behind one that does not.
func TestService_MergeOfABranchWithoutTheKey(t *testing.T) {
	w := newBranchWorld(t)
	w.lists(commit("a", "fix: one (DEMO-1)"), commit("b", "no key"), commit("c", "fix: two (DEMO-1)"), commit("d", "no key"), commit("f", "fix: three (DEMO-1)"))
	w.push("cart", delivery.PushCommit{SHA: sha("a"), Message: "fix: one (DEMO-1)"})
	w.push("cart", delivery.PushCommit{SHA: sha("b"), Message: "no key"})
	w.push("cart", delivery.PushCommit{SHA: sha("c"), Message: "fix: two (DEMO-1)"}, delivery.PushCommit{SHA: sha("d"), Message: "no key"}, delivery.PushCommit{SHA: sha("f"), Message: "fix: three (DEMO-1)"})
	w.merged(3, "cart", "f", "e")
	w.push("cart", delivery.PushCommit{SHA: sha("9"), Message: "fix: later (DEMO-1)"})
	w.deploy(sha("e"))
	w.requireLive(map[string]bool{"a": true, "c": true, "f": true, "e": true, "9": false}, "cart")
	assert.True(t, w.rec("DEMO-1").Live(), "the task itself is")
}
