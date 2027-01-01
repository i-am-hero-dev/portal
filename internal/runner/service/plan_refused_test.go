package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// startRefusal is what the run storage answers in one case.
type startRefusal struct {
	create, get, end error
	taken            bool // a runner leased the run meanwhile
}

func (c startRefusal) store(t *testing.T) *mocks.RunStorage {
	t.Helper()
	m := mocks.NewRunStorage(t)
	e := m.EXPECT()
	e.Create(mock.Anything, mock.Anything).Return(c.create).Maybe()
	e.Get(mock.Anything, "alice", mock.Anything).Return(&model.Run{}, c.get).Maybe()
	e.SetIfQueued(mock.Anything, "alice", mock.Anything, mock.Anything).Return(c.end == nil && !c.taken, c.end).Maybe()
	e.SetIfLive(mock.Anything, "alice", mock.Anything, mock.Anything).Return(c.end == nil, c.end).Maybe()
	return m
}

// Only a start that queued a run uses up the day's allowance; when nobody can
// tell whether the run is there, the use stays counted.
func TestRuns_RefusedStartGivesTheUseBack(t *testing.T) {
	lost := errors.New("connection lost")
	for name, c := range map[string]struct {
		store    startRefusal
		workflow error
		used     int
	}{
		"queued":                         {startRefusal{}, nil, 1},
		"another run is live":            {startRefusal{create: runner.ErrRunLive}, nil, 0},
		"insert failed":                  {startRefusal{create: lost, get: runner.ErrRunNotFound}, nil, 0},
		"stored, answer lost":            {startRefusal{create: lost}, nil, 1},
		"cannot tell":                    {startRefusal{create: lost, get: lost}, nil, 1},
		"no workflow":                    {startRefusal{}, lost, 0},
		"no workflow, a runner took it":  {startRefusal{taken: true}, lost, 1},
		"no workflow, run could not end": {startRefusal{end: lost}, lost, 1},
	} {
		t.Run(name, func(t *testing.T) {
			task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Tags: []taskmodel.TagPair{agentTag}}
			flows := mocks.NewWorkflows(t)
			flows.EXPECT().StartRun(mock.Anything, mock.Anything).Return(c.workflow).Maybe()
			flows.EXPECT().Signal(mock.Anything, mock.Anything).Return(nil).Maybe()
			s, err := NewRuns(RunConfig{Runs: c.store.store(t), Tasks: givenTasks(t, task), Available: availableTasks(t), Workflows: flows, Log: zap.NewNop()})
			require.NoError(t, err)
			plan := newDayPlan(t)
			s.SetEntitlements(plan.mock)
			_, err = s.StartHandsOn(tenant.Set(context.Background(), "alice"), task.ID.Hex())
			require.Equal(t, name == "queued", err == nil, "%v", err)
			require.Equal(t, c.used, plan.taken-plan.given)
		})
	}
}
