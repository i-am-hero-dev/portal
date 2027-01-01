package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_ReadsATask(t *testing.T) {
	silent := func(t *taskmodel.Task, hash string) *model.Run {
		return &model.Run{ID: bson.NewObjectID(), TaskID: t.ID, State: model.RunFailed, CommitReview: &model.CommitReview{Reading: bson.NewObjectID(), ReadHash: hash, NoVerdict: true}}
	}
	for name, c := range map[string]struct {
		change func(d *epicDesk, st *commitDesk, t *taskmodel.Task)
		want   string // "" = it starts
	}{
		"it starts": {func(*epicDesk, *commitDesk, *taskmodel.Task) {}, ""},
		"an old runner": {func(d *epicDesk, _ *commitDesk, _ *taskmodel.Task) {
			d.machines[1].Status.Pipelines = []string{model.CodexPipeline, model.CodexCommits, model.CodexDecisions}
		}, "read a task before the work"},
		"twice silent on this text": {func(_ *epicDesk, st *commitDesk, t *taskmodel.Task) {
			st.before = []*model.Run{silent(t, t.TextHash()), silent(t, t.TextHash())}
		}, "gave no answer about this text"},
		"answered twice on this text": {func(_ *epicDesk, st *commitDesk, t *taskmodel.Task) {
			st.before = []*model.Run{silent(t, t.TextHash()), silent(t, t.TextHash())}
			for _, r := range st.before {
				r.CommitReview.NoVerdict = false
			}
		}, ""},
		"twice silent on an older text": {func(_ *epicDesk, st *commitDesk, t *taskmodel.Task) {
			st.before = []*model.Run{silent(t, "old"), silent(t, "old")}
		}, ""},
	} {
		s, d, st, _, in := commitSetup(t)
		d.machines[1].Status.Pipelines = append(d.machines[1].Status.Pipelines, model.CodexReadings)
		in.SHA, in.ReviewID, in.Reading = "", bson.NilObjectID, bson.NewObjectID()
		c.change(d, st, in.Task)
		err := s.Start(tenant.Set(t.Context(), "alice"), in)
		if c.want != "" {
			require.ErrorContains(t, err, c.want, name)
			assert.Nil(t, st.run, name)
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, &model.CommitReview{ReviewID: in.Reading, ProjectID: in.Task.ProjectID, Reading: in.Reading, ReadHash: in.Task.TextHash()}, st.run.CommitReview, name)
	}
}

// endedReadings says which readings were ended.
type endedReadings struct {
	mock *svcmocks.ReadingExpirer
	ids  []bson.ObjectID
}

func newEndedReadings(t *testing.T, taskID bson.ObjectID) *endedReadings {
	t.Helper()
	e := &endedReadings{mock: svcmocks.NewReadingExpirer(t)}
	e.mock.EXPECT().ExpireReading(mock.Anything, taskID, mock.Anything).RunAndReturn(func(_ context.Context, _, id bson.ObjectID) error {
		e.ids = append(e.ids, id)
		return nil
	}).Maybe()
	return e
}

func TestReadingEnds(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*taskmodel.Reading)
		ends   bool
	}{
		"without an answer":     {func(*taskmodel.Reading) {}, true},
		"after the answer":      {func(r *taskmodel.Reading) { r.Outcome = taskmodel.ReadingReady }, false},
		"ended by hand":         {func(r *taskmodel.Reading) { r.Ended = "somebody ended it" }, false},
		"replaced by a new one": {func(r *taskmodel.Reading) { r.ID = bson.NewObjectID() }, false},
	} {
		id := bson.NewObjectID()
		now := &taskmodel.Reading{ID: id}
		c.change(now)
		task := &taskmodel.Task{ID: bson.NewObjectID(), Reading: now}
		st, d, ended := newCommitDesk(t), newEndDesk(t, task), newEndedReadings(t, task.ID)
		st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), State: model.RunFailed, Reason: "its computer went away", CommitReview: &model.CommitReview{Reading: id}}
		s := &CommitReviewEnds{Runs: st.store, Tasks: d.tasks, Reviews: d.reviews, Readings: ended.mock, Comment: d.comment}
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID), name)
		if !c.ends {
			assert.Empty(t, d.said, name)
			assert.Empty(t, ended.ids, name)
			continue
		}
		assert.Equal(t, []bson.ObjectID{id}, ended.ids, name)
		require.Len(t, d.said, 1, name)
		assert.Contains(t, d.said[0], "its computer went away")
		st.run.CommitReview.NoVerdict = true
		require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
		assert.Len(t, d.said, 1, "told once")
	}
}

// The session saved its answer and ended before the comment was written.
func TestReadingEnds_FinishesASavedAnswer(t *testing.T) {
	id := bson.NewObjectID()
	st, d := newCommitDesk(t), newEndDesk(t, &taskmodel.Task{ID: bson.NewObjectID(), Reading: &taskmodel.Reading{ID: id, Answer: &taskmodel.ReadingAnswer{Outcome: taskmodel.ReadingReady}}})
	st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), State: model.RunFailed, CommitReview: &model.CommitReview{Reading: id}}
	var finished int
	fail := errors.New("the database is away")
	s := &CommitReviewEnds{Runs: st.store, Tasks: d.tasks, Reviews: d.reviews, Readings: newEndedReadings(t, d.task.ID).mock, FinishReading: func(context.Context, *taskmodel.Task) error {
		finished++
		return fail
	}}
	require.ErrorIs(t, s.RunEnded(t.Context(), "alice", st.run.ID), fail, "it is told again")
	fail = nil
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	assert.Equal(t, 2, finished)
	assert.Empty(t, d.said)
}

// answeredMeanwhile saves the answer while the end of the run looks at the task.
func answeredMeanwhile(t *testing.T, d *endDesk) *svcmocks.ReadingExpirer {
	t.Helper()
	m := svcmocks.NewReadingExpirer(t)
	m.EXPECT().ExpireReading(mock.Anything, d.task.ID, d.task.Reading.ID).RunAndReturn(func(context.Context, bson.ObjectID, bson.ObjectID) error {
		now := *d.task
		r := *now.Reading
		r.Answer = &taskmodel.ReadingAnswer{Outcome: taskmodel.ReadingReady}
		now.Reading = &r
		d.task = &now
		return nil
	}).Once()
	return m
}

func TestReadingEnds_TheAnswerCameMeanwhile(t *testing.T) {
	id := bson.NewObjectID()
	st, d := newCommitDesk(t), newEndDesk(t, &taskmodel.Task{ID: bson.NewObjectID(), Reading: &taskmodel.Reading{ID: id}})
	st.run = &model.Run{TenantID: "alice", ID: bson.NewObjectID(), State: model.RunFailed, CommitReview: &model.CommitReview{Reading: id}}
	var finished int
	s := &CommitReviewEnds{Runs: st.store, Tasks: d.tasks, Reviews: d.reviews, Readings: answeredMeanwhile(t, d), FinishReading: func(context.Context, *taskmodel.Task) error {
		finished++
		return nil
	}}
	require.NoError(t, s.RunEnded(t.Context(), "alice", st.run.ID))
	assert.Equal(t, 1, finished)
}

func TestCommitReviews_MayRead(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	ctx := tenant.Set(t.Context(), "alice")
	require.ErrorContains(t, s.MayRead(ctx, in.Task), "read a task before the work")
	d.machines[1].Status.Pipelines = append(d.machines[1].Status.Pipelines, model.CodexReadings)
	require.NoError(t, s.MayRead(ctx, in.Task))
	assert.Nil(t, st.run, "it starts nothing")
}
