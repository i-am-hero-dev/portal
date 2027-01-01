//go:build integration

package storage_test

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// parked stores a critical task in progress whose claim waits, and returns it as it is read.
func (s *TaskStorageSuite) parked(ctx context.Context, tenantID, key string) *model.Task {
	now := utc.Now().Truncate(time.Millisecond)
	t := s.newTask(tenantID, key, bson.NewObjectID())
	t.Status, t.Priority = model.StatusInProgress, model.PriorityCritical
	s.Require().NoError(s.store.Create(ctx, t))
	c := &model.Claim{ActorID: "tok#1-2-3", ActorType: "agent", ClaimedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour), Beats: []time.Time{now}, Waits: &model.ClaimWait{For: "CI run 12", At: now.Add(-20 * time.Minute)}}
	ok, err := s.store.SetClaim(ctx, t.ID, c, now)
	s.Require().NoError(err)
	s.Require().True(ok)
	return s.read(ctx, t.ID)
}

func (s *TaskStorageSuite) read(ctx context.Context, id bson.ObjectID) *model.Task {
	t, err := s.store.FindByID(ctx, id)
	s.Require().NoError(err)
	return t
}

func (s *TaskStorageSuite) releaseWait(ctx context.Context, seen *model.Task) error {
	return s.store.ReleaseWait(ctx, seen, model.NewWaitRelease(seen.Claim, "s1"),
		&model.StatusChange{From: seen.Status, To: model.StatusTodo, ChangedBy: "system"}, &model.ClaimEvent{Action: model.ClaimActionReleased})
}

func (s *TaskStorageSuite) TestReleaseWait_WhatChangedMeanwhile() {
	const tenantID = "tenant-parked"
	ctx, now := tenantCtx(tenantID), utc.Now().Truncate(time.Millisecond)
	for name, tc := range map[string]struct {
		set      bson.M
		released bool
	}{
		"nothing":                    {bson.M{"title": "another title"}, true},
		"the hook renewed the claim": {bson.M{"claim.expiresAt": now.Add(2 * time.Hour), "claim.beats": bson.A{now}}, true},
		"other words, same time":     {bson.M{"claim.waits.for": "CI run 13"}, false},
		"a new wait":                 {bson.M{"claim.waits.at": now}, false},
		"it goes on":                 {bson.M{"claim.waits": nil}, false},
		"handed over":                {bson.M{"status": model.StatusReview}, false},
		"closed":                     {bson.M{"status": model.StatusDone}, false},
		"on hold":                    {bson.M{"status": model.StatusHold, "heldFrom": model.StatusInProgress}, false},
		"another priority":           {bson.M{"priority": model.PriorityMedium}, false},
		"it ran out":                 {bson.M{"claim.expiresAt": now.Add(-time.Second)}, false},
		"claimed anew by the same":   {bson.M{"claim.claimedAt": now}, false},
		"another holder":             {bson.M{"claim.actorID": "tok#1-2-4"}, false},
		"deleted":                    {bson.M{"deletedAt": now}, false},
	} {
		s.Run(name, func() {
			seen := s.parked(ctx, tenantID, "PARK-"+bson.NewObjectID().Hex())
			_, err := s.ses.Collection("tasks").UpdateByID(ctx, seen.ID, bson.M{"$set": tc.set})
			s.Require().NoError(err)
			err = s.releaseWait(ctx, seen)
			var got model.Task
			s.Require().NoError(s.ses.Collection("tasks").FindOne(ctx, bson.M{"_id": seen.ID}).Decode(&got))
			if tc.released {
				s.Require().NoError(err)
				s.Nil(got.Claim)
				s.Equal(model.StatusTodo, got.Status)
				return
			}
			s.Require().ErrorIs(err, task.ErrTaskChanged)
			s.NotNil(got.Claim)
			s.Empty(got.WaitReleases)
			s.Empty(got.StatusHistory)
		})
	}
}

// Somebody read the task before the release and saves the whole of it after.
func (s *TaskStorageSuite) TestReleaseWait_AnEarlierReadIsNotSaved() {
	ctx := tenantCtx("tenant-parked-save")
	seen := s.parked(ctx, "tenant-parked-save", "PARK-1")
	mine := s.read(ctx, seen.ID)
	mine.PendingRev = new(mine.Rev)
	s.Require().NoError(s.releaseWait(ctx, seen))
	s.Require().ErrorIs(s.store.Update(ctx, mine), task.ErrTaskChanged)
	s.Equal(model.StatusTodo, s.read(ctx, seen.ID).Status)
}

// A task from before the counter, the claim log and the claim starts.
func (s *TaskStorageSuite) TestReleaseWait_AnOldTask() {
	ctx := tenantCtx("tenant-parked-old")
	seen := s.parked(ctx, "tenant-parked-old", "PARK-1")
	_, err := s.ses.Collection("tasks").UpdateByID(ctx, seen.ID, bson.M{"$unset": bson.M{"rev": "", "claimLog": "", "claimStarts": "", "statusHistory": "", "lastStatusChangeAt": ""}})
	s.Require().NoError(err)
	s.Require().NoError(s.releaseWait(ctx, seen))
	got := s.read(ctx, seen.ID)
	s.EqualValues(1, got.Rev)
	s.Len(got.StatusHistory, 1)
	s.Len(got.ClaimLog, 1)
	s.Require().Len(got.WaitReleases, 1)
	s.WithinDuration(utc.Now(), got.WaitReleases[0].At, time.Minute)
	s.Require().NoError(s.store.WaitReleaseDone(ctx, seen.ID, bson.NewObjectID()))
	s.Len(s.read(ctx, seen.ID).WaitReleases, 1, "another release")
	s.Require().NoError(s.store.WaitReleaseDone(ctx, seen.ID, got.WaitReleases[0].ID))
	s.Empty(s.read(ctx, seen.ID).WaitReleases)
}

// The holder claims again: it read its claim before the release and writes after it. The
// write is refused, so the claim does not come back on a task in todo.
func (s *TaskStorageSuite) TestReleaseWait_BeforeTheClaimOfTheHolder() {
	ctx := tenantCtx("tenant-parked-again")
	seen := s.parked(ctx, "tenant-parked-again", "PARK-1")
	again := *seen.Claim
	again.Waits, again.Beats = nil, append(again.Beats, utc.Now())
	s.Require().NoError(s.releaseWait(ctx, seen))
	ok, err := s.store.SetClaim(ctx, seen.ID, &again, utc.Now())
	s.Require().NoError(err)
	s.False(ok)
	s.Nil(s.read(ctx, seen.ID).Claim)
}

func (s *TaskStorageSuite) TestUndoneWaitReleases_UntilDone() {
	ctx := tenantCtx("tenant-parked-undone")
	seen := s.parked(ctx, "tenant-parked-undone", "PARK-1")
	listed := func() bool {
		got, err := s.store.UndoneWaitReleases(ctx)
		s.Require().NoError(err)
		return slices.ContainsFunc(got, func(t *model.Task) bool { return t.ID == seen.ID })
	}
	s.False(listed())
	s.Require().NoError(s.releaseWait(ctx, seen))
	s.True(listed())
	s.Require().NoError(s.store.WaitReleaseDone(ctx, seen.ID, s.read(ctx, seen.ID).WaitReleases[0].ID))
	s.False(listed())
}
