package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

// office has the projects and notes what is counted and started.
type office struct {
	projects []*projectmodel.Project
	counted  []string // tenant and project of each count
	started  []string
	during   func()
	// fails says what a count or a start of this name answers the first time.
	fails map[string]error
}

func (o *office) ListAllProjects(context.Context) ([]*projectmodel.Project, error) {
	return o.projects, nil
}

func (o *office) BriefByTenant(ctx context.Context) ([]*projectmodel.Project, error) {
	var out []*projectmodel.Project
	for _, p := range o.projects {
		if p.TenantID == tenant.MustGet(ctx) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (o *office) once(name string) error {
	err := o.fails[name]
	delete(o.fails, name)
	return err
}

func (o *office) Count(ctx context.Context, id bson.ObjectID) error {
	for _, p := range o.projects {
		if p.ID == id {
			o.counted = append(o.counted, tenant.MustGet(ctx)+" "+p.Key)
			if o.during != nil {
				o.during()
			}
			return o.once(p.Key)
		}
	}
	return errors.New("no such project")
}

func (o *office) start(_ context.Context, tenantID string) error {
	o.started = append(o.started, tenantID)
	return o.once(tenantID)
}

func newOffice() *office {
	project := func(tenantID, key string) *projectmodel.Project {
		return &projectmodel.Project{ID: bson.NewObjectID(), TenantID: tenantID, Key: key}
	}
	return &office{projects: []*projectmodel.Project{project("acme", "DEMO"), project("globex", "SHOP"), project("acme", "SITE")}, fails: map[string]error{}}
}

func (o *office) activity() *Activity {
	return &Activity{Projects: o, Counter: o, Start: o.start}
}

func TestWorkflow_AskedAgainDuringACount(t *testing.T) {
	env, o := temporaltest.NewEnv(), newOffice()
	o.projects = o.projects[:1]
	o.during = func() {
		if len(o.counted) == 1 {
			for range 3 {
				env.SignalWorkflow(againSignal, nil)
			}
		}
	}
	Register(env, o.activity())
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "acme"})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []string{"acme DEMO", "acme DEMO"}, o.counted, "three markers, one more count")
}

func TestWorkflow_ANeverQuietTenantStartsANewHistory(t *testing.T) {
	env, o := temporaltest.NewEnv(), newOffice()
	o.projects, o.during = o.projects[:1], func() { env.SignalWorkflow(againSignal, nil) }
	Register(env, o.activity())
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "acme"})
	var next *workflow.ContinueAsNewError
	require.ErrorAs(t, env.GetWorkflowError(), &next)
	assert.Len(t, o.counted, maxCounts)
}

func TestCount_OneProjectFails(t *testing.T) {
	env, o := temporaltest.NewEnv(), newOffice()
	o.fails["DEMO"] = errors.New("the database is away")
	Register(env, o.activity())
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "acme"})
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []string{"acme DEMO", "acme SITE", "acme DEMO", "acme SITE"}, o.counted, "the other one is counted, and then all again")
}

// A marker that comes during a count that fails for good is still counted, and the
// workflow says that it failed.
func TestWorkflow_AskedAgainDuringACountThatFails(t *testing.T) {
	env, o := temporaltest.NewEnv(), newOffice()
	o.projects = o.projects[:1]
	o.during = func() {
		o.fails["DEMO"] = errors.New("the database is away")
		if len(o.counted) == 1 {
			env.SignalWorkflow(againSignal, nil)
		}
	}
	Register(env, o.activity())
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "acme"})
	require.ErrorContains(t, env.GetWorkflowError(), "the database is away")
	assert.Len(t, o.counted, 10, "five tries, and five more for the marker")
}

func TestCount_WithoutATenant(t *testing.T) {
	env, o := temporaltest.NewEnv(), newOffice()
	Register(env, o.activity())
	env.ExecuteWorkflow(WorkflowName, Input{})
	require.ErrorContains(t, env.GetWorkflowError(), "no tenant")
	assert.Empty(t, o.counted)
}

func TestDaily_OneStartFails(t *testing.T) {
	var made client.ScheduleOptions
	schedules, c := &mocks.ScheduleClient{}, &mocks.Client{}
	c.On("ScheduleClient").Return(schedules)
	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, nil).Once().Run(func(args mock.Arguments) { made = args.Get(1).(client.ScheduleOptions) })
	require.NoError(t, EnsureSchedule(t.Context(), c, "main"))
	assert.Equal(t, []string{"20 0 * * *"}, made.Spec.CronExpressions)
	assert.Equal(t, enumspb.SCHEDULE_OVERLAP_POLICY_SKIP, made.Overlap)
	action := made.Action.(*client.ScheduleWorkflowAction)
	assert.Equal(t, "main", action.TaskQueue)

	env, o := temporaltest.NewEnv(), newOffice()
	o.fails["acme"] = errors.New("temporal is away")
	Register(env, o.activity())
	env.ExecuteWorkflow(action.Workflow)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []string{"acme", "globex", "acme", "globex"}, o.started, "each tenant once, and the other one in spite of the first")

	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, sdktemporal.ErrScheduleAlreadyRunning).Once()
	require.NoError(t, EnsureSchedule(t.Context(), c, "main"), "it is there since the last start")
	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, errors.New("away")).Once()
	require.Error(t, EnsureSchedule(t.Context(), c, "main"))
}

func TestStarter_AfterMarkerNeverFails(t *testing.T) {
	tc := &mocks.Client{}
	calls := 0
	tc.On("SignalWithStartWorkflow", mock.Anything, WorkflowID("acme"), againSignal, nil, client.StartWorkflowOptions{TaskQueue: "main"}, WorkflowName, Input{TenantID: "acme"}).
		Return(nil, errors.New("temporal is away")).Run(func(args mock.Arguments) {
		calls++
		ctx := args.Get(0).(context.Context)
		require.NoError(t, ctx.Err(), "the sender that has gone does not stop it")
		end, limited := ctx.Deadline()
		require.True(t, limited)
		assert.LessOrEqual(t, time.Until(end), startWait)
	})
	ctx, gone := context.WithCancel(tenant.Set(context.Background(), "acme"))
	gone()
	NewStarter(tc, "main").AfterMarker(zap.NewNop())(ctx)
	assert.Equal(t, 1, calls)
	assert.NotEqual(t, WorkflowID("acme"), WorkflowID("globex"))
	assert.NotContains(t, WorkflowID("acme"), "acme")
}
