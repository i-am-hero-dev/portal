//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// An assignment is ended as declined only while the task is as it was seen: what
// changed between the read and the write keeps it, and it ends once.
func (s *TaskStorageSuite) TestDeclineAssignment_WhatChangedMeanwhile() {
	const tenantID = "tenant-decline"
	ctx, now := tenantCtx(tenantID), utc.Now().Truncate(time.Millisecond)
	for name, tc := range map[string]struct {
		set   bson.M
		ended bool
	}{
		"nothing":        {bson.M{"title": "another title"}, true},
		"claimed":        {bson.M{"claim": model.Claim{ActorID: "bob", ExpiresAt: now.Add(time.Hour)}}, false},
		"assigned anew":  {bson.M{"assignment.id": bson.NewObjectID()}, false},
		"a question":     {bson.M{"questions": bson.A{model.Question{ID: "Q1", AskedAt: now}}}, false},
		"on hold":        {bson.M{"status": model.StatusHold}, false},
		"handed over":    {bson.M{"status": model.StatusReview}, false},
		"done":           {bson.M{"status": model.StatusDone}, false},
		"ran out itself": {bson.M{"assignment.expiresAt": now.Add(-time.Second)}, false},
	} {
		s.Run(name, func() {
			t := s.newTask(tenantID, "DECL-"+bson.NewObjectID().Hex(), bson.NewObjectID())
			t.Assignment = &model.Assignment{ID: bson.NewObjectID(), SessionID: "one", AssignedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
			s.Require().NoError(s.store.Create(ctx, t))
			d := &model.Decline{Assignment: t.Assignment.ID, At: now}
			_, err := s.ses.Collection("tasks").UpdateByID(ctx, t.ID, bson.M{"$set": tc.set})
			s.Require().NoError(err)
			ok, err := s.store.DeclineAssignment(ctx, t.ID, d)
			s.Require().NoError(err)
			s.Equal(tc.ended, ok)
			got := s.read(ctx, t.ID)
			if !tc.ended {
				s.NotNil(got.Assignment)
				s.Empty(got.Refusals)
				return
			}
			s.Nil(got.Assignment)
			s.Equal(model.EndDeclined, got.LastAssignmentEnd.How)
			ok, err = s.store.DeclineAssignment(ctx, t.ID, d)
			s.Require().NoError(err)
			s.False(ok, "two looks read the same assignment: one of them ends it")
			refusals := s.read(ctx, t.ID).Refusals
			s.Require().Len(refusals, 1)
			s.True(refusals[0].Declined)
			s.Equal("one", refusals[0].SessionID)
		})
	}
}

// A silent end is told apart from a declined one, and ends the assignment once.
func (s *TaskStorageSuite) TestDeclineAssignment_Silent() {
	const tenantID = "tenant-silent"
	ctx, now := tenantCtx(tenantID), utc.Now().Truncate(time.Millisecond)
	t := s.newTask(tenantID, "SIL-1", bson.NewObjectID())
	t.Assignment = &model.Assignment{ID: bson.NewObjectID(), SessionID: "one", AssignedAt: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	s.Require().NoError(s.store.Create(ctx, t))
	d := &model.Decline{Assignment: t.Assignment.ID, At: now, Silent: true}
	for _, want := range []bool{true, false} {
		ok, err := s.store.DeclineAssignment(ctx, t.ID, d)
		s.Require().NoError(err)
		s.Equal(want, ok)
	}
	got := s.read(ctx, t.ID)
	s.Nil(got.Assignment)
	s.Equal(model.EndSilent, got.LastAssignmentEnd.How)
	s.Require().Len(got.Refusals, 1)
	s.True(got.Refusals[0].Silent)
	s.False(got.Refusals[0].Declined)
}
