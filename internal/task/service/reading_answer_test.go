package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// Only the reading that is asked takes an answer, and what was saved first stands.
func TestSaveAnswer_OnlyOfTheReaderAsked(t *testing.T) {
	id := bson.NewObjectID()
	saved := &model.ReadingAnswer{Outcome: model.ReadingReady}
	for name, c := range map[string]struct {
		stored *model.Reading
		want   error
	}{
		"saved now":       {&model.Reading{ID: id, SessionID: "codex-1", Answer: saved}, nil},
		"a repeat":        {&model.Reading{ID: id, SessionID: "codex-1", Outcome: model.ReadingReady}, nil},
		"another outcome": {&model.Reading{ID: id, SessionID: "codex-1", Outcome: model.ReadingBack}, task.ErrReadingNotYours},
		"replaced":        {&model.Reading{ID: bson.NewObjectID(), SessionID: "codex-1"}, task.ErrReadingNotYours},
		"another session": {&model.Reading{ID: id, SessionID: "codex-2"}, task.ErrReadingNotYours},
		"ended":           {&model.Reading{ID: id, SessionID: "codex-1", Ended: "no computer is on"}, task.ErrReadingNotYours},
	} {
		t.Run(name, func(t *testing.T) {
			r := newReadingRig(t)
			r.task.Reading = c.stored
			r.store.EXPECT().SaveAnswer(mock.Anything, r.task.ID, id, "codex-1", saved).Return(false, nil).Once()
			got, err := r.svc.SaveAnswer(r.ctx, r.task.ID, id, "codex-1", saved)
			require.ErrorIs(t, err, c.want)
			assert.Equal(t, c.want == nil, got != nil)
		})
	}
}

// The saved answer counts once.
func TestPublishAnswer(t *testing.T) {
	r := newReadingRig(t)
	id := bson.NewObjectID()
	require.ErrorIs(t, r.svc.PublishAnswer(r.ctx, r.task.ID, id), task.ErrReadingNotYours, "none")
	r.task.Reading = &model.Reading{ID: id, Answer: &model.ReadingAnswer{Outcome: model.ReadingBack}}
	r.store.EXPECT().PublishAnswer(mock.Anything, r.task.ID, id, model.ReadingBack, mock.Anything).Return(true, nil).Once()
	require.NoError(t, r.svc.PublishAnswer(r.ctx, r.task.ID, id))
	r.task.Reading.Outcome = model.ReadingBack
	require.NoError(t, r.svc.PublishAnswer(r.ctx, r.task.ID, id), "published already")
}

// The end of a reading that is over says so only for one that was answered. Readers of a
// task that was worked on are not waited for, and the first hand-out is recorded.
func TestReadings_EndAndNoReader(t *testing.T) {
	r := newReadingRig(t)
	id, project := bson.NewObjectID(), bson.NewObjectID()
	r.task.Reading = &model.Reading{ID: id, Outcome: model.ReadingReady}
	r.store.EXPECT().EndReading(mock.Anything, r.task.ID, id, "why", false, mock.Anything).Return(false, nil).Once()
	require.ErrorIs(t, r.svc.EndReading(r.ctx, r.task.ID, id, "why", false), task.ErrReadAlready)

	r.store.EXPECT().ExpireReading(mock.Anything, r.task.ID, id, mock.Anything).Return(true, nil).Once()
	require.NoError(t, r.svc.ExpireReading(r.ctx, r.task.ID, id))

	r.store.EXPECT().FindNoReader(mock.Anything, project).Return([]model.Task{{Key: "WORK-1"}, {Key: "WORK-2", FirstHandOut: &model.HandedOut{}}}, nil).Once()
	waits, err := r.svc.NoReader(r.ctx, project)
	require.NoError(t, err)
	require.Len(t, waits, 1)
	assert.Equal(t, "WORK-1", waits[0].Key)

	skipped := &model.ReadingSkip{Tier: "fix"}
	r.store.EXPECT().SetFirstHandOut(mock.Anything, r.task.ID, mock.MatchedBy(func(h *model.HandedOut) bool { return h.Skipped == skipped && !h.At.IsZero() })).Return(true, nil).Once()
	require.NoError(t, r.svc.HandedOut(r.ctx, r.task.ID, skipped))
}
