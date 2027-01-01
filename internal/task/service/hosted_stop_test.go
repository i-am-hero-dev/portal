package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func TestHostedStopOnTaskChange(t *testing.T) {
	for name, in := range map[string]*task.UpdateInput{
		"cancel":   {Status: ptr(model.StatusCancelled), Reason: ptr("duplicate task")},
		"reassign": {AssigneeID: ptr("u-alice")},
		"rename":   {Title: ptr("different title")},
	} {
		t.Run(name, func(t *testing.T) {
			svc, existing := cancelFixture(t, model.StatusInProgress)
			calls := 0
			svc.SetHostedStop(func(_ context.Context, id bson.ObjectID) error {
				require.Equal(t, existing.ID, id)
				calls++
				return nil
			})
			_, err := svc.Update(testCtx(), existing.ID.Hex(), in)
			require.NoError(t, err)
			if name == "rename" {
				require.Zero(t, calls)
			} else {
				require.Equal(t, 1, calls)
			}
		})
	}
}
