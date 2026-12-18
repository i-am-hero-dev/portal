package probe_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	taskqueuepb "go.temporal.io/api/taskqueue/v1"
	"go.temporal.io/api/workflowservice/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"iamhero.dev/internal/admin/probe"
)

// fake is a Temporal that answers from fields and records the query.
type fake struct {
	pollers []*taskqueuepb.PollerInfo
	count   int64
	err     error
	queue   string
	query   string
}

func (f *fake) DescribeTaskQueue(_ context.Context, q string, _ enumspb.TaskQueueType) (*workflowservice.DescribeTaskQueueResponse, error) {
	f.queue = q
	return &workflowservice.DescribeTaskQueueResponse{Pollers: f.pollers}, f.err
}

func (f *fake) CountWorkflow(_ context.Context, r *workflowservice.CountWorkflowExecutionsRequest) (*workflowservice.CountWorkflowExecutionsResponse, error) {
	f.query = r.GetQuery()
	return &workflowservice.CountWorkflowExecutionsResponse{Count: f.count}, f.err
}

// The newest poll of any poller is the waiter's last poll; a poller with no
// time is counted but does not move it.
func TestProbe_Waiter_NewestPoll(t *testing.T) {
	old, fresh := time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC), time.Date(2026, 12, 18, 11, 59, 0, 0, time.UTC)
	f := &fake{pollers: []*taskqueuepb.PollerInfo{
		{LastAccessTime: timestamppb.New(old)}, {LastAccessTime: timestamppb.New(fresh)}, {},
	}}
	w, err := probe.New(f, "iamhero").Waiter(context.Background())
	require.NoError(t, err)
	require.True(t, w.Known)
	require.Equal(t, 3, w.Pollers)
	require.True(t, fresh.Equal(*w.LastPollAt))
	require.Equal(t, "iamhero", f.queue)
}

// A queue nobody polls is known, with no poll time: that is "down", not "unknown".
func TestProbe_Waiter_NoPollers(t *testing.T) {
	w, err := probe.New(&fake{}, "iamhero").Waiter(context.Background())
	require.NoError(t, err)
	require.True(t, w.Known)
	require.Nil(t, w.LastPollAt)
}

// A failed call is an error, so the service can show "unknown".
func TestProbe_Errors(t *testing.T) {
	f := &fake{err: errors.New("boom")}
	_, err := probe.New(f, "iamhero").Waiter(context.Background())
	require.Error(t, err)
	_, err = probe.New(f, "iamhero").FailedWorkflows(context.Background(), time.Now())
	require.Error(t, err)
}

// The count asks for failed and timed-out workflows closed since the time.
func TestProbe_FailedWorkflows_Query(t *testing.T) {
	f := &fake{count: 7}
	n, err := probe.New(f, "iamhero").FailedWorkflows(context.Background(), time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	require.Equal(t, int64(7), n)
	require.Equal(t, `(ExecutionStatus = "Failed" OR ExecutionStatus = "TimedOut") AND CloseTime >= "2026-12-17T12:00:00Z"`, f.query)
}
