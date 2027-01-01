package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/epicqa/service/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/utc"
)

// stored is the read of the round.
func stored(r *model.Round) func(context.Context, bson.ObjectID) (*model.Round, error) {
	return func(context.Context, bson.ObjectID) (*model.Round, error) { return r, nil }
}

// judging is a task service that judges the epic it is given, as MarkQARound does.
func judging(epic *taskmodel.Task, wrote *bool, fail error) func(context.Context, bson.ObjectID, bson.ObjectID, tasksvc.QAJudge) error {
	return func(ctx context.Context, _, _ bson.ObjectID, judge tasksvc.QAJudge) error {
		yes, err := judge(ctx, epic)
		if err != nil || !yes {
			return err
		}
		*wrote = true
		return fail
	}
}

// The epic is marked only while something blocks it; a mark that was not written stays owed.
func TestMarks_OnlyWhatBlocksOpensTheEpic(t *testing.T) {
	id := bson.NewObjectID()
	filed := record(1, model.KindDefect, model.FilingFiled, "DEMO-1/defect/S1/a", &id)
	gap := record(1, model.KindGap, model.FilingFiled, gapKey, nil)
	at := utc.Now()
	answered := []taskmodel.Question{{ID: "Q1", Gap: gapKey, Answer: "By name.", AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &at}}
	for _, tc := range []struct {
		name      string
		record    model.Record
		status    string // of the defect's task; "": it is deleted
		questions []taskmodel.Question
		writes    bool
		fail      error
		replaced  string
	}{
		{name: "a pending defect", record: record(2, model.KindDefect, model.FilingPending, "DEMO-1/defect/S1/a", nil), writes: true},
		{name: "a parked task", record: filed, status: taskmodel.StatusSomeday, writes: true},
		{name: "a cancelled task", record: filed, status: taskmodel.StatusCancelled},
		{name: "a deleted task", record: filed},
		{name: "a gap without an answer", record: gap, writes: true},
		{name: "an answered gap", record: gap, questions: answered},
		{name: "a write that fails", record: gap, writes: true, fail: errors.New("down")},
		{name: "a replaced round", record: gap, replaced: "a newer commit landed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read, tasks := mocks.NewRecords(t), mocks.NewDefectTasks(t)
			if tc.replaced == "" {
				read.EXPECT().Records(mock.Anything, mock.Anything).Return([]model.Record{tc.record}, nil).Once()
			}
			g := &service.Gate{Records: read, Tasks: tasks}
			if tc.record.TaskID != nil {
				var there []*taskmodel.Task
				if tc.status != "" {
					there = []*taskmodel.Task{{ID: id, Status: tc.status}}
				}
				tasks.EXPECT().FindByIDsScoped(mock.Anything, mock.Anything).Return(there, nil).Once()
			}
			rd := &model.Round{ID: bson.NewObjectID(), EpicID: bson.NewObjectID()}
			epic := &taskmodel.Task{ID: rd.EpicID, Questions: tc.questions}
			wrote, done := false, false
			m := &service.Marks{Gate: g, Round: stored(rd),
				Changed: func(context.Context, *model.Round) (string, error) { return tc.replaced, nil },
				Write:   judging(epic, &wrote, tc.fail),
				Done:    func(context.Context, bson.ObjectID) error { done = true; return nil },
			}

			owed, err := m.Mark(t.Context(), rd)

			require.ErrorIs(t, err, tc.fail)
			assert.Equal(t, tc.writes, wrote)
			assert.Equal(t, tc.fail != nil, owed)
			assert.Equal(t, tc.fail == nil, done)
		})
	}
}

// A deleted epic has nothing to mark, and the round owes nothing.
func TestMarks_ADeletedEpic(t *testing.T) {
	done := false
	m := &service.Marks{
		Round: stored(&model.Round{}),
		Write: func(context.Context, bson.ObjectID, bson.ObjectID, tasksvc.QAJudge) error {
			return task.ErrTaskNotFound
		},
		Done: func(context.Context, bson.ObjectID) error { done = true; return nil },
	}

	owed, err := m.Mark(t.Context(), &model.Round{ID: bson.NewObjectID()})

	require.NoError(t, err)
	assert.False(t, owed)
	assert.True(t, done)
}

// A mark that is there, or a close that a person confirmed, is not judged and ends the debt.
func TestMarks_AMarkThatIsThereEndsTheDebt(t *testing.T) {
	done := false
	m := &service.Marks{
		Round: stored(&model.Round{}),
		Write: func(context.Context, bson.ObjectID, bson.ObjectID, tasksvc.QAJudge) error { return nil },
		Done:  func(context.Context, bson.ObjectID) error { done = true; return nil },
	}

	owed, err := m.Mark(t.Context(), &model.Round{ID: bson.NewObjectID()})

	require.NoError(t, err)
	assert.False(t, owed)
	assert.True(t, done)
}

// A replaced round keeps the debt while a record waits, and owes nothing without one.
func TestMarks_AReplacedRoundStaysOwed(t *testing.T) {
	for name, tc := range map[string]struct {
		filings []model.Filing
		owed    bool
	}{
		"a record waits":  {filings: []model.Filing{{Key: "a", State: model.FilingPending}}, owed: true},
		"nothing to file": {},
		"all are filed":   {filings: []model.Filing{{Key: "a", State: model.FilingFiled}}},
	} {
		t.Run(name, func(t *testing.T) {
			wrote, done := false, false
			m := &service.Marks{
				Round:   stored(&model.Round{ID: bson.NewObjectID(), Filings: tc.filings}),
				Changed: func(context.Context, *model.Round) (string, error) { return "a newer build", nil },
				Write:   judging(&taskmodel.Task{}, &wrote, nil),
				Done:    func(context.Context, bson.ObjectID) error { done = true; return nil },
			}

			owed, err := m.Mark(t.Context(), &model.Round{}) // the caller's copy has no records

			require.NoError(t, err)
			assert.False(t, wrote)
			assert.Equal(t, tc.owed, owed)
			assert.Equal(t, !tc.owed, done)
		})
	}
}
