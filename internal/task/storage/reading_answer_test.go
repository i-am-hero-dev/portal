//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// The tier of a reader goes with the text that it read.
func (s *TaskStorageSuite) TestApplyReadPrediction() {
	ctx := tenantCtx("tenant-reading-tier")
	t := s.newTask("tenant-reading-tier", "RT-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	r := reading("h", "s", handoffNow.Add(time.Hour))
	_, err := s.store.SetReading(ctx, t, r, handoffNow)
	s.Require().NoError(err)
	seen, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	apply := func(t *model.Task) bool {
		ok, aerr := s.store.ApplyReadPrediction(ctx, t, "g1", &tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{"fix"}})
		s.Require().NoError(aerr)
		return ok
	}
	other := *seen
	other.Reading = reading("h", "s", handoffNow)
	s.False(apply(&other), "another reading")
	edited := *seen
	edited.Description = "Another scope"
	s.Require().NoError(s.store.Update(ctx, &edited))
	s.False(apply(seen), "the task was edited since")
	seen, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(seen.Tier == nil || seen.Tier.StartedGen == "", "an older prediction may still write")
	seen, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(apply(seen))
	seen, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("g1", seen.Tier.StartedGen)
	s.True(apply(seen), "a repeat")
	s.Require().Len(seen.Tier.History, 1)
	s.True(seen.Tier.PredictedByReader)
	_, err = s.store.MarkPredictionStarted(ctx, t.ID, "g2")
	s.Require().NoError(err)
	ok, err := s.store.ApplyPredictedIfNewer(ctx, t.ID, "g2", &tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{"fix"}})
	s.Require().NoError(err)
	s.True(ok)
	seen, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.False(seen.Tier.PredictedByReader, "the predictor said it now")
}

// The session saved its answer and was gone before it counted.
func (s *TaskStorageSuite) TestReading_ASavedAnswerRunsOut() {
	ctx := tenantCtx("tenant-reading-saved")
	t := s.newTask("tenant-reading-saved", "RV-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	r := reading("h", "s1", handoffNow.Add(time.Hour))
	_, err := s.store.SetReading(ctx, t, r, handoffNow)
	s.Require().NoError(err)
	_, err = s.store.SaveAnswer(ctx, t.ID, r.ID, "s1", &model.ReadingAnswer{Outcome: model.ReadingReady})
	s.Require().NoError(err)
	ok, err := s.store.ExpireReading(ctx, t.ID, r.ID, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "it has its answer")
	seen, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	next := reading("h", "s2", handoffNow.Add(4*time.Hour))
	ok, err = s.store.SetReading(ctx, seen, next, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "it may still be sent again")
	ok, err = s.store.SetReading(ctx, seen, next, handoffNow.Add(2*time.Hour))
	s.Require().NoError(err)
	s.True(ok, "its time is over")
	ok, err = s.store.PublishAnswer(ctx, t.ID, r.ID, model.ReadingReady, handoffNow.Add(2*time.Hour))
	s.Require().NoError(err)
	s.False(ok, "the replaced one")
}

// Who starts the next reading made it from the one it saw. A back that came since is not lost.
func (s *TaskStorageSuite) TestReading_AStartThatDidNotSeeTheBack() {
	ctx := tenantCtx("tenant-reading-back")
	t := s.newTask("tenant-reading-back", "RB-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	r := reading("hA", "s1", handoffNow.Add(time.Hour))
	_, err := s.store.SetReading(ctx, t, r, handoffNow)
	s.Require().NoError(err)
	look := func() *model.Task {
		now, ferr := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(ferr)
		return now
	}
	start := func(seen *model.Task) bool {
		next := reading("hB", "s2", handoffNow.Add(time.Hour))
		seen.Reading.Next(next)
		ok, serr := s.store.SetReading(ctx, seen, next, handoffNow)
		s.Require().NoError(serr)
		return ok
	}
	running := look()
	_, err = s.store.SaveAnswer(ctx, t.ID, r.ID, "s1", &model.ReadingAnswer{Outcome: model.ReadingBack})
	s.Require().NoError(err)
	saved := look()
	s.True(saved.Reading.SentBack)
	s.False(start(running), "the back was saved since")
	_, err = s.store.PublishAnswer(ctx, t.ID, r.ID, model.ReadingBack, handoffNow)
	s.Require().NoError(err)
	s.False(start(saved), "it counts since")
	s.True(start(look()))
	s.True(look().Reading.SentBack, "the next reading knows of it")
	_, err = s.store.EndReading(ctx, t.ID, look().Reading.ID, "no computer is on", true, handoffNow)
	s.Require().NoError(err)
	s.True(look().Reading.Holds(handoffNow))
}
