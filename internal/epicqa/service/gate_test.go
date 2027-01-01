package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/epicqa/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
)

const gapKey = "DEMO-1/gap/S1/sort-order"

var limited = areascope.With(context.Background(), &areascope.Scope{Areas: []string{"Work"}})

func record(round int, kind, state, key string, task *bson.ObjectID) model.Record {
	return model.Record{Round: round, Filing: model.Filing{Key: key, Kind: kind, State: state, TaskID: task}}
}

func gate(t *testing.T, records []model.Record, readErr error) (*service.Gate, *mocks.DefectTasks) {
	t.Helper()
	read, tasks := mocks.NewRecords(t), mocks.NewDefectTasks(t)
	read.EXPECT().Records(mock.Anything, mock.Anything).Return(records, readErr)
	return &service.Gate{Records: read, Tasks: tasks}, tasks
}

// unscoped: the defect tasks are read without the area scope of the caller.
var unscoped = mock.MatchedBy(func(ctx context.Context) bool { return areascope.From(ctx) == nil })

func TestGate_FollowsTheTaskOfADefect(t *testing.T) {
	task := func(status string) *taskmodel.Task {
		moved := bson.NewObjectID()
		return &taskmodel.Task{ID: bson.NewObjectID(), Status: status, ParentTaskID: &moved}
	}
	open, held, parked, moved := task(taskmodel.StatusTodo), task(taskmodel.StatusHold), task(taskmodel.StatusSomeday), task(taskmodel.StatusInProgress)
	done, cancelled := task(taskmodel.StatusDone), task(taskmodel.StatusCancelled)
	deleted := bson.NewObjectID()
	ids := []bson.ObjectID{open.ID, held.ID, parked.ID, moved.ID, done.ID, cancelled.ID, deleted}
	var records []model.Record
	for i := range ids {
		records = append(records, record(i+1, model.KindDefect, model.FilingFiled, "DEMO-1/defect/S1/a", &ids[i]))
	}
	g, tasks := gate(t, records, nil)
	tasks.EXPECT().FindByIDsScoped(unscoped, ids).Return([]*taskmodel.Task{open, held, parked, moved, done, cancelled}, nil).Once()

	got, err := g.Blockers(limited, &taskmodel.Task{})
	require.NoError(t, err)
	var rounds []int
	for _, b := range got {
		rounds = append(rounds, b.Round)
		assert.Equal(t, "DEMO-1/defect/S1/a", b.Key)
	}
	assert.Equal(t, []int{1, 2, 3, 4}, rounds)
}

func TestGate_RecordsThatNeedNoTask(t *testing.T) {
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	asked := func(with string) *taskmodel.Task {
		q := taskmodel.Question{ID: "Q1", Gap: gapKey, Text: "Which order?", AnsweredWith: with}
		if with != "" {
			q.Answer, q.AnsweredAt = "By name.", &at
		}
		return &taskmodel.Task{Questions: []taskmodel.Question{q}}
	}
	none := &taskmodel.Task{}
	for name, c := range map[string]struct {
		kind, state string
		epic        *taskmodel.Task
		blocks      bool
	}{
		"a pending defect":                 {model.KindDefect, model.FilingPending, none, true},
		"a cancelled defect":               {model.KindDefect, model.FilingCancelled, none, false},
		"a filed defect without a task":    {model.KindDefect, model.FilingFiled, none, true},
		"a pending gap":                    {model.KindGap, model.FilingPending, asked(taskmodel.AnswerOwn), true},
		"a cancelled gap":                  {model.KindGap, model.FilingCancelled, none, false},
		"a gap without a question":         {model.KindGap, model.FilingFiled, none, true},
		"a gap with an open question":      {model.KindGap, model.FilingFiled, asked(""), true},
		"a gap that two models agreed on":  {model.KindGap, model.FilingFiled, asked(taskmodel.AnswerAgreed), true},
		"a gap whose question was dropped": {model.KindGap, model.FilingFiled, asked(taskmodel.AnswerMoot), true},
		"a gap that the owner answered":    {model.KindGap, model.FilingFiled, asked(taskmodel.AnswerOwn), false},
		"an idea beyond the contract":      {model.KindBeyond, model.FilingPending, none, false},
		"noise":                            {model.KindNoise, model.FilingPending, none, false},
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := gate(t, []model.Record{record(2, c.kind, c.state, gapKey, nil)}, nil)
			got, err := g.Blockers(limited, c.epic)
			require.NoError(t, err)
			var want []taskmodel.QABlocker
			if c.blocks {
				want = []taskmodel.QABlocker{{Round: 2, Key: gapKey}}
			}
			assert.Equal(t, want, got)
		})
	}
}

func TestGate_AFailedReadIsAnError(t *testing.T) {
	down := errors.New("down")
	g, _ := gate(t, nil, down)
	_, err := g.Blockers(limited, &taskmodel.Task{})
	require.ErrorIs(t, err, down)

	id := bson.NewObjectID()
	g, tasks := gate(t, []model.Record{record(1, model.KindDefect, model.FilingFiled, "DEMO-1/defect/S1/a", &id)}, nil)
	tasks.EXPECT().FindByIDsScoped(mock.Anything, mock.Anything).Return(nil, down)
	got, err := g.Blockers(limited, &taskmodel.Task{})
	require.ErrorIs(t, err, down)
	assert.Nil(t, got)
}
