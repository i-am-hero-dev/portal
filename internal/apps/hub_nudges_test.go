package apps

import (
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	temporalmocks "go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/mocks"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	runnermodel "iamhero.dev/internal/runner/model"
)

// The project that pays for a run looks at its budgets when a price is stored. The
// request of a runner names no tenant: the run does.
func TestNudges_APriceIsLookedAt(t *testing.T) {
	project, executor, byHand := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for name, c := range map[string]struct {
		run  runnermodel.Run
		told bool
	}{
		"a review of a commit":            {runnermodel.Run{ID: bson.NewObjectID(), CommitReview: &runnermodel.CommitReview{ProjectID: project}}, true},
		"a review by itself":              {runnermodel.Run{ID: bson.NewObjectID(), ReviewOf: project}, true},
		"a run the orchestrator started":  {runnermodel.Run{ID: executor}, true},
		"a run that a person has started": {runnermodel.Run{ID: byHand}, false},
	} {
		t.Run(name, func(t *testing.T) {
			runs := mocks.NewRunProjects(t)
			runs.EXPECT().ProjectOf(inTenant("alice"), executor).Return(project, true, nil).Maybe()
			runs.EXPECT().ProjectOf(inTenant("alice"), byHand).Return(bson.NilObjectID, false, nil).Maybe()
			// The workflow of the paying project, and no other one, is signalled.
			to := temporalmocks.NewClient(t)
			if c.told {
				id := "orchestrator-wake-" + project.Hex()
				to.On("SignalWithStartWorkflow", mock.Anything, id, orchtemporal.Signal, orchtemporal.News{},
					client.StartWorkflowOptions{ID: id, TaskQueue: "q"}, orchtemporal.WorkflowName,
					orchtemporal.Input{TenantID: "alice", ProjectID: project.Hex()}).Return(nil, nil).Once()
			}
			h := hubNudges{&orchtemporal.Nudges{Temporal: to, Queue: "q", Log: zap.NewNop()}, runs}
			c.run.TenantID = "alice"
			h.priced(t.Context(), &c.run)
		})
	}
	hubNudges{}.priced(t.Context(), &runnermodel.Run{}) // without Temporal nobody looks
}
