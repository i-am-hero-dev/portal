package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/mocks"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/service"
	runmodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

const (
	alice = "alice"
	shop  = "acme/shop"
)

var (
	noon    = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	project = bson.ObjectID{1}
	machine = bson.ObjectID{2}

	anyCtx = mock.Anything
	// ofAlice: activities and the sweep have no session, so the service has to scope the
	// task and budget writes itself.
	ofAlice = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == alice })
)

// rig is the service on mocks. Every storage call of a test is an expectation of its own,
// made by the steps in steps_test.go and handover_steps_test.go.
type rig struct {
	t      *testing.T
	ctx    context.Context
	svc    *service.Service
	lanes  *mocks.Lanes
	tasks  *mocks.Tasks
	runs   *mocks.Runs
	budget *mocks.Budget
	own    *mocks.Own
	prs    *mocks.PullRequests
	now    time.Time
	task   bson.ObjectID
	run    bson.ObjectID // the run of a lane that is there before the test starts
	// build runs inside Build (a sweep that comes meanwhile); buildErr fails it.
	build    func()
	buildErr error
	watched  int
	overs    int // the runs this package ended and told the runner service of
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, ctx: tenant.Set(t.Context(), alice), now: noon, task: bson.NewObjectID(), run: bson.NewObjectID(),
		lanes: mocks.NewLanes(t), tasks: mocks.NewTasks(t), runs: mocks.NewRuns(t), budget: mocks.NewBudget(t),
		own: mocks.NewOwn(t), prs: mocks.NewPullRequests(t)}
	svc, err := service.New(service.Config{
		Lanes: r.lanes, Tasks: r.tasks, Runs: r.runs, Budget: r.budget, Own: r.own, PRs: r.prs, Logger: zap.NewNop(),
		Over: func(context.Context, *runmodel.Run) { r.overs++ },
		Build: func(context.Context, *model.Lane) (*runmodel.Run, error) {
			if f := r.build; f != nil {
				r.build = nil
				f()
			}
			return &runmodel.Run{Mode: runmodel.ModeAuto, CreatedAt: noon}, r.buildErr
		},
		Watch: func(context.Context, string, bson.ObjectID) error { r.watched++; return nil },
	})
	require.NoError(t, err)
	svc.SetTimeFn(func() time.Time { return r.now })
	r.svc = svc
	return r
}

func (r *rig) ask(head string) service.Ask {
	return service.Ask{TenantID: alice, Repo: "Acme/Shop", PR: 7, Head: head, TaskID: r.task, TaskKey: "DEMO-1", ProjectID: project}
}

// lane is the stored lane of pull request 7 for r.run, at head h1.
func (r *rig) lane(phase string) *model.Lane {
	return &model.Lane{TenantID: alice, Repo: shop, PR: 7, Day: model.DayOf(noon), Count: 1, RunID: r.run, TaskID: r.task,
		TaskKey: "DEMO-1", ProjectID: project, Head: "h1", Phase: phase, At: noon, Deadline: noon.Add(model.Timeout)}
}

// review is the task in review, free for a run.
func (r *rig) review() *taskmodel.Task {
	return &taskmodel.Task{ID: r.task, TenantID: alice, Status: taskmodel.StatusReview}
}

// claimed is the task while a session has it.
func (r *rig) claimed() *taskmodel.Task {
	t := r.review()
	t.Claim = &taskmodel.Claim{ActorID: "session-1", ClaimedAt: r.now, ExpiresAt: r.now.Add(time.Hour)}
	return t
}

func (r *rig) held() *taskmodel.Task {
	t := r.review()
	t.HeldBy = &taskmodel.HeldReason{Kind: "manual"}
	return t
}

// stored is the run of the lane l in a state. A prepared or ended one had the lease of
// machine at epoch 1; a queued one, and one that failed before a runner took it, had none.
func (r *rig) stored(l *model.Lane, state string) *runmodel.Run {
	run := &runmodel.Run{ID: l.RunID, TenantID: alice, TaskID: r.task, State: state, Live: runmodel.IsLive(state), Pipeline: runmodel.RepairPipeline,
		Repair: &runmodel.RepairRun{Repo: shop, PR: 7, Branch: "hero/DEMO-1", Head: "h1"}}
	if state == runmodel.RunPreparing || state == runmodel.RunCleaned {
		run.RunnerID, run.LeaseEpoch = &machine, 1
	}
	return run
}

// leased is what run is once holder took it at epoch.
func leased(run *runmodel.Run, holder bson.ObjectID, epoch int64) *runmodel.Run {
	c := *run
	c.State, c.Live, c.RunnerID, c.LeaseEpoch = runmodel.RunPreparing, true, &holder, epoch
	return &c
}

// at is what the pull request is: in conflict and approved at head.
func at(head string) repair.Now { return repair.Now{Head: head, Conflict: true, Approved: true} }
