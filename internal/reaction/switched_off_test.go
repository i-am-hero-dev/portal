package reaction

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/mocks"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

// Without trains a hand-over has its review at once. Input from when there were some, and a
// commit that GitHub does not give, change nothing about that: no plan goes on for ever.
func TestWorker_SwitchedOff(t *testing.T) {
	for name, c := range map[string]struct {
		in    PlanInput
		sha   string
		start []string
	}{
		"handed over":          {PlanInput{}, shaA, []string{shaA}},
		"an old event again":   {PlanInput{Asked: 7}, shaA, []string{shaA}},
		"an old plan goes on":  {PlanInput{Asked: 7, Unplanned: true}, shaA, []string{shaA}},
		"GitHub has no commit": {PlanInput{Asked: 7, Unplanned: true}, "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00", nil},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPlanned(&world{every: true, report: handOver(taskmodel.CommitRef{SHA: c.sha})})
			p.Trains = nil
			env := temporaltest.NewEnv()
			p.Register(env)
			c.in.TenantID, c.in.TaskID, c.in.Person = "alice", bson.NewObjectID().Hex(), "bob"
			from := env.Now()
			env.ExecuteWorkflow(PlanWorkflowName, c.in)
			require.NoError(t, env.GetWorkflowError())
			assert.Less(t, env.Now().Sub(from), time.Hour)
			assert.Equal(t, c.start, p.launched)
			assert.Empty(t, p.l.asked)
			if c.start == nil {
				require.Len(t, p.d.comments, 2, "it waits, then it is given up")
				assert.NotContains(t, p.d.comments[1], "tries again")
			}
		})
	}
}

// The hub notes nothing and still starts the plan.
func TestStarter_SwitchedOff(t *testing.T) {
	flow, in := &mocks.Client{}, PlanInput{TenantID: "alice", TaskID: bson.NewObjectID().Hex()}
	flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-plan-"+in.TaskID, planSignal, in, mock.Anything, PlanWorkflowName, in).Return(nil, nil).Once()
	require.NoError(t, (&Starter{TC: flow}).Plan(t.Context(), in))
	flow.AssertExpectations(t)
}

func TestPushNote_SwitchedOff(t *testing.T) {
	id := bson.NewObjectID()
	p := &pushedTo{rec: deliverymodel.Delivery{TaskID: id, PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, State: deliverymodel.PROpen, HeadSHA: shaB, HeadChanges: 2, HeadTold: 1}}}}
	n := &PushNote{Next: p, Records: p, Tasks: &tierRead{task: &taskmodel.Task{ID: id, Status: taskmodel.StatusReview}}}
	for range 2 {
		require.NoError(t, n.Read(tenant.Set(t.Context(), "alice"), id, "acme/shop"))
	}
	assert.Equal(t, []string{"read", "read"}, p.steps)
}

func TestSweep_SwitchedOff(t *testing.T) {
	require.NoError(t, (&Sweeper{}).Run(t.Context()))
}

// The follow-ups are filed also without the test train, and when a plan could not be read.
func TestSweep_FilesTheFollowUps(t *testing.T) {
	filed := 0
	file := func(context.Context) error { filed++; return nil }
	require.NoError(t, (&Sweeper{File: file}).Run(t.Context()))
	lost := func(context.Context, time.Time) ([]testtrain.Plan, error) { return nil, errors.New("mongo is away") }
	require.ErrorContains(t, (&Sweeper{Lost: lost, File: file}).Run(t.Context()), "mongo is away")
	assert.Equal(t, 2, filed)
}
