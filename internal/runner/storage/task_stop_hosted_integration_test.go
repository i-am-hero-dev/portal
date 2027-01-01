//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/temporal"
	temporalmocks "iamhero.dev/internal/runner/temporal/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type offlineGit struct{ service.AppGitHub }

func (offlineGit) CachedToken(context.Context, *ghinstall.Use, string, string, bool) (string, time.Time, error) {
	panic("unexpected token read")
}

func TestHostedStopReconciliation(t *testing.T) {
	db := dockermongo.SharedSession(t, "stop")
	runs := storage.NewRunStorage(db)
	tasks := taskstore.NewMongoStorage(db, zap.NewNop())
	ctx := proto.WithLeaseEpoch(tenant.Set(t.Context(), "tenant"), 3)
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "tenant"}
	git := service.NewDeliveryRuns(runs, nil, nil, nil, nil, offlineGit{}, zap.NewNop())
	const repo = "acme/demo"
	for _, kind := range []string{"reassign", "delete", "done", "expire", "direct"} {
		t.Run(kind, func(t *testing.T) {
			now := utc.Now()
			task := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: rn.TenantID, Key: "DEMO-1", Status: taskmodel.StatusInProgress}
			require.NoError(t, tasks.Create(ctx, task))
			r := &model.Run{ID: bson.NewObjectID(), RunnerID: &rn.ID, TaskID: task.ID, TaskKey: task.Key, TenantID: rn.TenantID, State: model.RunRunning, KeeperSession: true, LeaseEpoch: 3, SessionID: "session", LastBeatAt: &now, CreatedAt: now.Add(-time.Minute), TokenState: model.TokenIssued, Mode: model.ModeAuto, Repos: []string{repo}}
			require.NoError(t, runs.Create(ctx, r))
			id := r.ID.Hex()
			cmds := storage.NewSessionStore(db)
			_, err := cmds.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandOpen, Keeper: "keeper"})
			require.NoError(t, err)
			first, err := cmds.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandNext})
			require.NoError(t, err)
			require.True(t, first.Grant)
			switch kind {
			case "expire":
				expired, e := runs.ExpireKeeper(ctx, r, now.Add(2*model.ReadoptionTimeout))
				require.NoError(t, e)
				require.True(t, expired)
				var doc struct {
					Box struct {
						Items []proto.SessionCommand `bson:"items"`
					} `bson:"sessionCommands"`
				}
				require.NoError(t, db.Collection("agent_runs").FindOne(ctx, bson.M{"_id": r.ID}).Decode(&doc))
				require.Len(t, doc.Box.Items, 1)
				require.Equal(t, proto.CommandUncertain, doc.Box.Items[0].State)
				return
			case "direct":
				_, err = runs.StopHostedTask(ctx, r.TenantID, r.TaskID)
			case "delete":
				err = tasks.SoftDelete(ctx, task.ID)
			case "done":
				task.Status = taskmodel.StatusDone
				err = tasks.Update(ctx, task)
			case "reassign":
				assignee := "alice"
				task.AssigneeID = &assignee
				task.PendingHostedStop = true
				err = tasks.Update(ctx, task)
			}
			require.NoError(t, err)
			// Even before the next Temporal tick, fail closed on the task marker.
			denied := func() {
				_, _, e := git.PushToken(ctx, rn, id, repo)
				require.ErrorContains(t, e, "stopping")
				_, _, e = git.PullToken(ctx, rn, id, repo)
				require.ErrorContains(t, e, "stopping")
				_, e = git.GitOperationToken(ctx, rn, &service.GitOperation{Kind: service.GitPush, RunID: id, Repo: repo})
				require.ErrorContains(t, e, "stopping")
				_, e = git.OpenPR(ctx, rn, id, repo, "hero/DEMO-1", "main")
				require.ErrorContains(t, e, "stopping")
				require.ErrorContains(t, git.Deliver(ctx, rn, id, &model.Delivery{Repo: repo, Branch: "hero/DEMO-1"}), "stopping")
			}
			denied()
			rev := temporalmocks.NewTokenRevoker(t)
			revoke := func() *temporalmocks.TokenRevoker_RevokeRun_Call {
				return rev.EXPECT().RevokeRun(mock.Anything, r.TenantID, id, mock.Anything)
			}
			revoke().Return(errors.New("revoke unavailable")).Once()
			revoke().Return(nil).Once()
			a := temporal.NewActivities(runs, rev)
			runStopCheck(t, a, r) // no error: the next workflow tick must still evaluate deadlines
			rev.AssertNumberOfCalls(t, "RevokeRun", 1)
			failed, err := runs.Get(ctx, r.TenantID, r.ID)
			require.NoError(t, err)
			require.Equal(t, 1, failed.StopFailures)
			runStopCheck(t, a, r)
			denied()
			current, err := runs.Get(ctx, r.TenantID, r.ID)
			require.NoError(t, err)
			require.True(t, current.TaskStop)
			require.Zero(t, current.StopFailures)
			require.Equal(t, model.TokenRevoked, current.TokenState)
			rev.AssertNumberOfCalls(t, "RevokeRun", 2)
			next, err := cmds.Commands(ctx, r, &proto.CommandRequest{Op: proto.CommandNext})
			require.NoError(t, err)
			require.True(t, next.Grant)
			require.Equal(t, proto.CommandInterrupt, next.Command.Kind)
			_, err = runs.UpdateByRunner(ctx, r.TenantID, r.ID, rn.ID, bson.D{{Key: "deliveries", Value: bson.A{}}})
			require.Error(t, err)
		})
	}
}

// runStopCheck runs one check as an activity; it fails the test on an activity error.
func runStopCheck(t *testing.T, a *temporal.Activities, r *model.Run) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(a.Check)
	val, err := env.ExecuteActivity(a.Check, temporal.Input{TenantID: r.TenantID, RunID: r.ID.Hex()})
	require.NoError(t, err)
	var res temporal.CheckResult
	require.NoError(t, val.Get(&res))
}
