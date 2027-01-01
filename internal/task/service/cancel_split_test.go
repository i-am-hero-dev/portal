package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// CloseSplitOffer holds only while the task is not cancelled, as in MongoDB.
func (s *qaStore) CloseSplitOffer(ctx context.Context, id bson.ObjectID, qid, answer string, at time.Time) error {
	if f := s.beforeMoot; f != nil {
		s.beforeMoot = nil
		f()
	}
	if s.tasks[id].Status == taskmodel.StatusCancelled {
		return task.ErrTaskNotFound
	}
	return s.AnswerQuestion(ctx, id, qid, answer, taskmodel.AnswerMoot, at, nil)
}

func (s *qaStore) CloseMergeQuestion(ctx context.Context, id bson.ObjectID, qid, answer string, at time.Time) error {
	return s.AnswerQuestion(ctx, id, qid, answer, taskmodel.AnswerMoot, at, nil)
}

// splitWriters are all that close a split offer beside the cancel itself.
var splitWriters = map[string]func(*TaskService, *taskmodel.Task) error{
	"a read":    func(s *TaskService, t *taskmodel.Task) error { _, err := s.GetByID(testCtx(), t.ID.Hex()); return err },
	"a subtask": func(s *TaskService, t *taskmodel.Task) error { s.mootParentSplit(testCtx(), &t.ID); return nil },
	"a settled one": func(s *TaskService, t *taskmodel.Task) error {
		return s.CloseSplitOffers(testCtx(), t.ID.Hex(), "the strictest tier was applied")
	},
}

func TestCancel_WhatStaysOpenOfTheSplitOffers(t *testing.T) {
	for name, next := range splitWriters {
		t.Run(name, func(t *testing.T) {
			held := splitQ("Q1")
			held.Commits = []string{"abc1234"}
			tk := qaTask("DEMO-1", "todo", held)
			svc, st, _ := newQAService(t, tk)
			cancel(t, svc, tk.ID)
			st.tasks[tk.ID].Questions = append(st.tasks[tk.ID].Questions, splitQ("Q2"))
			require.NoError(t, next(svc, tk))
			for _, q := range st.tasks[tk.ID].Questions {
				assert.True(t, q.Open(), q.ID+": "+q.Answer)
			}
		})
	}
}

// The writer has read the open task. It is cancelled before the write, and the answer of
// the cancel itself is lost.
func TestCancel_ASplitWriterReadTheOpenTask(t *testing.T) {
	writers := map[string]func(*TaskService, *taskmodel.Task) error{
		"a subtask":     splitWriters["a subtask"],
		"a settled one": splitWriters["a settled one"],
		"a read":        func(s *TaskService, t *taskmodel.Task) error { s.healMootQuestions(testCtx(), t); return nil },
		"its parent ended": func(s *TaskService, t *taskmodel.Task) error {
			s.closeMootQuestions(testCtx(), t, "the task was closed")
			return nil
		},
	}
	for name, writes := range writers {
		t.Run(name, func(t *testing.T) {
			tk := qaTask("DEMO-1", "todo", splitQ("Q1"))
			svc, st, _ := newQAService(t, tk)
			read := *tk
			st.beforeMoot = func() {
				st.failAnswers = 1
				cancel(t, svc, tk.ID)
				require.True(t, st.tasks[tk.ID].Questions[0].Open())
			}
			require.NoError(t, writes(svc, &read))
			q := st.tasks[tk.ID].Questions[0]
			assert.Equal(t, [2]string{"Task cancelled: duplicate", taskmodel.AnswerMoot}, [2]string{q.Answer, q.AnsweredWith})
		})
	}
}
