package service

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
)

// The list never gets to the head of a pull request that is closed: the last read has
// the task of the commit looked at.
func TestPRTasks_AListThatStaysBehind(t *testing.T) {
	w, r := sharedWorld(t)
	w.merge(3, "hero/DEMO-1", "e")
	r.looks.tasks, r.list = nil, nil
	r.live = &model.Live{SHA: sha("0"), State: model.PRClosed}
	w.shared("closed", "0")
	assert.True(t, r.behind)
	assert.NotContains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
	r.last = true
	require.NoError(t, w.svc.UntieStray(t.Context()))
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
}

// Pages of two heads: one commit is there twice, and the side commit of the first task
// is missing. All of them are under the head, and there are as many as GitHub counts.
func TestPRTasks_AListWithACommitTwice(t *testing.T) {
	w, r := sharedWorld(t)
	first := prcommits.Commit{SHA: sha("b"), Parents: []string{sha("0")}}
	r.list = []prcommits.Commit{first, first, {SHA: sha("d"), Parents: []string{sha("b"), sha("a")}}}
	w.shared("synchronize", "d")
	assert.True(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"))

	r.list, r.more = []prcommits.Commit{first, {SHA: sha("d"), Parents: []string{sha("b"), sha("a")}}}, 1
	w.shared("synchronize", "d")
	assert.True(t, r.behind, "one is missing")
	assert.Equal(t, 1, w.open("DEMO-1"))
}

func TestPRTasks_TheHeadMovesMeanwhile(t *testing.T) {
	w, r := sharedWorld(t)
	r.list = []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}
	r.during = func() { r.live = &model.Live{SHA: sha("d"), State: model.PROpen} }
	w.shared("synchronize", "b")
	assert.True(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"))
}

// The list is GitHub's difference to the base: when the base moves between the two
// reads, the same head and count can list other commits, so nothing is untied on it.
func TestPRTasks_TheBaseMovesMeanwhile(t *testing.T) {
	w, r := sharedWorld(t)
	r.list = []prcommits.Commit{commit("x", "fix: other"), commit("b", "fix: two (DEMO-2)")}
	r.during = func() { r.base = sha("e") }
	w.shared("synchronize", "b")
	assert.True(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"), "a list of another base takes nothing away")
}

// The base moves away and back between the two reads: both reads agree, but the list was
// made against the other base. The commits between the base and the head that were read
// are what decides, so the task stays tied.
func TestPRTasks_TheBaseMovesAwayAndBack(t *testing.T) {
	w, r := sharedWorld(t)
	r.base = sha("e")
	r.diff = []prcommits.Commit{commit("a", "fix: one (DEMO-1)"), commit("b", "fix: two (DEMO-2)")}
	r.list = []prcommits.Commit{commit("x", "fix: other"), commit("b", "fix: two (DEMO-2)")}
	w.shared("synchronize", "b")
	assert.False(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"), "the list of a base it is no longer at takes nothing away")
}

// The comparison of the base and the head is used only when nothing speaks against it.
func TestPRTasks_ACompareThatCannotBeTrusted(t *testing.T) {
	for name, change := range map[string]func(r *readAtOnce){
		"no common commit": func(r *readAtOnce) { r.unknown = true },
		"the head moves":   func(r *readAtOnce) { r.during = func() { r.live = &model.Live{SHA: sha("d"), State: model.PROpen} } },
		"another count":    func(r *readAtOnce) { r.more = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			w, r := sharedWorld(t)
			r.base = sha("e")
			r.diff = []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}
			r.list = r.diff
			change(r)
			w.shared("synchronize", "b")
			assert.True(t, r.behind)
			assert.Equal(t, 1, w.open("DEMO-1"), "nothing is untied on it")
		})
	}
}

// A pull request longer than GitHub lists: the comparison of its fixed commits is used,
// so a commit in it ties its task, and a list of the moving base is never used.
func TestPRTasks_ALongPullRequestTiesFromItsComparison(t *testing.T) {
	w, r := sharedWorld(t)
	r.base = sha("e")
	r.diff = make([]prcommits.Commit, 1001)
	for i := range r.diff {
		r.diff[i] = prcommits.Commit{SHA: fmt.Sprintf("%040d", i+1), Message: "x"}
	}
	r.diff[0].Message = "fix: three (DEMO-3)"
	r.diff[len(r.diff)-1] = commit("b", "fix: two (DEMO-2)")
	r.list = []prcommits.Commit{commit("x", "fix: other (DEMO-1)"), commit("b", "fix: two (DEMO-2)")}
	r.more = len(r.diff) - len(r.list)
	three := *w.tasks["u1/DEMO-1"]
	three.ID, three.Key = bson.NewObjectID(), "DEMO-3"
	w.tasks["u1/DEMO-3"] = &three
	w.shared("synchronize", "b")
	assert.False(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-3"), "a commit of a long pull request ties its task")
}

// The count of the comparison is not the one of the pull request: read again.
func TestPRTasks_ACountThatDiffersIsReadAgain(t *testing.T) {
	w, r := sharedWorld(t)
	r.base, r.diff, r.older = sha("e"), []prcommits.Commit{commit("b", "fix: two (DEMO-2)")}, 7
	w.shared("synchronize", "b")
	assert.True(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"))
}

// longer is a pull request of which GitHub lists only the newest commits: they are of
// DEMO-2 and DEMO-3. Its count of the pull request stops at the same number.
func longer(t *testing.T, older int) (*branchWorld, *readAtOnce) {
	t.Helper()
	w, r := sharedWorld(t)
	three := *w.tasks["u1/DEMO-1"]
	three.ID, three.Key = bson.NewObjectID(), "DEMO-3"
	w.tasks["u1/DEMO-3"] = &three
	r.base, r.older = sha("e"), older
	r.diff = []prcommits.Commit{commit("d", "fix: three (DEMO-3)"), commit("b", "fix: two (DEMO-2)")}
	r.list = r.diff
	return w, r
}

func TestPRTasks_ALongerPullRequestUntiesNothing(t *testing.T) {
	for older, open := range map[int]int{0: 0, 1: 1} {
		w, r := longer(t, older)
		w.shared("synchronize", "b")
		assert.False(t, r.behind, "GitHub will not list more")
		assert.Equal(t, open, w.open("DEMO-1"), "%d are not listed: its commit can be one of them", older)
	}
}

func TestPRTasks_ALongerPullRequestTiesItsNewest(t *testing.T) {
	w, r := longer(t, 1)
	w.shared("synchronize", "b")
	assert.Equal(t, 1, w.open("DEMO-3"))
	w.merged(4, "hero/DEMO-2", "b", "c")
	assert.Equal(t, model.PRMerged, w.rec("DEMO-3").PRs[0].State, "its commit is proven to be in it")
	assert.Equal(t, model.PRClosed, w.rec("DEMO-1").PRs[0].State, "nobody knows whether its commit went in")
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-3"].ID)
}

func TestPRTasks_ALongerPullRequestThatMoves(t *testing.T) {
	for name, move := range map[string]func(r *readAtOnce){
		"the base": func(r *readAtOnce) { r.base = sha("0") },
		"the head": func(r *readAtOnce) { r.live = &model.Live{SHA: sha("a"), State: model.PROpen} },
	} {
		t.Run(name, func(t *testing.T) {
			w, r := longer(t, 1)
			r.during = func() { move(r) }
			w.shared("synchronize", "b")
			assert.True(t, r.behind, "read again")
			assert.Equal(t, 1, w.open("DEMO-1"))
			assert.Len(t, w.store, 2, "the third task is not tied")
		})
	}
}
