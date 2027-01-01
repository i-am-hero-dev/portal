package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type stubHold struct {
	why string
	err error
}

func (h stubHold) HoldsClose(context.Context, *taskmodel.Task) (string, error) { return h.why, h.err }

// An agent waits for the ok of a review; a person closes over it, also when the
// reviews cannot be read.
func TestCloseHold(t *testing.T) {
	for name, tc := range map[string]struct {
		hold  task.CloseHold
		agent bool // the agent may close
	}{
		"nothing holds": {stubHold{}, true},
		"sent back":     {stubHold{why: "the check review of 1a2b3c4d said back"}, false},
		"not readable":  {stubHold{err: errors.New("database down")}, false},
		"not wired":     {nil, true},
	} {
		t.Run(name, func(t *testing.T) {
			oid, projectOID := bson.NewObjectID(), bson.NewObjectID()
			stored := 0
			store := &mockStorage{
				findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
					return &taskmodel.Task{ID: oid, Status: taskmodel.StatusReview, ProjectID: projectOID}, nil
				},
				updateFn: func(context.Context, *taskmodel.Task) error { stored++; return nil },
			}
			svc, _ := newTestService(t, store, gateProject(projectOID))
			svc.SetCloseHold(tc.hold)
			done := taskmodel.StatusDone

			_, err := svc.Update(agentCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
			if tc.agent {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Zero(t, stored)
			if h, ok := tc.hold.(stubHold); ok && h.why != "" {
				assert.Equal(t, 403, errx.HTTPStatus(err))
				assert.Contains(t, err.Error(), h.why)
				assert.Contains(t, err.Error(), "start_review")
				assert.NotContains(t, err.Error(), "a person")
			}
			_, err = svc.Update(testCtx(), oid.Hex(), &task.UpdateInput{Status: &done})
			require.NoError(t, err, "a person passes it")
			assert.Equal(t, 1, stored)
		})
	}
}
