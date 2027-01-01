package prtasks

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	commonpb "go.temporal.io/api/common/v1"
	enumspb "go.temporal.io/api/enums/v1"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/converter"
	temporalmocks "go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// signals sends one signal per head, a second after the start and then each second.
func signals(callback bool, heads ...string) func(env *testsuite.TestWorkflowEnvironment) {
	return func(env *testsuite.TestWorkflowEnvironment) {
		for i, head := range heads {
			in := Input{PR: model.PR{Number: 7, HeadSHA: head}, Callback: callback}
			env.RegisterDelayedCallback(func() { env.SignalWorkflow(readSignal, in) }, time.Duration(i+1)*time.Second)
		}
	}
}

func TestWorkflow_CallbacksOfTheRevisionBeingReadAddNone(t *testing.T) {
	heads, err := runs(t, func(Input) bool { return false }, func(env *testsuite.TestWorkflowEnvironment) {
		env.OnActivity(ActivityName, mock.Anything, mock.Anything).After(time.Minute).Return(Result{}, nil).Once()
		signals(true, "a", "a")(env)
	})
	require.NoError(t, err)
	assert.Empty(t, heads, "the one mocked read was the only one")
}

func TestWorkflow_ACallbackOfAnotherRevisionIsRead(t *testing.T) {
	heads, err := runs(t, func(in Input) bool { return in.PR.HeadSHA == "a" }, signals(true, "b"))
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, heads)
}

func TestWorkflow_ACallbackDoesNotCutThePause(t *testing.T) {
	heads, err := runs(t, func(Input) bool { return true }, signals(true, "a"))
	require.ErrorContains(t, err, "do not have its head")
	assert.Len(t, heads, len(pauses)+1)
}

func TestStarter_ReadIfNew(t *testing.T) {
	kept, err := converter.GetDefaultDataConverter().ToPayload(revision("a", "", "", "open"))
	require.NoError(t, err)
	for name, c := range map[string]struct {
		status  enumspb.WorkflowExecutionStatus
		head    string
		base    string
		baseSHA string
		state   string
		unknown error
		starts  bool
	}{
		"read already":           {status: enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, head: "a"},
		"another head":           {status: enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, head: "b", starts: true},
		"closed since":           {status: enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, head: "a", state: "closed", starts: true},
		"the base moved":         {status: enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, head: "a", baseSHA: "f", starts: true},
		"another base":           {status: enumspb.WORKFLOW_EXECUTION_STATUS_COMPLETED, head: "a", base: "release", starts: true},
		"the read failed":        {status: enumspb.WORKFLOW_EXECUTION_STATUS_FAILED, head: "a", starts: true},
		"a read is running":      {status: enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING, head: "a", starts: true},
		"never read or not told": {unknown: errors.New("not found"), head: "a", starts: true},
	} {
		t.Run(name, func(t *testing.T) {
			tc := temporalmocks.NewClient(t)
			info := &workflowpb.WorkflowExecutionInfo{Status: c.status}
			info.Memo = &commonpb.Memo{Fields: map[string]*commonpb.Payload{memoRead: kept}}
			id := "prtasks-010000000000000000000000-acme/app-7"
			tc.On("DescribeWorkflowExecution", mock.Anything, id, "").
				Return(&workflowservice.DescribeWorkflowExecutionResponse{WorkflowExecutionInfo: info}, c.unknown)
			if c.starts {
				tc.On("SignalWithStartWorkflow", mock.Anything, id, readSignal,
					mock.MatchedBy(func(in Input) bool { return in.Callback && in.PR.HeadSHA == c.head }),
					mock.Anything, WorkflowName, mock.Anything).Return(temporalmocks.NewWorkflowRun(t), nil).Once()
			}
			s := &Starter{TC: tc, Queue: "q"}
			pr := &model.PR{Repo: "Acme/App", Number: 7, HeadSHA: c.head, Base: c.base, BaseSHA: c.baseSHA, State: cmp.Or(c.state, "open")}
			require.NoError(t, s.ReadIfNew(tenant.Set(context.Background(), "u1"), [12]byte{1}, "DEMO", pr))
		})
	}
}

func TestWorkflow_KeepsOnlyWhatWasCompared(t *testing.T) {
	for name, c := range map[string]struct {
		behind bool
		read   string
		kept   []any
	}{
		"what GitHub showed, not what was asked": {read: revision("old", "", "", "open"), kept: []any{revision("old", "", "", "open")}},
		"nothing proven":                         {},
		"the list stays behind":                  {behind: true},
	} {
		t.Run(name, func(t *testing.T) {
			var kept []any
			_, err := runs(t, nil, func(env *testsuite.TestWorkflowEnvironment) {
				env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(Result{Behind: c.behind, Read: c.read}, nil)
				env.OnUpsertMemo(mock.Anything).Run(func(args mock.Arguments) {
					memo, ok := args.Get(0).(map[string]any)
					require.True(t, ok)
					kept = append(kept, memo[memoRead])
				}).Return(nil).Maybe()
			})
			assert.Equal(t, c.behind, err != nil)
			assert.Equal(t, c.kept, kept)
		})
	}
}

// A history recorded before the result named a revision holds a plain bool.
func TestResult_ReadsTheOldBool(t *testing.T) {
	for payload, want := range map[string]Result{
		`true`: {Behind: true}, `false`: {}, `{"read":"a   open"}`: {Read: "a   open"},
	} {
		var got Result
		require.NoError(t, json.Unmarshal([]byte(payload), &got))
		assert.Equal(t, want, got, payload)
	}
}
