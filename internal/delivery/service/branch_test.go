package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// branchWorld is a project with DEMO-1 and DEMO-2 and one repo.
type branchWorld struct {
	t     *testing.T
	svc   *Service
	store memStore
	tasks tasks
	now   time.Time
	heads map[string]string // of the branches, by name
}

func newBranchWorld(t *testing.T) *branchWorld {
	t.Helper()
	proj := bson.NewObjectID()
	w := &branchWorld{t: t, store: memStore{}, now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), tasks: tasks{}, heads: map[string]string{}}
	for _, k := range []string{"DEMO-1", "DEMO-2"} {
		w.tasks["u1/"+k] = &taskmodel.Task{ID: bson.NewObjectID(), Key: k, ProjectID: proj}
	}
	var err error
	w.svc, err = New(Config{
		Storage: w.store, Logger: zap.NewNop(), Installs: installs{heroInstall: {"u1"}}, Tasks: w.tasks, Clock: func() time.Time { return w.now },
		Routes: routes{{TenantID: "u1", ProjectID: proj, ProjectKey: "DEMO", Kind: eventmodel.RouteGitRemote, Pattern: "github.com/acme/app"}},
	})
	require.NoError(t, err)
	return w
}

func (w *branchWorld) push(branch string, commits ...delivery.PushCommit) {
	w.t.Helper()
	for i := range commits {
		commits[i].At = w.now
	}
	w.pushAsMade(branch, commits...)
}

// pushAsMade is push that keeps the times of the commits.
func (w *branchWorld) pushAsMade(branch string, commits ...delivery.PushCommit) {
	w.t.Helper()
	w.pushAfter(w.heads[branch], branch, commits...)
	w.heads[branch] = commits[len(commits)-1].SHA
}

// pushAfter is a push that may be told out of order: before is the head that the
// branch had.
func (w *branchWorld) pushAfter(before, branch string, commits ...delivery.PushCommit) {
	w.t.Helper()
	w.send(&delivery.Push{Before: before, Ref: "refs/heads/" + branch, Commits: commits})
}

func (w *branchWorld) send(p *delivery.Push) {
	w.t.Helper()
	p.Installation, p.Repo, p.DefaultBranch, p.After = heroInstall, "acme/app", "main", p.Commits[len(p.Commits)-1].SHA
	require.NoError(w.t, w.svc.Push(context.Background(), p))
}

func (w *branchWorld) pull(pr delivery.PullRequest) { //nolint:gocritic // a test value
	w.t.Helper()
	pr.Installation, pr.Repo, pr.DefaultBranch = heroInstall, "acme/app", "main"
	if pr.State = "open"; pr.Merged || pr.Action == "closed" {
		pr.State = "closed"
	}
	require.NoError(w.t, w.svc.PullRequest(context.Background(), &pr))
}

func (w *branchWorld) deploy(commits ...string) []string {
	w.t.Helper()
	w.now = w.now.Add(time.Minute)
	res, err := w.svc.Deploy(tenant.Set(context.Background(), "u1"), delivery.Deploy{Env: "production", SHA: commits[0], Commits: commits})
	require.NoError(w.t, err)
	return res.Tasks
}

func (w *branchWorld) rec(key string) *model.Delivery {
	w.t.Helper()
	d, err := w.store.Find(tenant.Set(context.Background(), "u1"), w.tasks["u1/"+key].ID)
	require.NoError(w.t, err)
	return d
}

func isLive(d *model.Delivery, sha string) bool {
	yes, _ := d.CommitLive(sha)
	return yes
}

// Main is merged into the task's branch: the work of others that comes along is
// not the task's, and its deploy does not mark the task.
func TestService_Push_MainMergedIntoTheBranch(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.push("main", delivery.PushCommit{SHA: sha("b"), Message: "fix: other (DEMO-2)"}, delivery.PushCommit{SHA: sha("c"), Message: "chore: no key"})
	w.push("hero/DEMO-1",
		delivery.PushCommit{SHA: sha("b"), Message: "fix: other (DEMO-2)", Known: true},
		delivery.PushCommit{SHA: sha("c"), Message: "chore: no key", Known: true},
		delivery.PushCommit{SHA: sha("d"), Message: "Merge main"})

	d := w.rec("DEMO-1")
	require.Len(t, d.Commits, 2)
	assert.Equal(t, []string{sha("a"), sha("d")}, []string{d.Commits[0].SHA, d.Commits[1].SHA})
	w.pull(delivery.PullRequest{Number: 3, Action: "synchronize", HeadBranch: "hero/DEMO-1", HeadSHA: sha("d"), BaseBranch: "main"})

	assert.Equal(t, []string{"DEMO-2"}, w.deploy(sha("c"), sha("b")))
	assert.Equal(t, model.StagePR, w.rec("DEMO-1").Stage())
	assert.True(t, w.rec("DEMO-2").Live())
}

// A record that got a commit of others before it was left out is not marked by
// their release either, nor taken back by their rollback.
func TestService_Deploy_BranchCommitDoesNotCount(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	assert.Empty(t, w.deploy(sha("a")))

	w.push("main", delivery.PushCommit{SHA: sha("b"), Message: "fix: x (DEMO-1)"})
	assert.Equal(t, []string{"DEMO-1"}, w.deploy(sha("b")))
	res, err := w.svc.Rollback(tenant.Set(context.Background(), "u1"), delivery.Rollback{Env: "production", Commits: []string{sha("a")}})
	require.NoError(t, err)
	assert.Empty(t, res.RolledBack)
	assert.True(t, w.rec("DEMO-1").Live())
}

// A branch that is pushed to main as it is: its commits need not name the task.
func TestService_Push_BranchCommitsReachMain(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.push("main", delivery.PushCommit{SHA: sha("a"), Message: "wip", Known: true})
	assert.Equal(t, model.StageMerged, w.rec("DEMO-1").Stage())
	assert.Equal(t, []string{"DEMO-1"}, w.deploy(sha("a")))
}

// A pull request into another branch is not on main. Its merge commit gets there
// with that branch.
func TestService_PullRequest_MergedIntoAnotherBranch(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	w.pull(delivery.PullRequest{Number: 3, Action: "closed", Merged: true, HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "hero/DEMO-2", MergeSHA: sha("b")})
	assert.Equal(t, model.StageBranch, w.rec("DEMO-1").Stage())
	assert.Empty(t, w.deploy(sha("b")))

	w.push("main", delivery.PushCommit{SHA: sha("b"), Message: "merge", Known: true})
	assert.Equal(t, model.StageMerged, w.rec("DEMO-1").Stage())
	assert.Equal(t, []string{"DEMO-1"}, w.deploy(sha("b")))
	assert.True(t, isLive(w.rec("DEMO-1"), sha("a")))
}

// Every commit of the branch is live with the squash commit; one that was pushed
// to the branch after the merge is not, whatever happens to the pull request.
func TestService_CommitsOfAMergedBranchAreLive(t *testing.T) {
	w := newBranchWorld(t)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "one"}, delivery.PushCommit{SHA: sha("b"), Message: "two"})
	merged := delivery.PullRequest{Number: 3, Action: "closed", Merged: true, HeadBranch: "hero/DEMO-1", HeadSHA: sha("b"), BaseBranch: "main", MergeSHA: sha("c")}
	w.pull(merged)
	assert.False(t, isLive(w.rec("DEMO-1"), sha("a")), "merged, not deployed")
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("d"), Message: "three"})
	w.now = w.now.Add(time.Hour)
	merged.Action = "labeled"
	w.pull(merged)

	assert.Equal(t, []string{"DEMO-1"}, w.deploy(sha("c")))
	d := w.rec("DEMO-1")
	for c, want := range map[string]bool{"a": true, "b": true, "c": true, "d": false} {
		assert.Equal(t, want, isLive(d, sha(c)), c)
	}

	w.pull(delivery.PullRequest{Number: 4, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("d"), BaseBranch: "main"})
	d = w.rec("DEMO-1")
	assert.Equal(t, model.StageDeployed, d.Stage())
	require.NotNil(t, d.OpenPR(), "the second one shows next to the merged one")
	assert.Equal(t, 4, d.OpenPR().Number)
}

// staleOnce is a store in which somebody else saves the record between the read
// and the save of the first writer.
type staleOnce struct {
	memStore
	other func()
}

func (s *staleOnce) Save(ctx context.Context, d *model.Delivery) error {
	if other := s.other; other != nil {
		s.other = nil
		other()
		return delivery.ErrStale
	}
	return s.memStore.Save(ctx, d)
}

func TestService_Push_StartsOverWhenTheRecordChanged(t *testing.T) {
	w := newBranchWorld(t)
	st := &staleOnce{memStore: w.store}
	w.svc.cfg.Storage = st
	st.other = func() {
		w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	}
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "wip"})
	d := w.rec("DEMO-1")
	assert.Len(t, d.PRs, 1)
	assert.Len(t, d.Commits, 1)
}
