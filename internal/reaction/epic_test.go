package reaction

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

type epicStarts []string

func (e *epicStarts) Start(ctx context.Context, t *taskmodel.Task, person string) error {
	*e = append(*e, tenant.Get(ctx)+" "+t.Key+" "+person)
	return nil
}

// Every hand-over offers its task for the review of an epic, before the commits
// are looked for; a closed task is not offered.
func TestPlan_StartsTheReviewOfTheEpic(t *testing.T) {
	d, starts, w := newDesk(""), &epicStarts{}, &world{}
	k := &Worker{Effects: &Effects{Tasks: deskTasks{d}}, Epics: starts, Planner: w.planner()}
	var s testsuite.WorkflowTestSuite
	env := s.NewTestActivityEnvironment()
	env.RegisterActivity(k.plan)
	in := PlanInput{TenantID: "alice", TaskID: d.r.TaskID.Hex(), Person: "bob"}
	_, err := env.ExecuteActivity(k.plan, in)
	require.NoError(t, err)
	require.Len(t, *starts, 1)
	assert.Regexp(t, `^alice .*bob$`, (*starts)[0])

	d.status = taskmodel.StatusDone
	_, err = env.ExecuteActivity(k.plan, in)
	require.NoError(t, err)
	assert.Len(t, *starts, 1)
}
