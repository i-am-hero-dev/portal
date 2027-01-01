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
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/automerge/mocks/stores"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/temporaltest"
)

type woken struct {
	reqs []delivery.AutoMergeRequest
	fail int // the PR that cannot be started
}

func (w *woken) Again(_ context.Context, req delivery.AutoMergeRequest) error {
	w.reqs = append(w.reqs, req)
	if req.PR == w.fail {
		return errors.New("no temporal")
	}
	return nil
}

func TestWaker_StartsOnlyPRsThatWaitForTheTierFile(t *testing.T) {
	file, task, pid := tasktier.FileWaitPrefix+": x", bson.NewObjectID(), bson.NewObjectID()
	recs := []model.Delivery{{TaskID: task, AutoMerges: []model.AutoMerge{
		{Repo: "acme/app", Number: 1, SHA: sha1, Outcome: model.AutoMergeWaiting, Reason: file},
		{Repo: "acme/app", Number: 2, SHA: sha1, Outcome: model.AutoMergeWaiting, Reason: tasktier.WaitPrefix + ": another PR"},
		{Repo: "acme/app", Number: 3, SHA: sha1, Outcome: model.AutoMergeNotMerged, Reason: file},
		{Repo: "acme/web", Number: 4, SHA: sha2, Outcome: model.AutoMergeWaiting, Reason: file},
	}}}
	bob, records := bson.NewObjectID(), stores.NewWaitingRecords(t)
	records.EXPECT().WaitingAutoMerges(ofTenant("alice"), pid, tasktier.FileWaitPrefix).Return(recs, nil).Once()
	records.EXPECT().WaitingAutoMerges(ofTenant("bob"), bob, tasktier.FileWaitPrefix).Return(nil, errors.New("no database")).Once()
	start := &woken{fail: 1}
	err := (&Waker{Records: records, Start: start}).Wake(context.Background(), []tasktier.RepoUse{
		{TenantID: "bob", ProjectID: bob}, {TenantID: "alice", ProjectID: pid},
	})
	require.ErrorContains(t, err, "no database")
	require.ErrorContains(t, err, "no temporal")
	assert.Equal(t, []delivery.AutoMergeRequest{
		{TenantID: "alice", ProjectID: pid, TaskID: task, Repo: "acme/app", PR: 1, SHA: sha1},
		{TenantID: "alice", ProjectID: pid, TaskID: task, Repo: "acme/web", PR: 4, SHA: sha2},
	}, start.reqs, "a failure stops none of the others")
}

func TestStarter_AgainSignalsTheRunningWorkflow(t *testing.T) {
	tc := &mocks.Client{}
	req := delivery.AutoMergeRequest{TenantID: "u1", ProjectID: bson.NewObjectID(), TaskID: bson.NewObjectID(), Repo: "a/b", PR: 7, SHA: sha1}
	off := NewStarter(tc, "q", func(context.Context, bson.ObjectID) (bool, error) { return false, nil })
	require.NoError(t, off.Again(context.Background(), req))
	tc.AssertNotCalled(t, "SignalWithStartWorkflow")

	id := "automerge-" + req.TaskID.Hex() + "-7-" + sha1
	tc.On("SignalWithStartWorkflow", mock.Anything, id, lookSignal, nil, mock.MatchedBy(func(o client.StartWorkflowOptions) bool {
		return o.ID == id && o.TaskQueue == "q"
	}), WorkflowName, mock.Anything).Return(&mocks.WorkflowRun{}, nil).Once()
	on := NewStarter(tc, "q", func(context.Context, bson.ObjectID) (bool, error) { return true, nil })
	require.NoError(t, on.Again(context.Background(), req))
	tc.AssertExpectations(t)
}

// A signal ends the wait at once, and one that comes during the last look is
// not lost.
func TestWorkflow_SignalCausesAnotherLook(t *testing.T) {
	for name, during := range map[string]int{"between two looks": 0, "during the last look": waitTries} {
		t.Run(name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
			env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
			signalled, calls := false, 0
			signal := func() {
				signalled = true
				env.SignalWorkflow(lookSignal, nil)
			}
			env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
				calls++
				if signalled {
					return Result{Action: ActionMerge}, nil
				}
				if calls == during {
					signal()
				}
				return Result{Action: ActionWait, Reason: "checks are running"}, nil
			})
			if during == 0 {
				env.RegisterDelayedCallback(signal, waitEvery/4)
			}
			from := env.Now()
			env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
			require.NoError(t, env.GetWorkflowError())
			var res Result
			require.NoError(t, env.GetWorkflowResult(&res))
			assert.Equal(t, ActionMerge, res.Action)
			if during == 0 {
				assert.Equal(t, 2, calls)
				assert.Less(t, env.Now().Sub(from), waitEvery)
			} else {
				assert.Equal(t, waitTries+1, calls)
			}
		})
	}
}

// CI waits do not use up the looks of a file wait: it lasts until it is overdue
// and then goes on slowly. A PR woken by another one waits for the file too.
func TestWorkflow_FileWaitHasItsOwnLooks(t *testing.T) {
	run := func(judge func(in Input, at time.Duration) Result) {
		t.Helper()
		env := temporaltest.NewEnv()
		env.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
		env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil }, activityOptions())
		from := env.Now()
		env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(_ context.Context, in Input) (Result, error) {
			return judge(in, env.Now().Sub(from)), nil
		})
		env.ExecuteWorkflow(WorkflowName, Input{PR: 7})
		require.NoError(t, env.GetWorkflowError())
	}
	file := Result{Action: ActionWait, Reason: tasktier.FileWaitPrefix + ": x"}

	var looks []time.Duration
	run(func(_ Input, at time.Duration) Result {
		if at < (waitTries-1)*waitEvery {
			return Result{Action: ActionWait, Reason: "checks are running"}
		}
		looks = append(looks, at-(waitTries-1)*waitEvery)
		return file
	})
	require.Len(t, looks, 1+fileWaitSleeps+tierWaitSleeps)
	assert.Equal(t, time.Minute, looks[fileWaitSleeps].Round(time.Second), "past the time after which the wait is said")
	assert.Equal(t, time.Minute+time.Hour, looks[len(looks)-1].Round(time.Second))

	again := 0
	run(func(in Input, _ time.Duration) Result {
		if in.PR == 7 {
			return Result{Action: ActionMerge, Again: []Input{{PR: 3}}}
		}
		if again++; again == 1 {
			return file
		}
		return Result{Action: ActionMerge}
	})
	assert.Equal(t, 2, again)
}

func (w *woken) Look(ctx context.Context, req delivery.AutoMergeRequest, _ string) error {
	return w.Again(ctx, req)
}

func (w *woken) LookForConflict(ctx context.Context, req delivery.AutoMergeRequest, _ string) error {
	return w.Again(ctx, req)
}
