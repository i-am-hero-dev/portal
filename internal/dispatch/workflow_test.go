package dispatch

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"

	"iamhero.dev/pkg/temporaltest"
)

func TestDispatchWorkflowRetriesSameDelivery(t *testing.T) {
	env := temporaltest.NewEnv()
	input := Input{ID: bson.NewObjectID()}
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) {
		return Result{Reply: "Prepared", Sent: []Sent{{SessionID: "one", Text: "test message"}}}, nil
	}, activity.RegisterOptions{Name: planActivity})
	var ids []bson.ObjectID
	env.RegisterActivityWithOptions(func(_ context.Context, d delivery) error {
		ids = append(ids, messageID(d.Input.ID, d.Index))
		if len(ids) == 1 {
			return errors.New("delivery receipt lost")
		}
		return nil
	}, activity.RegisterOptions{Name: sendActivity})
	env.RegisterActivityWithOptions(func(_ context.Context, in Input, state string, result Result) error {
		require.Equal(t, input.ID, in.ID)
		require.Equal(t, Completed, state)
		require.Len(t, result.Sent, 1)
		return nil
	}, activity.RegisterOptions{Name: finishActivity})
	env.ExecuteWorkflow(runDispatch, input)
	require.NoError(t, env.GetWorkflowError())
	require.Len(t, ids, 2)
	require.Equal(t, ids[0], ids[1])
}
