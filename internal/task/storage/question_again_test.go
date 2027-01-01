//go:build integration

package storage_test

import (
	"fmt"
	"sync"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func (s *TaskStorageSuite) TestQuestions_AskAgain() {
	const tenant = "tenant-again"
	ctx := tenantCtx(tenant)
	at := utc.Now().Truncate(time.Millisecond)
	n := 0
	fresh := func(status string, more int) *model.Task {
		n++
		t := s.newTask(tenant, fmt.Sprintf("QAG-%d", n), bson.NewObjectID())
		t.Status = status
		s.Require().NoError(s.store.Create(ctx, t))
		qs := []model.Question{{ID: "Q1", Text: "May I?", AskedAt: at, AnsweredAt: &at}}
		for i := range more {
			qs = append(qs, model.Question{ID: fmt.Sprintf("Q%d", i+2), Text: "More?", AskedAt: at, AnsweredAt: &at})
		}
		s.Require().NoError(s.store.AddQuestions(ctx, t.ID, 0, qs, len(qs), nil))
		return t
	}
	add := func(t *model.Task, prevSeq int) bool {
		ok, err := s.store.AddAskedAgain(ctx, t.ID, prevSeq, &model.Question{ID: fmt.Sprintf("Q%d", prevSeq+1), AsksAgain: "Q1", Text: "May I?", AskedAt: at})
		s.NoError(err)
		return ok
	}
	read := func(t *model.Task) *model.Task {
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got
	}

	t := fresh(model.StatusReview, 0)
	before := read(t).Rev
	var wg sync.WaitGroup
	var took [2]bool
	for i := range took {
		wg.Go(func() { took[i] = add(t, 1) })
	}
	wg.Wait()
	s.NotEqual(took[0], took[1], "two clicks, one question")
	got := read(t)
	s.Require().Len(got.Questions, 2)
	s.Equal([]int{1, 2}, []int{got.OpenQuestions(), got.QuestionSeq})
	s.Greater(got.Rev, before)
	s.False(add(t, 2), "also with the sequence of now it is asked once")

	s.False(add(fresh(model.StatusDone, 0), 1))
	s.False(add(fresh(model.StatusCancelled, 0), 1))
	s.False(add(fresh(model.StatusReview, 1), 1), "another question came first")
	s.True(add(fresh(model.StatusReview, model.MaxQuestions-2), model.MaxQuestions-1), "the 30th place")
	s.False(add(fresh(model.StatusReview, model.MaxQuestions-1), model.MaxQuestions), "no 31st")
}
