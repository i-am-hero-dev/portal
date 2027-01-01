package refresh

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/temporaltest"
)

// A log that is not there yet is asked for again, one that never will be is not. In
// the end the failure is told without it.
func TestLogWorkflow_WithoutALog(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		tries int
	}{
		"not there yet": {errors.New("404"), 8},
		"gone":          {release.ErrNoLog.Wrap(errors.New("410")), 1},
	} {
		t.Run(name, func(t *testing.T) {
			env := temporaltest.NewEnv()
			logs, steps := mocks.NewJobLogs(t), mocks.NewSteps(t)
			logs.EXPECT().JobLog(mock.Anything, "acme", bson.ObjectID{}, "acme/app", int64(7)).
				Return(nil, c.err).Times(c.tries)
			var got []model.Step
			steps.EXPECT().LogRead(mock.Anything, mock.Anything, mock.Anything).
				RunAndReturn(func(_ context.Context, st *model.Step, _ time.Time) error {
					got = append(got, *st)
					return nil
				}).Once()
			told := 0
			Register(env, &Activity{Log: zap.NewNop(), Logs: logs, Steps: steps, Changed: func(context.Context, string, bson.ObjectID) { told++ }})
			env.ExecuteWorkflow(LogWorkflowName, release.JobLog{TenantID: "acme", Repo: "acme/app", Job: 7, SHA: "c0ffee", Name: "tests"})
			require.NoError(t, env.GetWorkflowError())
			assert.Len(t, logs.Calls, c.tries)
			assert.Equal(t, []model.Step{{SHA: "c0ffee", Name: "tests", Log: model.LogUnread}}, got)
			assert.Equal(t, 1, told)
		})
	}
}
