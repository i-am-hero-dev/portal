package reaction

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/mocks"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// tierRead is the read of the tier and the store of one task.
type tierRead struct {
	task   *taskmodel.Task
	stage  error
	marked int
	read   int // reads that were started, only after the mark
}

func (r *tierRead) BeforeReview(_ context.Context, t *taskmodel.Task) error {
	if r.stage != nil {
		return r.stage
	}
	t.PendingTier = &tasktier.Staged{Actual: tasktier.Actual{State: tasktier.StatePending, Gen: "g2"}}
	return nil
}

func (r *tierRead) OnReview(context.Context, *taskmodel.Task) error {
	r.read = r.marked
	return nil
}

func (r *tierRead) FindByID(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
	return r.task, nil
}

func (r *tierRead) Find(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
	return &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/shop", Number: 7, HeadAt: noon}}}, nil
}

func (r *tierRead) ApplyTier(_ context.Context, _ bson.ObjectID, _ *tasktier.Change, a *tasktier.Actual) error {
	if a.Gen == "g2" {
		r.marked++
	}
	return nil
}

func TestHeadMoved(t *testing.T) {
	for name, tc := range map[string]struct {
		status  string
		stage   error
		planned int
		looked  int // at pushed work that nobody handed over
		read    int
	}{
		"in review":                    {status: taskmodel.StatusReview, planned: 1, looked: 1, read: 1},
		"still worked on":              {status: taskmodel.StatusInProgress, looked: 1},
		"done":                         {status: taskmodel.StatusDone},
		"the tier could not be marked": {status: taskmodel.StatusReview, stage: errors.New("no database"), planned: 1, looked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			tk := demoTask()
			tk.Status = tc.status
			r, flow, planned := &tierRead{task: tk, stage: tc.stage}, &mocks.Client{}, 0
			looked := 0
			flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-plan-"+tk.ID.Hex(), mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Run(func(mock.Arguments) { planned++ }).Return(nil, nil)
			flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-pushed-"+tk.ID.Hex(), mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Run(func(a mock.Arguments) {
					looked++
					x, _ := a.Get(3).(Push)
					assert.Equal(t, "acme/shop 7", fmt.Sprint(x.Repo, " ", x.PR), "which pull request it was")
					assert.Equal(t, noon, x.At, "the wait is counted from the push")
				}).Return(nil, nil)
			h := &HeadMoved{Hook: Hook{Next: r, Start: &Starter{TC: flow}}, Tasks: r, Records: r}
			err := h.HeadMoved(tenant.Set(t.Context(), "alice"), tk.ID, "acme/shop", []int{7})
			if tc.stage == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.stage)
			}
			assert.Equal(t, tc.planned, planned, "the plan leaves out what waits")
			assert.Equal(t, tc.looked, looked)
			assert.Equal(t, tc.read, r.read, "its tier is read after it was marked")
		})
	}
}
