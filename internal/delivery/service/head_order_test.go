package service

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

// An event of no push tells of the commit before the push does. The forced push
// back is not taken for the first of the two.
func TestService_HeadOfThePullRequest_AnEditIsToldBeforeThePush(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.own(3, "opened", "", "a")
	g.answer(true)

	g.heads[3] = "b"
	w.own(3, "edited", "", "b")
	w.force("a", "b")
	w.own(3, "synchronize", "a", "b")
	g.answer(true)
	assert.Equal(t, sha("b"), w.headOf(3))
	assert.Len(t, g.moves.tasks, 1)

	g.heads[3] = "a"
	w.force("b", "a")
	w.own(3, "synchronize", "b", "a")
	g.answer(true)
	assert.Len(t, g.moves.tasks, 2, "the commit that is back is reviewed")
	head, _ := w.reviewed("a")
	assert.True(t, head)
	head, passed := w.reviewed("b")
	assert.False(t, head)
	assert.True(t, passed)
}

// One branch, two pull requests into different branches, and an event is missing.
func TestService_HeadOfThePullRequest_TwoOfOneBranch(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a", 4: "a"})
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.own(3, "opened", "", "a")
	w.own(4, "opened", "", "a")
	g.answer(true)
	move := func(to string, moves int, events func()) {
		t.Helper()
		g.heads[3], g.heads[4] = to, to
		events()
		g.answer(true)
		assert.Equal(t, []string{sha(to), sha(to)}, []string{w.headOf(3), w.headOf(4)})
		assert.Len(t, g.moves.tasks, moves, "once for both")
	}
	move("b", 1, func() { w.own(3, "synchronize", "a", "b") }) // of one of them only
	head, passed := w.reviewed("a")
	assert.False(t, head)
	assert.True(t, passed)
	move("c", 2, func() { w.own(3, "synchronize", "b", "c"); w.own(4, "synchronize", "b", "c") })
	move("b", 3, func() { w.force("c", "b") }) // the push only
}

// A review can be planned for a commit that is taken back before GitHub was read.
func TestService_HeadOfThePullRequest_BackBeforeTheRead(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a"})
	w.own(3, "opened", "", "a")
	g.answer(true)
	w.force("a", "b")
	g.answer(false)
	assert.Empty(t, g.moves.tasks)
	w.force("b", "a")
	g.answer(true)
	assert.Len(t, g.moves.tasks, 1, "the commit that is back is planned again")
}

// "opened" and the event of the push are lost.
func TestService_HeadOfThePullRequest_KnownFromALaterEvent(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "b"})
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.force("a", "b")
	w.own(3, "edited", "", "b")
	g.answer(true)
	g.answer(true)
	assert.Len(t, g.moves.tasks, 1)
}

// One of two pull requests is closed, and nobody told of it.
func TestService_HeadOfThePullRequest_ClosedWithoutAnEvent(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{3: "a", 4: "a"})
	w.own(3, "opened", "", "a")
	w.own(4, "opened", "", "a")
	g.heads = map[int]string{4: "b"}
	w.force("a", "b")
	g.answer(true)
	g.heads[4] = "a"
	w.own(4, "synchronize", "b", "a")
	g.answer(true)
	head, _ := w.reviewed("b")
	assert.False(t, head)
	head, _ = w.reviewed("a")
	assert.True(t, head)
}

// Whatever the pushes are, also back to an earlier commit, and in whatever order
// their events come, sent twice or missing: after the last event is read from
// GitHub, only the last commit can be reviewed, and a review of it was asked for. At
// no moment before that a review of another commit that the record knows starts.
func TestService_HeadOfThePullRequest_AnyOrder(t *testing.T) {
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 1)) //nolint:gosec // a repeatable test
		w := newBranchWorld(t)
		g := w.onGitHub(map[int]string{3: "a", 4: "a"})
		w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
		w.own(3, "opened", "", "a")
		w.own(4, "opened", "", "a")
		now, path := "a", "a"
		var events []func()
		for range 1 + r.IntN(5) {
			before, next := now, string("abcd"[r.IntN(4)])
			if next == before {
				continue
			}
			all := []func(){
				func() { w.force(before, next) },
				func() { w.own(3, "synchronize", before, next) },
				func() { w.own(4, "synchronize", before, next) },
				func() { w.own(3, "edited", "", next) },
				func() { w.own(3, "reopened", "", next) },
				func() { w.own(3+r.IntN(2), "closed", "", next) },
			}
			r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
			sent := all[:1+r.IntN(len(all))]
			events = append(events, sent...)
			if r.IntN(3) == 0 {
				events = append(events, sent...)
			}
			now, path = next, path+next
		}
		r.Shuffle(len(events), func(i, j int) { events[i], events[j] = events[j], events[i] })
		for _, e := range events {
			e()
			if r.IntN(4) == 0 {
				g.heads[3], g.heads[4] = now, now
				g.answer(false)
			}
			for _, c := range path {
				if !told(w.rec("DEMO-1"), sha(string(c))) {
					continue // it can be of any branch
				}
				if pr, err := g.start(string(c)); err == nil {
					assert.Equal(t, g.heads[3], string(c), "seed %d: only what GitHub has is reviewed", seed)
					assert.NotNil(t, pr, "seed %d: with its pull request", seed)
				}
			}
		}
		g.heads[3], g.heads[4] = now, now
		g.answer(true)
		assert.Equal(t, []string{sha(now), sha(now)}, []string{w.headOf(3), w.headOf(4)}, "seed %d: %s", seed, path)
		for _, old := range path {
			head, passed := w.reviewed(string(old))
			assert.Equal(t, string(old) == now, head, "seed %d: a review of %c in %s", seed, old, path)
			assert.Equal(t, string(old) != now, passed, "seed %d: a review of %c in %s", seed, old, path)
		}
		for _, b := range w.rec("DEMO-1").Branches {
			assert.Equal(t, sha(now), b.LastSHA, "seed %d: %s", seed, path)
		}
		if now != "a" {
			assert.NotEmpty(t, g.moves.tasks, "seed %d: %s", seed, path)
		}
	}
}

// A new commit is pushed after the hand-over and before "opened" is told.
func TestService_HeadOfThePullRequest_PushedBeforeItIsKnown(t *testing.T) {
	for _, order := range [][]string{{"push", "opened", "synchronize"}, {"push", "synchronize", "opened"}, {"synchronize", "push", "opened"}, {"synchronize", "opened"}, {"opened", "push"}, {"push", "opened"}} {
		w := newBranchWorld(t)
		g := w.onGitHub(map[int]string{3: "b"})
		w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
		for _, e := range order {
			switch e {
			case "push":
				w.force("a", "b")
			case "opened":
				w.own(3, e, "", "a")
			default:
				w.own(3, e, "a", "b")
			}
		}
		g.answer(true)
		assert.Equal(t, sha("b"), w.headOf(3), order)
		assert.Len(t, g.moves.tasks, 1, "the new commit is reviewed once: %v", order)
	}
}

// The branch is deleted after the merge and created again at an earlier head of it.
func TestService_HeadOfThePullRequest_TheBranchIsMadeAgain(t *testing.T) {
	w := newBranchWorld(t)
	g := w.onGitHub(map[int]string{4: "a"})
	w.push(ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.push(ownBranch, delivery.PushCommit{SHA: sha("b"), Message: "wip"})
	w.own(3, "opened", "", "b")
	w.pull(delivery.PullRequest{Number: 3, Action: "closed", Merged: true, MergeSHA: sha("e"), HeadBranch: ownBranch, HeadSHA: sha("b"), BaseBranch: "main"})
	w.pushAfter("", ownBranch, delivery.PushCommit{SHA: sha("a"), Message: "wip", At: w.now})
	w.own(4, "opened", "", "a")
	g.answer(true)
	assert.Equal(t, sha("b"), w.headOf(3))
	assert.Equal(t, sha("a"), w.headOf(4))
	assert.Equal(t, sha("a"), w.rec("DEMO-1").Branches[0].LastSHA)
	assert.Empty(t, g.moves.tasks)
}

// told: some event has named the commit.
func told(d *model.Delivery, commit string) bool {
	return slices.ContainsFunc(d.Commits, func(c model.Commit) bool { return c.SHA == commit }) ||
		slices.ContainsFunc(d.Branches, func(b model.Branch) bool { return b.LastSHA == commit }) ||
		slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.HeadSHA == commit || slices.Contains(p.OldHeads, commit) })
}
