package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/utc"
)

const numberedSession = "11111111-2222-3333-4444-555555555555"

// toldWorkflows records the state of a run at each signal of its workflow.
type toldWorkflows struct {
	flows  *mocks.Workflows
	states []string
}

func newToldWorkflows(t *testing.T) *toldWorkflows {
	t.Helper()
	w := &toldWorkflows{flows: mocks.NewWorkflows(t)}
	w.flows.EXPECT().Signal(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		w.states = append(w.states, r.State)
		return nil
	}).Maybe()
	return w
}

// reportedRuns is the run service over the runs of a book.
func reportedRuns(t *testing.T, book *runBook, tasks service.Tasks, available service.Availability) (*service.Runs, *toldWorkflows) {
	t.Helper()
	told := newToldWorkflows(t)
	svc, err := service.NewRuns(service.RunConfig{Runs: book.store, Tasks: tasks, Available: available, Workflows: told.flows, Log: zap.NewNop()})
	require.NoError(t, err)
	return svc, told
}

// numbered is a run of a hosted session with the services that its reports meet.
type numbered struct {
	t    *testing.T
	ctx  context.Context
	book *runBook
	svc  *service.Runs
	rn   *model.Runner
	run  *model.Run
	told *toldWorkflows
}

func newNumbered(t *testing.T, mode string) *numbered {
	t.Helper()
	now := utc.Now()
	n := &numbered{t: t, ctx: proto.WithLeaseEpoch(context.Background(), 1), book: newRunBook(t)}
	n.rn = &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	n.run = &model.Run{TaskID: bson.NewObjectID(), TenantID: "alice", Mode: mode, RunnerID: &n.rn.ID, LeaseEpoch: 1, KeeperSession: true, SessionID: numberedSession, LastBeatAt: &now, State: model.RunPreparing}
	n.book.add(n.run)
	n.svc, n.told = reportedRuns(t, n.book, svcmocks.NewTasks(t), svcmocks.NewAvailability(t))
	return n
}

func (n *numbered) report(number int64, state, issue string) *model.Run {
	n.t.Helper()
	got, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), &runner.Report{Number: number, State: state, KeeperSession: true, SessionID: numberedSession, KeeperIssue: issue})
	require.NoError(n.t, err)
	return got
}

func (n *numbered) stored() *model.Run { return deepCopy(n.t, n.book.row(n.run.ID)) }

// A copy of an old report that the hub starts to read only now changes nothing,
// not even the heartbeat, and wakes nobody.
func TestReport_ALateCopyChangesNothing(t *testing.T) {
	n := newNumbered(t, model.ModeHandsOn)
	n.report(10, model.RunRunning, "")
	n.report(11, model.RunWaiting, "")
	before := n.stored()
	for _, number := range []int64{9, 10, 11} {
		got := n.report(number, model.RunRunning, "")
		assert.Equal(t, model.RunWaiting, got.State)
		assert.Equal(t, int64(11), got.LastReport)
	}
	assert.Equal(t, before, n.stored())
	assert.Equal(t, []string{model.RunRunning, model.RunWaiting}, n.told.states)

	n.report(12, model.RunRunning, "")
	assert.Equal(t, model.RunRunning, n.stored().State, "a new one counts")
	n.report(0, model.RunWaiting, "")
	assert.Equal(t, model.RunWaiting, n.stored().State, "a runner without numbers works on")
}

// Copies of the loss of the agent, before and after the newest report, come after
// a person has retried the session.
func TestReport_ALateLossAfterItsRetry(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	n.report(10, model.RunRunning, "")
	n.report(11, model.RunPreparing, model.KeeperLost)
	n.book.retried(n.run.ID)
	require.Empty(t, n.stored().KeeperIssue)
	told := len(n.told.states)

	assert.Empty(t, n.report(11, model.RunPreparing, model.KeeperLost).KeeperIssue)
	n.report(12, model.RunRunning, "")
	assert.Empty(t, n.report(11, model.RunPreparing, model.KeeperLost).KeeperIssue)
	assert.Empty(t, n.stored().KeeperIssue)
	assert.Len(t, n.told.states, told)
}

// The report and its copy, or the next report, are judged at the same time.
func TestReport_NumbersThatOverlap(t *testing.T) {
	for name, tc := range map[string]struct {
		number int64 // of the one that is stored while 11 "running" is judged
		state  string
		want   string
	}{
		"its copy":     {11, model.RunRunning, model.RunRunning},
		"a newer one":  {12, model.RunWaiting, model.RunWaiting},
		"an older one": {10, model.RunWaiting, model.RunRunning},
	} {
		t.Run(name, func(t *testing.T) {
			n := newNumbered(t, model.ModeHandsOn)
			n.book.afterRead = func() { n.report(tc.number, tc.state, "") }
			assert.Equal(t, tc.want, n.report(11, model.RunRunning, "").State)
			got := n.stored()
			assert.Equal(t, tc.want, got.State)
			assert.Equal(t, max(tc.number, 11), got.LastReport)
			assert.Equal(t, tc.want, n.told.states[len(n.told.states)-1])
		})
	}
}

// The answer to the last report of a session is lost. Its copy hears that the run
// is over, although the report itself ended the runner's lease.
func TestReport_ACopyOfTheEnd(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	n.report(10, model.RunRunning, "")
	n.report(11, model.RunExited, "")
	end := &runner.Report{Number: 12, State: model.RunCleaned, SessionID: numberedSession, Folder: "/work/demo"}
	for range 2 {
		got, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), end)
		require.NoError(t, err)
		assert.Equal(t, model.RunCleaned, got.State)
	}
	assert.Equal(t, []string{model.RunRunning, model.RunExited, model.RunCleaned}, n.told.states)
}

// The machine slept between a report and its copy, and the lease is over: the
// copy does not tell the runner that it still holds the run.
func TestReport_ACopyWithoutItsLease(t *testing.T) {
	n := newNumbered(t, model.ModeAuto)
	n.report(10, model.RunRunning, "")
	old := utc.Now().Add(-2 * model.ReadoptionTimeout)
	n.book.row(n.run.ID).LastBeatAt = &old
	_, err := n.svc.Report(n.ctx, n.rn, n.run.ID.Hex(), &runner.Report{Number: 10, State: model.RunRunning, KeeperSession: true, SessionID: numberedSession})
	require.ErrorIs(t, err, runner.ErrStaleEpoch)
}
