package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

func TestOrchestrator_BadSettings(t *testing.T) {
	w := newWorld(t)
	w.tasks["MOCK-1"] = &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "MOCK-1"}
	for want, change := range map[string]func(*service.Input){
		"daily limit above 0": func(in *service.Input) { in.DailyUSD = 0 },
		"from 0 to":           func(in *service.Input) { in.DailyUSD = -1 },
		"name the goal":       func(in *service.Input) { in.Goal = "" },
		"no task DEMO-9":      func(in *service.Input) { in.Goal = "DEMO-9" },
		"no task MOCK-1":      func(in *service.Input) { in.Goal = "MOCK-1" },
		"live executors":      func(in *service.Input) { in.Executors = 0 },
		"heartbeat":           func(in *service.Input) { in.Heartbeat = 0 },
		"not open":            func(in *service.Input) { in.Sessions = []string{"gone"} },
		"not both":            func(in *service.Input) { in.Sessions, in.Reviewers = []string{"s1"}, []string{"s1"} },
	} {
		in := worldInput()
		change(in)
		err := w.svc.Save(w.ctx, w.project, in)
		require.ErrorContains(t, err, want)
		assert.Equal(t, 422, errx.HTTPStatus(err), want)
		var xe *errx.Error
		require.ErrorAs(t, err, &xe)
		assert.Equal(t, want == "not open" || want == "not both", xe.Field() == "", want)
	}
	assert.Empty(t, w.wrote.saves)
	off := &service.Input{Executors: 2, Heartbeat: 60}
	require.NoError(t, w.svc.Save(w.ctx, w.project, off), "what is off needs neither goal nor limit")
}

func TestOrchestrator_HeartbeatBounds(t *testing.T) {
	w := newWorld(t)
	for minutes, ok := range map[int]bool{0: false, 1: true, 1440: true, 1441: false} {
		in := worldInput()
		in.Heartbeat = minutes
		err := w.svc.Save(w.ctx, w.project, in)
		if !ok {
			require.ErrorContains(t, err, "the heartbeat must be from 1 to 1440 minutes")
			assert.Equal(t, 422, errx.HTTPStatus(err), minutes)
			continue
		}
		require.NoError(t, err, minutes)
		assert.Equal(t, minutes, w.saved().set.Heartbeat)
	}
}

// The goal is kept as a key, and a chosen session that ended does not stop the
// owner from saving something else.
func TestOrchestrator_SaveKeepsWhatIsStored(t *testing.T) {
	w := newWorld(t)
	in := worldInput()
	in.Goal = w.tasks["DEMO-1"].ID.Hex()
	w.save(in)
	assert.Equal(t, "DEMO-1", w.saved().set.Goal)
	w.on() // as stored
	w.open = nil
	w.save(worldInput())
	assert.Equal(t, []string{"s1"}, w.saved().set.Sessions)

	in = worldInput()
	in.Sessions, in.Reviewers = nil, []string{"s1", "s1"}
	require.NoError(t, w.svc.Save(w.ctx, w.project, in), "a stored session may change what it is for")
	assert.Empty(t, w.saved().set.Sessions)
	assert.Equal(t, []string{"s1"}, w.saved().set.Reviewers)
}
