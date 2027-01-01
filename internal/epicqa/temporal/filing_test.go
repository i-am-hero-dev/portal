package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/epicqa/filing"
	"iamhero.dev/internal/epicqa/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/temporaltest"
)

// runs keeps the started workflow ids; a second start of one that runs is refused as
// Temporal does.
type runs struct {
	running map[string]bool
	ids     []string
	down    error
}

func (r *runs) ExecuteWorkflow(_ context.Context, o client.StartWorkflowOptions, _ any, _ ...any) (client.WorkflowRun, error) {
	if r.down != nil {
		return nil, r.down
	}
	if r.running[o.ID] {
		return nil, serviceerror.NewWorkflowExecutionAlreadyStarted("running", "", "")
	}
	r.running[o.ID], r.ids = true, append(r.ids, o.ID)
	return nil, nil
}

// S19: the hub and the scan start the same round: one workflow. After it ended, also
// with a failure, the next start runs it again.
func TestFileStarter_OneWorkflowPerRound(t *testing.T) {
	tc := &runs{running: map[string]bool{}}
	s := &FileStarter{TC: tc, Queue: "q", On: true}
	round := bson.NewObjectID()
	require.NoError(t, s.Start(t.Context(), "alice", round), "the hub")
	require.NoError(t, s.Start(t.Context(), "alice", round), "the scan, while it runs")
	assert.Equal(t, []string{"epic-qa-file-alice-" + round.Hex()}, tc.ids)
	tc.running = map[string]bool{} // it failed
	require.NoError(t, s.Start(t.Context(), "alice", round))
	assert.Len(t, tc.ids, 2)
	require.NoError(t, s.Start(t.Context(), "bob", round))
	assert.Len(t, tc.ids, 3, "another tenant has its own")
	tc.down = errors.New("temporal is away")
	assert.Error(t, s.Start(t.Context(), "carol", round))
}

// S20: switched off, no filing starts and nothing is read; switched on, the next pass
// starts each waiting round, and one that fails to start holds up no other.
func TestRefile_TheSwitch(t *testing.T) {
	a, b := bson.NewObjectID(), bson.NewObjectID()
	read := 0
	waiting := func(context.Context, int) ([]model.Round, error) {
		read++
		return []model.Round{{ID: a, TenantID: "alice"}, {ID: b, TenantID: "bob"}}, nil
	}
	tc := &runs{running: map[string]bool{}}
	off := &Refile{Waiting: waiting, Start: &FileStarter{TC: tc, On: false}}
	require.NoError(t, off.Run(t.Context()))
	assert.Zero(t, read)
	assert.Empty(t, tc.ids)
	assert.NoError(t, (&Sweep{}).Scan(t.Context()), "an off sweep has no scan at all")

	on := &Refile{Waiting: waiting, Start: &FileStarter{TC: tc, On: true}}
	require.NoError(t, on.Run(t.Context()))
	assert.Equal(t, []string{"epic-qa-file-alice-" + a.Hex(), "epic-qa-file-bob-" + b.Hex()}, tc.ids)
}

// The workflow links first, then writes as long as something waits and the epic is as the
// round saw it; a step that keeps failing ends the run with its error.
func TestFileWorkflow_TheOrderOfOneRun(t *testing.T) {
	for name, c := range map[string]struct {
		link   filing.Step
		writes []filing.Step
		fail   bool
		want   []string
	}{
		"nothing waits":         {filing.Step{}, nil, false, []string{"link"}},
		"three batches":         {filing.Step{Pending: 25}, []filing.Step{{Pending: 15}, {Pending: 5}, {}}, false, []string{"link", "write", "write", "write"}},
		"the epic changed":      {filing.Step{Pending: 12}, []filing.Step{{Pending: 2}, {Pending: 2, Changed: "a newer commit"}}, false, []string{"link", "write", "write"}},
		"a write keeps failing": {filing.Step{Pending: 3}, nil, true, []string{"link", "write"}},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			env := temporaltest.NewEnv()
			env.RegisterWorkflowWithOptions(FileWorkflow, workflow.RegisterOptions{Name: FileName})
			env.RegisterActivityWithOptions(func(context.Context, FileInput) (filing.Step, error) {
				calls = append(calls, "link")
				return c.link, nil
			}, activity.RegisterOptions{Name: linkActivity})
			n := 0
			env.RegisterActivityWithOptions(func(context.Context, FileInput) (filing.Step, error) {
				if len(calls) == 0 || calls[len(calls)-1] != "write" || !c.fail {
					calls = append(calls, "write")
				}
				if c.fail {
					return filing.Step{}, errors.New("the database is away")
				}
				n++
				return c.writes[n-1], nil
			}, activity.RegisterOptions{Name: fileActivity})
			env.ExecuteWorkflow(FileName, FileInput{TenantID: "alice", RoundID: bson.NewObjectID().Hex()})
			require.True(t, env.IsWorkflowCompleted())
			assert.Equal(t, c.fail, env.GetWorkflowError() != nil)
			assert.Equal(t, c.want, calls)
		})
	}
}

// The scan of the sweep starts the waiting filings, also when its read of the changed tasks
// failed.
func TestSweep_ScanStartsPendingFilings(t *testing.T) {
	round := bson.NewObjectID()
	for name, touched := range map[string]error{"the read worked": nil, "the read failed": errors.New("the database is away")} {
		t.Run(name, func(t *testing.T) {
			tc := &runs{running: map[string]bool{}}
			s := &Sweep{
				Touched: func(context.Context, time.Time) ([]*taskmodel.Task, error) { return nil, touched },
				Filings: &Refile{
					Waiting: func(context.Context, int) ([]model.Round, error) {
						return []model.Round{{ID: round, TenantID: "alice"}}, nil
					},
					Start: &FileStarter{TC: tc, On: true},
				},
			}
			err := s.Scan(t.Context())
			assert.Equal(t, touched != nil, err != nil)
			assert.Equal(t, []string{"epic-qa-file-alice-" + round.Hex()}, tc.ids)
		})
	}
}
