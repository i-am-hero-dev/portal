package reaction

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// pushedTo is the record of a task and what is done after an event.
type pushedTo struct {
	rec   deliverymodel.Delivery
	fail  error
	steps []string
}

func (p *pushedTo) Find(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
	return &p.rec, nil
}

func (p *pushedTo) Read(context.Context, bson.ObjectID, string) error {
	p.steps = append(p.steps, "read")
	return nil
}

func (p *pushedTo) ask(_ context.Context, _ string, _ bson.ObjectID, input string) (int64, error) {
	p.steps = append(p.steps, input)
	return 1, p.fail
}

func TestPushNote(t *testing.T) {
	id, down := bson.NewObjectID(), errors.New("the database is away")
	want, err := json.Marshal(PlanInput{TenantID: "alice", TaskID: id.Hex(), Person: "alice"})
	require.NoError(t, err)
	for name, c := range map[string]struct {
		status      string
		state, repo string
		told        int
		fail        error
		noted       bool
	}{
		"a push":                {taskmodel.StatusReview, deliverymodel.PROpen, "acme/shop", 1, nil, true},
		"the note fails":        {taskmodel.StatusReview, deliverymodel.PROpen, "acme/shop", 1, down, true},
		"only another title":    {taskmodel.StatusReview, deliverymodel.PROpen, "acme/shop", 2, nil, false},
		"it is closed":          {taskmodel.StatusReview, deliverymodel.PRClosed, "acme/shop", 1, nil, false},
		"another repo":          {taskmodel.StatusReview, deliverymodel.PROpen, "acme/site", 1, nil, false},
		"nobody handed it over": {taskmodel.StatusInProgress, deliverymodel.PROpen, "acme/shop", 1, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			p := &pushedTo{fail: c.fail, rec: deliverymodel.Delivery{TaskID: id, TaskKey: "DEMO-1", PRs: []deliverymodel.PR{{Repo: c.repo, Number: 7, State: c.state, Branch: "hero/DEMO-1", HeadSHA: shaB, HeadChanges: 2, HeadTold: c.told}}}}
			n := &PushNote{Next: p, Records: p, Tasks: &tierRead{task: &taskmodel.Task{ID: id, Status: c.status}}, Ask: p.ask}
			err := n.Read(tenant.Set(t.Context(), "alice"), id, "acme/shop")
			require.ErrorIs(t, err, c.fail)
			steps := []string{"read"}
			if c.noted {
				steps = []string{string(want), "read"}
			}
			assert.Equal(t, steps, p.steps, "the note comes first, and the commit is read also without it")
		})
	}
}
