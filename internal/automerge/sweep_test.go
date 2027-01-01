package automerge

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	releasemocks "iamhero.dev/internal/release/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// sweepWorld is the pull request of labelWorld with its ok, and the sweep over it. A look
// that is started runs at once, one time.
type sweepWorld struct {
	*world
	said  *verdictList
	sweep *Sweep
	looks int   // how many were started
	asked int   // of them, for a conflict alone
	fail  error // what a start answers
}

func newSweepWorld(t *testing.T) *sweepWorld {
	t.Helper()
	w := &sweepWorld{world: labelWorld(t), said: newVerdicts(t, "")}
	w.said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
	w.act.Reviews = headGate(t, w.said, nil, w.tasks.task.ID)
	w.recs.rec.PRs = []model.PR{{Repo: "alice/portal", Number: 7, Branch: "hero/HERO-9", State: model.PROpen, HeadSHA: sha1, URL: "https://github.com/alice/portal/pull/7"}}
	open, project := releasemocks.NewDeliveries(t), w.tasks.task.ProjectID
	open.EXPECT().WithOpenPRs(ofTenant("u1"), project).RunAndReturn(func(context.Context, bson.ObjectID) ([]model.Delivery, error) {
		return []model.Delivery{*copyOf(t, w.recs.rec)}, nil
	}).Maybe()
	w.sweep = &Sweep{
		Projects: func(context.Context) ([]ProjectInput, error) {
			return []ProjectInput{{TenantID: "u1", ProjectID: w.tasks.task.ProjectID.Hex()}}, nil
		},
		Records: open, Tasks: w.tasks, Reviews: headGate(t, w.said, nil, w.tasks.task.ID), Start: w,
	}
	return w
}

func (w *sweepWorld) Look(ctx context.Context, req delivery.AutoMergeRequest, _ string) error {
	w.looks++
	if w.fail != nil {
		return w.fail
	}
	_, err := w.act.Run(ctx, Input{TenantID: req.TenantID, TaskID: req.TaskID.Hex(), Repo: req.Repo, PR: req.PR, SHA: req.SHA, Swept: true})
	return err
}

func (w *sweepWorld) LookForConflict(ctx context.Context, req delivery.AutoMergeRequest, _ string) error {
	w.asked++
	_, err := w.act.Run(ctx, Input{TenantID: req.TenantID, TaskID: req.TaskID.Hex(), Repo: req.Repo, PR: req.PR, SHA: req.SHA, Swept: true, ConflictOnly: true})
	return err
}

func (w *sweepWorld) tick(t *testing.T) {
	t.Helper()
	require.NoError(t, w.sweep.Run(t.Context(), SweepInput{}))
}

func (w *sweepWorld) push(t *testing.T, repo string) {
	t.Helper()
	require.NoError(t, w.sweep.Run(t.Context(), SweepInput{TenantID: "u1", ProjectID: w.tasks.task.ProjectID.Hex(), Repo: repo}))
}

func TestSweep_MainMovesOnAfterTheOK(t *testing.T) {
	for name, look := range map[string]func(w *sweepWorld){
		"the next tick":  func(w *sweepWorld) { w.tick(t) },
		"a push to main": func(w *sweepWorld) { w.push(t, "Alice/Portal") },
	} {
		w := newSweepWorld(t)
		w.gh.repo.checks = append(w.gh.repo.checks, Check{Name: "build", Status: "in_progress", AppID: GitHubActionsAppID})
		look(w)
		require.Empty(t, w.tasks.moves, name)
		w.gh.repo.pr.MergeableState = "dirty"
		for range 2 {
			look(w)
		}
		assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves, name)
		require.Len(t, w.tasks.comments, 1, name)
		assert.Contains(t, w.tasks.comments[0], "conflicts with main", name)
	}
}

func TestSweep_NoRunIsAskedForOnce(t *testing.T) {
	w := newSweepWorld(t)
	now := w.clock()
	w.tick(t)
	*now = now.Add(sweepEvery)
	w.tick(t)
	assert.Equal(t, []string{sha1}, w.gh.repo.labelled)
	assert.Equal(t, sha1, w.gh.repo.pr.HeadSHA)
	assert.Equal(t, taskmodel.StatusReview, w.tasks.task.Status)
	assert.Empty(t, w.tasks.moves)
}

func TestSweep_CINeverStarts(t *testing.T) {
	w := newSweepWorld(t)
	now := w.clock()
	for range 6 {
		w.tick(t)
		*now = now.Add(sweepEvery)
	}
	assert.Len(t, w.gh.repo.labelled, 2, "one retry")
	assert.Equal(t, []string{taskmodel.StatusInProgress}, w.tasks.moves)
	require.Len(t, w.tasks.comments, 2, "the notice before the retry, and the end")
	require.Len(t, w.tasks.blockers, 1)
	assert.Contains(t, w.tasks.blockers[0], "ci did not start")
	assert.Equal(t, model.AutoMergeCheckFailed, w.recs.rec.FindAutoMerge("alice/portal", 7, sha1).Outcome, "the orchestrator is told of this one")

	w.gh.repo.checks = append(w.gh.repo.checks, labelRun(ciCheck("build", "success")))
	assert.Equal(t, ActionMerge, w.run(t).Action, "a late run is judged by its own event")
}

func TestSweep_AConflictComesFirst(t *testing.T) {
	for name, more := range map[string][]Check{"red": {ciCheck("build", "failure")}, "no run": nil} {
		w := newSweepWorld(t)
		w.gh.repo.checks, w.gh.repo.pr.MergeableState = append(w.gh.repo.checks, more...), "dirty"
		w.tick(t)
		require.Len(t, w.tasks.comments, 1, name)
		assert.Contains(t, w.tasks.comments[0], "conflicts with main", name)
		assert.Empty(t, w.gh.repo.labelled, name)
	}
}

func TestSweep_WhoIsLookedAt(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(w *sweepWorld)
		looks  int
	}{
		"an ok on the head":           {func(*sweepWorld) {}, 1},
		"no ok":                       {func(w *sweepWorld) { w.said.list = nil }, 0},
		"an ok on another head":       {func(w *sweepWorld) { w.recs.rec.PRs[0].HeadSHA = sha2 }, 0},
		"an ok of the author's model": {func(w *sweepWorld) { w.said.sameModel = codexSession }, 0},
		"a back after the ok":         {func(w *sweepWorld) { w.said.add(taskmodel.ReviewBack, sha1, codexSession, actor.TypeAgent) }, 0},
		"a back without a commit":     {func(w *sweepWorld) { w.said.add(taskmodel.ReviewBack, "", codexSession, actor.TypeAgent) }, 0},
		"in progress":                 {func(w *sweepWorld) { w.tasks.task.Status = taskmodel.StatusInProgress }, 0},
		"on hold":                     {func(w *sweepWorld) { w.tasks.task.PutOnHold() }, 0},
		"merged":                      {func(w *sweepWorld) { w.recs.rec.PRs[0].State = model.PRMerged }, 0},
		"held by the owner": {func(w *sweepWorld) {
			w.recs.rec.PRs[0].Gate = &model.MergeGate{SHA: sha1, BuildKnown: true, At: utc.Now()}
			w.recs.rec.PRs[0].Holds = []model.PRHold{{Reason: "wait", At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}}
		}, 0},
	} {
		w := newSweepWorld(t)
		tc.change(w)
		w.tick(t)
		assert.Equal(t, tc.looks, w.looks, name)
	}
	w := newSweepWorld(t)
	w.push(t, "alice/other")
	assert.Zero(t, w.looks, "main of another repo moved")
	w.push(t, "alice/portal")
	assert.Equal(t, 1, w.looks)
}

// sweepTasks fails for the tasks that have an error here.
type sweepTasks map[bson.ObjectID]error

func (s sweepTasks) Get(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	return &taskmodel.Task{ID: id, Key: "DEMO-1", Status: taskmodel.StatusReview}, s[id]
}

func TestSweep_OneThatFails(t *testing.T) {
	recs, starts, tasks := []model.Delivery{}, &woken{fail: 1}, sweepTasks{}
	for n := 1; n <= 4; n++ {
		id := bson.NewObjectID()
		recs = append(recs, model.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: []model.PR{{Repo: "acme/app", Number: n, Branch: "hero/DEMO-1", State: model.PROpen, HeadSHA: sha1}}})
	}
	tasks[recs[1].TaskID], tasks[recs[2].TaskID] = errors.New("no database"), errx.NotFound("task")
	said := newVerdicts(t, "")
	said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
	good := ProjectInput{TenantID: "alice", ProjectID: bson.NewObjectID().Hex()}
	store := releasemocks.NewDeliveries(t)
	store.EXPECT().WithOpenPRs(ofTenant("alice"), mock.MatchedBy(func(id bson.ObjectID) bool { return id.Hex() == good.ProjectID })).Return(recs, nil).Once()
	s := &Sweep{Records: store, Tasks: tasks, Reviews: headGate(t, said, nil, recs[0].TaskID, recs[1].TaskID, recs[2].TaskID, recs[3].TaskID), Start: starts, Projects: func(context.Context) ([]ProjectInput, error) {
		return []ProjectInput{{TenantID: "alice", ProjectID: "broken"}, good}, nil
	}}
	err := s.Run(t.Context(), SweepInput{})
	require.ErrorContains(t, err, "no temporal")
	require.ErrorContains(t, err, "no database")
	require.ErrorContains(t, err, "broken")
	assert.NotContains(t, err.Error(), "not found", "a deleted task is no error")
	require.Len(t, starts.reqs, 2)
	assert.Equal(t, 4, starts.reqs[1].PR)
	assert.Equal(t, "alice", starts.reqs[1].TenantID)
}

func TestStarter_BaseMoved(t *testing.T) {
	project, on := bson.NewObjectID(), true
	flow := &mocks.Client{}
	var ids []string
	flow.On("ExecuteWorkflow", mock.Anything, mock.Anything, sweepWorkflow, SweepInput{TenantID: "alice", ProjectID: project.Hex(), Repo: "acme/app"}).
		Run(func(a mock.Arguments) {
			o, ok := a.Get(1).(client.StartWorkflowOptions)
			require.True(t, ok)
			ids = append(ids, o.ID)
		}).Return(nil, nil)
	s := NewStarter(flow, "q", func(context.Context, bson.ObjectID) (bool, error) { return on, nil })
	ctx := tenant.Set(t.Context(), "alice")
	for _, sha := range []string{sha1, sha1, sha2} {
		require.NoError(t, s.BaseMoved(ctx, project, "Acme/App", sha))
	}
	require.Len(t, ids, 3)
	assert.Equal(t, ids[0], ids[1], "delivered twice")
	assert.NotEqual(t, ids[1], ids[2], "the next push is not lost in the first")
	on = false
	require.NoError(t, s.BaseMoved(ctx, project, "Acme/App", sha1))
	assert.Len(t, ids, 3, "auto-merge is off")
}

// The wake and every event of the build are lost: the task that the red one sent back is
// not in review, and the sweep still starts the build and records its end.
func TestSweep_FollowsAnUnfinishedBuild(t *testing.T) {
	w := newSweepWorld(t)
	w.tasks.task.Status = taskmodel.StatusInProgress
	w.tick(t)
	require.Zero(t, w.looks, "no build: a task out of review is left alone")

	w.recs.rec.Builds = []model.HandBuild{{ID: bson.NewObjectID(), Repo: "alice/portal", Number: 7, SHA: sha1, At: utc.Now(), State: model.BuildAsked}}
	w.tick(t)

	assert.Equal(t, 1, w.looks)
}
