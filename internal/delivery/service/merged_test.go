package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

type askedLooks struct {
	tasks []bson.ObjectID
	err   error
}

func (l *askedLooks) Look(_ context.Context, id bson.ObjectID) error {
	l.tasks = append(l.tasks, id)
	return l.err
}

func (w *branchWorld) two() {
	w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	w.pull(delivery.PullRequest{Number: 4, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("b"), BaseBranch: "main"})
}

func (w *branchWorld) merge(number int, branch, merge string) {
	w.pull(delivery.PullRequest{Number: number, Action: "closed", Merged: true, HeadBranch: branch, HeadSHA: sha("a"), MergeSHA: sha(merge), BaseBranch: "main"})
}

// Every merge is looked at, also while another pull request is open: a question may have
// waited for it. So is the end of the last one, when one of them was merged.
func TestService_EveryMergeAsksForALook(t *testing.T) {
	closed := delivery.PullRequest{Number: 4, Action: "closed", HeadBranch: "hero/DEMO-1", HeadSHA: sha("b"), BaseBranch: "main"}
	for name, tc := range map[string]struct {
		events []func(w *branchWorld)
		looks  int
	}{
		"first one, then the other": {[]func(w *branchWorld){
			func(w *branchWorld) { w.merge(3, "hero/DEMO-1", "c") }, func(w *branchWorld) { w.merge(4, "hero/DEMO-1", "d") },
		}, 2},
		"the other way round": {[]func(w *branchWorld){
			func(w *branchWorld) { w.merge(4, "hero/DEMO-1", "d") }, func(w *branchWorld) { w.merge(3, "hero/DEMO-1", "c") },
		}, 2},
		"the last one is closed without a merge": {[]func(w *branchWorld){
			func(w *branchWorld) { w.merge(3, "hero/DEMO-1", "c") }, func(w *branchWorld) { w.pull(closed) },
		}, 2},
		"none is merged": {[]func(w *branchWorld){
			func(w *branchWorld) { w.pull(closed) },
			func(w *branchWorld) {
				w.pull(delivery.PullRequest{Number: 3, Action: "closed", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
			},
		}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w, looks := newBranchWorld(t), &askedLooks{}
			w.svc.SetMergeLooks(looks)
			w.two()
			tc.events[0](w)
			tc.events[1](w)
			require.Len(t, looks.tasks, tc.looks)
			if tc.looks > 0 {
				assert.Equal(t, w.tasks["u1/DEMO-1"].ID, looks.tasks[0])
			}
		})
	}
}

// GitHub sends the event again when the look could not be asked for.
func TestService_ALookThatIsNotAskedFor(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{err: errors.New("no temporal")}
	w.svc.SetMergeLooks(looks)
	pr := delivery.PullRequest{
		Installation: heroInstall, Repo: "acme/app", DefaultBranch: "main", State: "closed", Number: 3, Action: "closed", Merged: true,
		HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), MergeSHA: sha("c"), BaseBranch: "main",
	}
	require.Error(t, w.svc.PullRequest(t.Context(), &pr))
	looks.err = nil
	require.NoError(t, w.svc.PullRequest(t.Context(), &pr))
	assert.Len(t, looks.tasks, 2)
}

func TestService_Deploy_TellsWhenEveryMergeIsLive(t *testing.T) {
	w := newBranchWorld(t)
	var told []time.Time
	var fail error
	w.svc.SetWentLive(func(_ context.Context, id bson.ObjectID, since time.Time) error {
		assert.Equal(t, w.tasks["u1/DEMO-1"].ID, id)
		told = append(told, since)
		return fail
	})
	w.two()
	w.merge(3, "hero/DEMO-1", "c")
	w.deploy(sha("c"))
	assert.Empty(t, told, "another pull request is open")
	w.merge(4, "hero/DEMO-1", "d")
	w.deploy(sha("e"))
	assert.Empty(t, told, "a release without the second merge")

	w.now = w.now.Add(time.Minute)
	fail = errors.New("no temporal")
	in := delivery.Deploy{Env: "production", SHA: sha("f"), Commits: []string{sha("f"), sha("d")}}
	res, err := w.svc.Deploy(tenant.Set(t.Context(), "u1"), in)
	require.NoError(t, err, "the marker counts: iamhero has to know what is on production")
	assert.Equal(t, []string{"DEMO-1"}, res.Unchecked)
	first := w.now

	fail = nil
	assert.Equal(t, []string{"DEMO-1"}, w.deploy(sha("f"), sha("d")))
	assert.Equal(t, []time.Time{first, first}, told, "the same release has one time")
}

// The marker finds a pull request open, or not merged as far as the record knows, and
// does not come again. The look at the settled task finds all that is needed.
func TestService_ADeployBeforeTheLastPullRequestIsSettled(t *testing.T) {
	for name, events := range map[string]func(w *branchWorld){
		"the other one is closed without a merge": func(w *branchWorld) {
			w.two()
			w.merge(3, "hero/DEMO-1", "c")
			w.deploy(sha("c"))
			w.pull(delivery.PullRequest{Number: 4, Action: "closed", HeadBranch: "hero/DEMO-1", HeadSHA: sha("b"), BaseBranch: "main"})
		},
		"push and deploy before the merge is told": func(w *branchWorld) {
			w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
			require.NoError(w.t, w.svc.Push(w.t.Context(), &delivery.Push{
				Installation: heroInstall, Repo: "acme/app", Ref: "refs/heads/main", DefaultBranch: "main", After: sha("c"),
				Commits: []delivery.PushCommit{{SHA: sha("c"), Message: "Do it (DEMO-1)", At: w.now}},
			}))
			w.deploy(sha("c"))
			w.merge(3, "hero/DEMO-1", "c")
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, looks := newBranchWorld(t), &askedLooks{}
			w.svc.SetMergeLooks(looks)
			var told int
			w.svc.SetWentLive(func(context.Context, bson.ObjectID, time.Time) error { told++; return nil })
			events(w)
			assert.Zero(t, told, "the marker could not know")
			require.Contains(t, looks.tasks, w.tasks["u1/DEMO-1"].ID)
			d, err := w.svc.Get(tenant.Set(t.Context(), "u1"), looks.tasks[0])
			require.NoError(t, err)
			since, live := d.MergesLive()
			assert.True(t, live)
			assert.Equal(t, w.now, since)
		})
	}
}

// The looks after the merge may be over when the release comes.
func TestService_Deploy_HasTheTaskLookedAt(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{}
	w.two()
	w.merge(3, "hero/DEMO-1", "c")
	w.svc.SetMergeLooks(looks)
	w.deploy(sha("c"))
	assert.Empty(t, looks.tasks, "another pull request is open")
	w.merge(4, "hero/DEMO-1", "d")
	looks.tasks = nil
	w.deploy(sha("e"))
	assert.Empty(t, looks.tasks, "a release without the second merge")
	_, err := w.svc.Deploy(tenant.Set(t.Context(), "u1"), delivery.Deploy{Env: "staging", SHA: sha("d")})
	require.NoError(t, err)
	assert.Empty(t, looks.tasks, "not production")
	looks.err = errors.New("no temporal")
	w.deploy(sha("d"))
	assert.Equal(t, []bson.ObjectID{w.tasks["u1/DEMO-1"].ID}, looks.tasks, "and the marker counts all the same")
}

// The marker of the application is the last one that comes: the library has none.
func TestService_Deploy_WithTheMergeOfALibrary(t *testing.T) {
	w, looks := newBranchWorld(t), &askedLooks{}
	w.merge(3, "hero/DEMO-1", "c")
	id := w.tasks["u1/DEMO-1"].ID
	rec := w.store["u1"+id.Hex()]
	rec.PRs = append(rec.PRs, model.PR{Repo: "acme/lib", Number: 9, State: model.PRMerged, MergeSHA: sha("9")})
	w.svc.SetMergeLooks(looks)
	var checked []bson.ObjectID // the production checks start: the library is never on production
	w.svc.SetWentLive(func(_ context.Context, task bson.ObjectID, _ time.Time) error {
		checked = append(checked, task)
		return nil
	})
	w.deploy(sha("c"))
	assert.Equal(t, []bson.ObjectID{id}, looks.tasks)
	assert.Equal(t, []bson.ObjectID{id}, checked)
}
