package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/internal/prtasks"
)

// Nobody was told that the pull request was closed without a merge: a start finds out,
// for the task of the branch and for the one of the commit.
func TestPRTasks_ALostCloseIsFoundByAStart(t *testing.T) {
	w, r := sharedWorld(t)
	w.merge(3, "hero/DEMO-1", "e")
	w.merge(5, "hero/DEMO-2", "f")
	r.looks.tasks = nil
	r.live = &model.Live{SHA: sha("b"), State: model.PRClosed}
	require.NoError(t, w.svc.UntieStray(t.Context()))
	for _, key := range []string{"DEMO-1", "DEMO-2"} {
		assert.Zero(t, w.open(key), key)
		assert.Contains(t, r.looks.tasks, w.tasks["u1/"+key].ID, key)
	}
}

// The list is not the one of the head: no task is tied or untied by it.
func TestPRTasks_AListOfAnotherHead(t *testing.T) {
	one, two := commit("a", "fix: one (DEMO-1)"), commit("b", "fix: two (DEMO-2)")
	fresh := prcommits.Commit{SHA: sha("d"), Message: "fix: two (DEMO-2)", Parents: []string{sha("0")}}
	for name, tt := range map[string]struct {
		head string
		list []prcommits.Commit
	}{
		"rewound to an ancestor, the list has the old end": {"b", []prcommits.Commit{two, one}},
		"a page of the old branch and one of the new":      {"d", []prcommits.Commit{one, {SHA: sha("b"), Parents: []string{sha("a")}}, fresh}},
	} {
		t.Run(name, func(t *testing.T) {
			w, looks := newBranchWorld(t), &askedLooks{}
			r := &readAtOnce{w: w, looks: looks, list: tt.list}
			w.svc.SetPRTasks(r)
			w.shared("synchronize", tt.head)
			assert.True(t, r.behind, "read again")
			assert.Len(t, w.store, 1, "the first task is not tied")
		})
	}
	w, r := sharedWorld(t)
	r.list = []prcommits.Commit{{SHA: sha("b"), Parents: []string{sha("9")}}, fresh}
	w.shared("synchronize", "d")
	assert.True(t, r.behind)
	assert.Equal(t, 1, w.open("DEMO-1"), "nor untied")
}

// long is a list that GitHub cut off before the head, and the history of the head.
func long(first string) (list, past []prcommits.Commit) {
	parent := sha("0")
	for i := range prcommits.MaxListed + 1 {
		c := prcommits.Commit{SHA: fmt.Sprintf("%040d", i+1), Message: "x", Parents: []string{parent}}
		if i == 0 {
			c.Message = first
		}
		parent, list = c.SHA, append(list, c)
	}
	list[len(list)-1].SHA = sha("d")
	past = append([]prcommits.Commit{{SHA: sha("0"), Message: "of the main branch (DEMO-1)"}}, list...)
	return list[:prcommits.MaxListed], past
}

func TestPRTasks_ACutListAndTheEnd(t *testing.T) {
	merged, closed := model.PRMerged, model.PRClosed
	for name, tt := range map[string]struct {
		first, live, state string
	}{
		"its commit is in it, merged":     {"fix: one (DEMO-1)", merged, merged},
		"its commit is in it, closed":     {"fix: one (DEMO-1)", closed, closed},
		"its commit is not found, merged": {"x", merged, closed},
		"its commit is not found, closed": {"x", closed, closed},
	} {
		t.Run(name, func(t *testing.T) {
			w, r := sharedWorld(t)
			r.list, r.past = long(tt.first)
			r.more = 1
			w.shared("synchronize", "d")
			assert.Equal(t, 1, w.open("DEMO-1"), "not untied by a list that is cut off")
			r.live = &model.Live{SHA: sha("d"), State: tt.live}
			require.NoError(t, w.svc.UntieStray(t.Context()))
			assert.Equal(t, tt.state, w.rec("DEMO-1").PRs[0].State, "merged only when its commit is proven to be in it")
		})
	}
}

func TestPRTasks_AMergeAfterTheAccessWasLost(t *testing.T) {
	w, r := sharedWorld(t)
	w.merge(3, "hero/DEMO-1", "e")
	r.looks.tasks, r.err = nil, delivery.ErrNoAccess
	pr := delivery.PullRequest{
		Installation: heroInstall, Repo: "acme/app", DefaultBranch: "main", BaseBranch: "main", Number: 4, Action: "closed", State: "closed",
		Merged: true, HeadBranch: "hero/DEMO-2", HeadSHA: sha("b"), MergeSHA: sha("c"),
	}
	require.Error(t, w.svc.PullRequest(t.Context(), &pr))
	assert.Zero(t, w.open("DEMO-1"))
	assert.Equal(t, model.PRClosed, w.rec("DEMO-1").FindPR("acme/app", 4).State, "nobody knows whether its commit went in")
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
}

// The merge was told, but the read of the commits never came to an end: a start goes on.
func TestPRTasks_AStartProvesWhatIsLeft(t *testing.T) {
	w, r := sharedWorld(t)
	w.svc.SetPRTasks(later{r})
	w.merged(4, "hero/DEMO-2", "b", "c")
	assert.Equal(t, model.PRClosed, w.rec("DEMO-1").PRs[0].State)
	w.svc.SetPRTasks(r)
	r.live = &model.Live{SHA: sha("b"), State: model.PRMerged}
	require.NoError(t, w.svc.UntieStray(t.Context()))
	assert.Equal(t, model.PRMerged, w.rec("DEMO-1").PRs[0].State)
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
	assert.Equal(t, []string{sha("a"), sha("b")}, w.rec("DEMO-2").PRs[0].Commits, "also for the task of the branch")
}

// The task has a merge of its own too: it is looked at only when the list is read.
func TestPRTasks_NoLookBeforeTheProof(t *testing.T) {
	w, r := sharedWorld(t)
	w.merge(3, "hero/DEMO-1", "e")
	r.looks.tasks = nil
	list := r.list
	r.list = nil // behind
	w.merged(4, "hero/DEMO-2", "b", "c")
	assert.True(t, r.behind)
	assert.NotContains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
	r.list = list
	w.merged(4, "hero/DEMO-2", "b", "c")
	assert.Contains(t, r.looks.tasks, w.tasks["u1/DEMO-1"].ID)
}

// dropping takes a pull request out of the records right after they were read.
type dropping struct{ memStore }

func (s dropping) WithPR(ctx context.Context, projectID bson.ObjectID, number int) ([]model.Delivery, error) {
	recs, err := s.memStore.WithPR(ctx, projectID, number)
	for _, d := range s.memStore {
		d.Drop(func(p *model.PR) bool { return p.Number == number })
	}
	return recs, err
}

func TestPRTasks_TheTieGoesAwayMeanwhile(t *testing.T) {
	w, r := sharedWorld(t)
	r.live = &model.Live{SHA: sha("b"), State: model.PRClosed}
	r.list = nil // behind: only the end of it is recorded
	a := &prtasks.Activity{GitHub: r, Pulls: r, Records: dropping{w.store}, Tasks: w.tasks, Merged: r.looks}
	in := prtasks.Input{TenantID: "u1", ProjectID: w.rec("DEMO-1").ProjectID, ProjectKey: "DEMO", PR: *w.rec("DEMO-2").FindPR("acme/app", 4)}
	got, err := a.Run(t.Context(), in)
	require.NoError(t, err)
	assert.True(t, got.Behind)
	assert.Empty(t, r.looks.tasks)
}
