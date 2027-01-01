//go:build integration

package storage_test

import (
	"sync"
	"sync/atomic"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func reading(hash, session string, until time.Time) *model.Reading {
	return &model.Reading{ID: bson.NewObjectID(), Hash: hash, SessionID: session, StartedAt: handoffNow, ExpiresAt: until}
}

// Of many starts for one text at the same moment one wins.
func (s *TaskStorageSuite) TestReading_TwoStartsAtOnce() {
	ctx := tenantCtx("tenant-reading-race")
	t := s.newTask("tenant-reading-race", "RR-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			ok, err := s.store.SetReading(ctx, t, reading("h1", "s", handoffNow.Add(time.Hour)), handoffNow)
			s.NoError(err)
			if ok {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	s.EqualValues(1, won.Load())
}

// What may replace a reading, and what an old id can still change.
func (s *TaskStorageSuite) TestReading_WhatReplacesIt() {
	ctx := tenantCtx("tenant-reading-next")
	t := s.newTask("tenant-reading-next", "RN-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	later := handoffNow.Add(time.Hour)
	set := func(r *model.Reading, want bool, why string) {
		now, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		ok, err := s.store.SetReading(ctx, now, r, handoffNow)
		s.Require().NoError(err)
		s.Equal(want, ok, why)
	}
	say := func(id bson.ObjectID, session, outcome string) (bool, error) {
		return s.store.SaveAnswer(ctx, t.ID, id, session, &model.ReadingAnswer{Outcome: outcome, Notes: "n", Gen: "g"})
	}
	first := reading("h1", "s1", later)
	set(first, true, "none yet")
	set(reading("h1", "s2", later), false, "the same text is being read")
	other := reading("h2", "s1", later) // the same session
	set(other, true, "another text")

	ok, err := say(first.ID, "s1", model.ReadingReady)
	s.Require().NoError(err)
	s.False(ok, "the late answer of a replaced one")
	ok, err = say(other.ID, "s2", model.ReadingReady)
	s.Require().NoError(err)
	s.False(ok, "another session")
	ok, err = s.store.ExpireReading(ctx, t.ID, first.ID, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "the end of a replaced one")

	longer := handoffNow.Add(9 * time.Hour)
	s.Require().NoError(s.store.ExtendReviewHold(ctx, t.ID, first.ID, longer))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(got.Reading.ExpiresAt.Equal(later), "the wait of a replaced one")
	s.Require().NoError(s.store.ExtendReviewHold(ctx, t.ID, other.ID, longer))
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.True(got.Reading.ExpiresAt.Equal(longer), "its run waits for a usage limit")
	ok, err = s.store.ExpireReading(ctx, t.ID, other.ID, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.ExpireReading(ctx, t.ID, other.ID, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "the end is told once")
	again := reading("h2", "s3", later)
	set(again, true, "the same text after a reader that is gone")

	ok, err = say(again.ID, "s3", model.ReadingBack)
	s.Require().NoError(err)
	s.True(ok)
	ok, err = say(again.ID, "s3", model.ReadingReady)
	s.Require().NoError(err)
	s.False(ok, "a saved answer is not replaced")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Empty(got.Reading.Outcome, "it does not count yet")
	for _, outcome := range []string{model.ReadingReady, model.ReadingBack, model.ReadingBack} {
		ok, err = s.store.PublishAnswer(ctx, t.ID, again.ID, outcome, handoffNow)
		s.Require().NoError(err)
		s.Equal(outcome == model.ReadingBack && got.Reading.Outcome == "", ok, "once, and as it was saved")
		got, err = s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
	}
	s.Nil(got.Reading.Answer)
	for _, end := range []func() (bool, error){
		func() (bool, error) { return s.store.ExpireReading(ctx, t.ID, again.ID, handoffNow) },
		func() (bool, error) { return s.store.EndReading(ctx, t.ID, again.ID, "x", true, handoffNow) },
	} {
		ok, err = end()
		s.Require().NoError(err)
		s.False(ok, "an answered one does not end")
	}
	set(reading("h2", "s4", handoffNow.Add(2*time.Hour)), false, "that text has its answer")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(model.ReadingBack, got.Reading.Outcome)
}

// A general update of a task that was read before must not take the records back.
func (s *TaskStorageSuite) TestReading_KeptByAnUpdate() {
	ctx := tenantCtx("tenant-reading-kept")
	t := s.newTask("tenant-reading-kept", "RK-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	old, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	ok, err := s.store.SetReading(ctx, t, reading("h1", "s1", handoffNow.Add(time.Hour)), handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	skipped := &model.HandedOut{At: handoffNow, Skipped: &model.ReadingSkip{Tier: "fix"}}
	for _, want := range []bool{true, false} {
		ok, err = s.store.SetFirstHandOut(ctx, t.ID, skipped)
		s.Require().NoError(err)
		s.Equal(want, ok)
		skipped = &model.HandedOut{At: handoffNow}
	}
	old.Title = "changed"
	s.Require().NoError(s.store.Update(ctx, old))
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NotNil(got.Reading)
	s.Require().NotNil(got.FirstHandOut)
	s.Equal("fix", got.FirstHandOut.Skipped.Tier)
}

// A start by somebody who saw the task before another start, or before an edit.
func (s *TaskStorageSuite) TestReading_AStaleStart() {
	ctx := tenantCtx("tenant-reading-stale")
	t := s.newTask("tenant-reading-stale", "RS-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	later := handoffNow.Add(time.Hour)
	look := func() *model.Task {
		now, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return now
	}
	start := func(seen *model.Task, hash string) bool {
		ok, err := s.store.SetReading(ctx, seen, reading(hash, "s", later), handoffNow)
		s.Require().NoError(err)
		return ok
	}
	first := look()
	s.True(start(look(), "hB"))
	s.False(start(first, "hA"), "another start came first")
	s.Equal("hB", look().Reading.Hash)
	second := look()
	s.True(start(look(), "hD"))
	s.False(start(second, "hE"), "another one replaced the reading it saw")
	s.Equal("hD", look().Reading.Hash)

	seen := look()
	edited := look()
	edited.Title = "Another title"
	s.Require().NoError(s.store.Update(ctx, edited))
	s.False(start(seen, "hC"), "the task was edited since")
	s.True(start(look(), "hC"))
}

// The answer of a reading that was ended counts no more, and the task still shows that
// it needs one.
func (s *TaskStorageSuite) TestReading_Ended() {
	ctx := tenantCtx("tenant-reading-ended")
	t := s.newTask("tenant-reading-ended", "RE-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	r := reading("h", "s", handoffNow.Add(time.Hour))
	ok, err := s.store.SetReading(ctx, t, r, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.EndReading(ctx, t.ID, r.ID, "no computer is on", true, handoffNow)
	s.Require().NoError(err)
	s.True(ok)
	ok, err = s.store.SaveAnswer(ctx, t.ID, r.ID, "s", &model.ReadingAnswer{Outcome: model.ReadingReady})
	s.Require().NoError(err)
	s.False(ok)
	waits, err := s.store.FindNoReader(ctx, t.ProjectID)
	s.Require().NoError(err)
	s.Require().Len(waits, 1)
	s.Equal("no computer is on", waits[0].Reading.Ended)
	ok, err = s.store.SetReaders(ctx, t.ID, bson.NewObjectID(), []string{"x"}, nil)
	s.Require().NoError(err)
	s.False(ok, "another reading")
}
