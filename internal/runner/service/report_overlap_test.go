package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/utc"
)

// The answer to a "running" is lost, so the runner sends it again and goes on to
// the end while the hub still works on the first one. The first one changes nothing.
func TestReport_OverlappingReports(t *testing.T) {
	ctx, now, lost := context.Background(), utc.Now(), -1
	for name, tc := range map[string]struct {
		start string
		later []runner.Report
		want  string
		told  []string
	}{
		"exited":                      {model.RunPreparing, []runner.Report{{State: model.RunRunning}, {State: model.RunExited, ExitCode: &lost}}, model.RunExited, []string{model.RunRunning, model.RunExited}},
		"exited, the run was running": {model.RunRunning, []runner.Report{{State: model.RunRunning}, {State: model.RunExited, ExitCode: &lost}}, model.RunExited, []string{model.RunExited}},
		"waiting":                     {model.RunPreparing, []runner.Report{{State: model.RunRunning}, {State: model.RunWaiting}}, model.RunWaiting, []string{model.RunRunning, model.RunWaiting}},
		"waiting again":               {model.RunWaiting, []runner.Report{{State: model.RunRunning}, {State: model.RunWaiting}}, model.RunWaiting, []string{model.RunRunning, model.RunWaiting}},
		"only sent again":             {model.RunPreparing, []runner.Report{{State: model.RunRunning}}, model.RunRunning, []string{model.RunRunning}},
	} {
		t.Run(name, func(t *testing.T) {
			book := newRunBook(t)
			svc, told := reportedRuns(t, book, svcmocks.NewTasks(t), svcmocks.NewAvailability(t))
			rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
			r := &model.Run{TaskID: bson.NewObjectID(), TenantID: "alice", Mode: model.ModeHandsOn, RunnerID: &rn.ID, LastBeatAt: &now, State: tc.start}
			book.add(r)
			book.afterRead = func() {
				for i := range tc.later {
					_, laterErr := svc.Report(ctx, rn, r.ID.Hex(), &tc.later[i])
					require.NoError(t, laterErr)
				}
			}
			got, err := svc.Report(ctx, rn, r.ID.Hex(), &runner.Report{State: model.RunRunning})
			require.NoError(t, err)
			assert.Equal(t, tc.want, got.State, "the late report hears where the run is")
			assert.Equal(t, tc.want, book.row(r.ID).State)
			assert.Equal(t, tc.told, told.states, "each change wakes the workflow once")
		})
	}
}

// Two reports that the agent is lost overlap: the loss is noted and told once, and
// the first reason stays.
func TestReport_OverlappingLoss(t *testing.T) {
	ctx := proto.WithLeaseEpoch(context.Background(), 1)
	n := newNumbered(t, model.ModeHandsOn)
	n.report(0, model.RunRunning, "")
	told := len(n.told.states)
	n.book.afterRead = func() { n.report(0, model.RunPreparing, model.KeeperBlocked) }
	got, err := n.svc.Report(ctx, n.rn, n.run.ID.Hex(), &runner.Report{State: model.RunPreparing, KeeperSession: true, SessionID: numberedSession, KeeperIssue: model.KeeperLost})
	require.NoError(t, err)
	assert.Equal(t, model.KeeperBlocked, got.KeeperIssue)
	assert.Len(t, n.told.states, told+1)
}

// A report that the agent is lost is still being judged when a person retries the
// session and the agent is back. The late report does not take the agent away again.
func TestReport_LossOverlapsItsRetry(t *testing.T) {
	n := newNumbered(t, model.ModeHandsOn)
	n.report(0, model.RunRunning, "")
	told := len(n.told.states)
	n.book.afterRead = func() {
		n.report(0, model.RunPreparing, model.KeeperLost)
		n.book.retried(n.run.ID)
	}
	got := n.report(0, model.RunPreparing, model.KeeperLost)
	assert.Empty(t, got.KeeperIssue)
	stored := n.stored()
	assert.Empty(t, stored.KeeperIssue)
	assert.Equal(t, 1, stored.KeeperRetries)
	assert.Len(t, n.told.states, told+1)
}
