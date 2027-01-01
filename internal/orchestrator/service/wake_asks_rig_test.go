package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
)

// soon is enough for a request to be read, without the minute of gathering.
const soon = 5 * time.Second

// asking is a project whose orchestrator gives tasks to s1 and s2, with requests for work
// held by a mock. What the reads and the write of them do is tested in storage.
type asking struct {
	*ticker
	using   []model.Settings // of the orchestrators that list the session, nil: this one
	last    *model.Ask
	got     int         // tasks since the last ask
	told    bool        // a run that finished was told of the last ask
	refused bool        // the session gave work back since the last ask
	put     []model.Ask // what Asks.Put got
}

func newAsking(t *testing.T) *asking {
	a := &asking{ticker: newWakes(t)}
	a.set.Sessions = []string{"s1", "s2"}
	asks := mocks.NewAsks(t)
	any := mock.Anything
	asks.EXPECT().Using(any, any).RunAndReturn(func(context.Context, string) ([]model.Settings, error) {
		if a.using != nil {
			return append([]model.Settings(nil), a.using...), nil
		}
		return []model.Settings{a.set}, nil
	}).Maybe()
	asks.EXPECT().Last(any, any).RunAndReturn(func(context.Context, string) (*model.Ask, error) { return a.last, nil }).Maybe()
	asks.EXPECT().Put(any, any, any).RunAndReturn(func(_ context.Context, _, ask *model.Ask) (*model.Ask, error) {
		a.put = append(a.put, *ask)
		return ask, nil // nobody was faster: the given one is in force
	}).Maybe()
	asks.EXPECT().Got(any, any, any).RunAndReturn(func(context.Context, *model.Ask, time.Time) (int, error) { return a.got, nil }).Maybe()
	asks.EXPECT().Refused(any, any).RunAndReturn(func(context.Context, *model.Ask) (bool, error) { return a.refused, nil }).Maybe()
	asks.EXPECT().Told(any, any).RunAndReturn(func(context.Context, *model.Ask) (bool, error) { return a.told, nil }).Maybe()
	a.cfg.Asks = asks
	a.build()
	return a
}

func (a *asking) ask(session string, slots int) *orchestrator.Asked {
	a.world.t.Helper()
	out, err := a.svc.RequestWork(a.ctx, session, slots)
	require.NoError(a.world.t, err)
	return out
}

// stored checks what Asks.Put got last, and states that Asks.Last reads such a request of
// this project, which got no task and no run, and Events.Between its event.
func (a *asking) stored(session string, slots int) {
	a.world.t.Helper()
	a.putWas(a.project, session, slots)
	a.last, a.got, a.told = &model.Ask{ProjectID: a.project, SessionID: session, Slots: slots, At: a.now()}, 0, false
	a.happen(model.Event{Kind: model.EventAsks, At: a.last.At, SessionID: session, Slots: slots})
}

// putWas checks what Asks.Put got last.
func (a *asking) putWas(projectID bson.ObjectID, session string, slots int) {
	a.world.t.Helper()
	require.NotEmpty(a.world.t, a.put)
	got := a.put[len(a.put)-1]
	assert.Equal(a.world.t, projectID, got.ProjectID)
	assert.Equal(a.world.t, session, got.SessionID)
	assert.Equal(a.world.t, slots, got.Slots)
}

// look lets a request be read and looks.
func (a *asking) look() {
	a.skip += soon
	a.wake()
}

// other is the settings of a second project that lists s1; it is newer, so its turn comes second.
func (a *asking) other() model.Settings {
	set := a.set
	set.ProjectID, set.Goal, set.Sessions = bson.NewObjectID(), "SHOP-1", []string{"s1"}
	return set
}
