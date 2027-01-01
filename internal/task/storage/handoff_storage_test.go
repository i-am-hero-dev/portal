//go:build integration

package storage_test

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg/mgtest"
)

// Of many callers at the same moment exactly one gets each record.
func (s *TaskStorageSuite) TestHandoff_OneWinnerOfARace() {
	ctx := tenantCtx("tenant-handoff-race")
	t := s.newTask("tenant-handoff-race", "HR-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	var assigned, reviewing atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			ok, err := s.assignAsRead(ctx, t, assignment("s", handoffNow.Add(time.Hour)), nil, handoffNow)
			s.NoError(err)
			if ok {
				assigned.Add(1)
			}
			ok, err = s.store.SetReviewHold(ctx, t.ID, reviewHold(handoffNow.Add(time.Hour)), nil, handoffNow)
			s.NoError(err)
			if ok {
				reviewing.Add(1)
			}
		})
	}
	wg.Wait()
	s.EqualValues(1, assigned.Load())
	s.EqualValues(1, reviewing.Load())
}

// An expired record gives way to a new one, and a late change to the old one
// leaves the new one alone.
func (s *TaskStorageSuite) TestHandoff_ExpiredIsReplacedAndOldIDChangesNothing() {
	ctx := tenantCtx("tenant-handoff-exp")
	t := s.newTask("tenant-handoff-exp", "HE-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	old, next := assignment("s-old", handoffNow), assignment("s-new", handoffNow.Add(time.Hour))
	for _, a := range []*model.Assignment{old, next} {
		ok, err := s.assignAsRead(ctx, t, a, nil, handoffNow)
		s.Require().NoError(err)
		s.Require().True(ok)
	}
	ok, err := s.store.ClearAssignment(ctx, t.ID, old, model.EndWithdrawn, handoffNow)
	s.Require().NoError(err)
	s.False(ok)
	ok, err = s.store.RefuseAssignment(ctx, t.ID, old.ID, nil, handoffNow)
	s.Require().NoError(err)
	s.False(ok)
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal("s-new", got.Assignment.SessionID)
	s.Empty(got.Refusals)
}

// A claim ends the assignment; while it is active there is no new one. A
// plain task edit made from an older read keeps both records.
func (s *TaskStorageSuite) TestHandoff_ClaimEndsAssignmentAndEditKeepsRecords() {
	ctx := tenantCtx("tenant-handoff-claim")
	t := s.newTask("tenant-handoff-claim", "HC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	ok, err := s.assignAsRead(ctx, t, assignment("s", handoffNow.Add(time.Hour)), nil, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	ok, err = s.store.SetReviewHold(ctx, t.ID, reviewHold(handoffNow.Add(time.Hour)), nil, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)

	s.Require().NoError(s.store.Update(ctx, t)) // t was read before both
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.NotNil(got.Assignment)
	s.NotNil(got.ReviewHold)
	s.Equal(got.ReviewHold.SHA, got.StartedReviewSHA(got.ReviewHold.ID.Hex()))
	s.NotEmpty(got.ReviewHold.SHA)
	s.Empty(got.StartedReviewSHA(bson.NewObjectID().Hex()))

	lease := &model.Claim{ActorID: "a", ActorType: "agent", ClaimedAt: handoffNow, ExpiresAt: handoffNow.Add(time.Hour)}
	ok, err = s.store.SetClaim(ctx, t.ID, lease, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Nil(got.Assignment)
	s.NotNil(got.ReviewHold, "a claim does not end a review")
	ok, err = s.assignAsRead(ctx, t, assignment("s2", handoffNow.Add(time.Hour)), nil, handoffNow)
	s.Require().NoError(err)
	s.False(ok, "the task is claimed")
}

// Work in flight comes from the two small indexes; closed tasks and other
// tenants stay out.
func (s *TaskStorageSuite) TestPlan_InFlight() {
	const tid = "tenant-handoff-plan"
	ctx := tenantCtx(tid)
	project := bson.NewObjectID()
	add := func(tenantID, key, status string) *model.Task {
		t := s.newTask(tenantID, key, project)
		t.Status = status
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		return t
	}
	for i := range 40 { // no record
		add(tid, fmt.Sprintf("HN-%d", i), "todo")
	}
	waiting, reviewed, closed, foreign := add(tid, "HP-2", "todo"), add(tid, "HP-3", "review"), add(tid, "HP-4", "review"), add("other", "HP-5", "todo")
	for _, t := range []*model.Task{waiting, foreign} {
		_, err := s.store.SetAssignment(tenantCtx(t.TenantID), t, assignment("s", handoffNow), nil, handoffNow)
		s.Require().NoError(err)
	}
	for _, t := range []*model.Task{reviewed, closed} {
		_, err := s.store.SetReviewHold(ctx, t.ID, reviewHold(handoffNow), nil, handoffNow)
		s.Require().NoError(err)
	}
	_, err := s.store.SetReviewHold(ctx, waiting.ID, reviewHold(handoffNow), nil, handoffNow) // both records: listed once
	s.Require().NoError(err)
	closed.Status = model.StatusDone
	s.Require().NoError(s.store.Update(ctx, closed))
	ops := s.plans(func() {
		got, findErr := s.store.FindInFlight(ctx, &project, handoffNow, 10)
		s.Require().NoError(findErr)
		s.Require().Len(got, 2)
		s.Equal([]string{"HP-2", "HP-3"}, []string{got[0].Key, got[1].Key})
	})
	mgtest.RequireIndex(s.T(), ops[:1], "tenantID: 1, assignment.expiresAt: 1")
	mgtest.RequireIndex(s.T(), ops[1:], "tenantID: 1, reviewHold.expiresAt: 1")
	set := func(key string, until time.Time) {
		_, setErr := s.ses.Collection("tasks").UpdateOne(ctx, bson.D{{Key: "tenantID", Value: tid}, {Key: "key", Value: key}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "claim", Value: model.Claim{ActorID: "a", ExpiresAt: until}}}}})
		s.Require().NoError(setErr)
	}
	set("HN-1", handoffNow.Add(time.Hour))
	set("HN-2", handoffNow.Add(-time.Hour)) // ran out
	set("HP-4", handoffNow.Add(time.Hour))  // closed
	ops = s.plans(func() {
		got, findErr := s.store.FindClaimed(ctx, project, handoffNow, 10)
		s.Require().NoError(findErr)
		s.Require().Len(got, 1)
		s.Equal("HN-1", got[0].Key)
	})
	mgtest.RequireIndex(s.T(), ops, "tenantID: 1, claim.expiresAt: 1")
	ok, err := s.store.SetReviewHold(ctx, closed.ID, reviewHold(handoffNow.Add(time.Hour)), nil, handoffNow.Add(time.Minute))
	s.Require().NoError(err)
	s.True(ok, "the commit of a closed task may hold the release")
	got, err := s.store.FindInFlight(ctx, &project, handoffNow.Add(time.Minute), 10)
	s.Require().NoError(err)
	s.Require().Len(got, 3, "a closed task is in flight while its review runs")
	s.Equal("HP-4", got[2].Key)
}

// A review whose reviewer waits lasts longer, never shorter, and only itself.
func (s *TaskStorageSuite) TestExtendReviewHold() {
	ctx := tenantCtx("tenant-handoff-extend")
	t := s.newTask("tenant-handoff-extend", "HX-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	hold := reviewHold(handoffNow.Add(2 * time.Hour))
	ok, err := s.store.SetReviewHold(ctx, t.ID, hold, nil, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)
	ends := func(id bson.ObjectID, until time.Time) time.Time {
		s.Require().NoError(s.store.ExtendReviewHold(ctx, t.ID, id, until))
		got, err := s.store.FindByID(ctx, t.ID)
		s.Require().NoError(err)
		return got.ReviewHold.ExpiresAt.UTC()
	}
	s.Equal(handoffNow.Add(6*time.Hour), ends(hold.ID, handoffNow.Add(6*time.Hour)))
	s.Equal(handoffNow.Add(6*time.Hour), ends(hold.ID, handoffNow.Add(3*time.Hour)))
	s.Equal(handoffNow.Add(6*time.Hour), ends(bson.NewObjectID(), handoffNow.Add(9*time.Hour)))
}

// Which reviews a task had is found by their ids, over the index, in the caller's
// tenant only; a closed task counts too.
func (s *TaskStorageSuite) TestPlan_StartedReviews() {
	ctx := tenantCtx("tenant-started")
	t, foreign := s.newTask("tenant-started", "SR-1", bson.NewObjectID()), s.newTask("tenant-started-2", "SR-2", bson.NewObjectID())
	t.Status = model.StatusDone
	first, second, other := reviewHold(handoffNow), reviewHold(handoffNow.Add(time.Hour)), reviewHold(handoffNow)
	s.Require().NoError(s.store.Create(ctx, t))
	s.Require().NoError(s.store.Create(tenantCtx("tenant-started-2"), foreign))
	for _, r := range []*model.ReviewHold{first, second} {
		ok, err := s.store.SetReviewHold(ctx, t.ID, r, nil, handoffNow)
		s.Require().NoError(err)
		s.Require().True(ok)
	}
	for i := range 40 { // never reviewed
		s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-started", fmt.Sprintf("SN-%d", i), bson.NewObjectID())))
	}
	_, err := s.store.SetReviewHold(tenantCtx("tenant-started-2"), foreign.ID, other, nil, handoffNow)
	s.Require().NoError(err)
	ops := s.plans(func() {
		got, findErr := s.store.FindStartedReviews(ctx, []bson.ObjectID{first.ID, second.ID, other.ID})
		s.Require().NoError(findErr)
		s.Require().Len(got, 1)
		s.Equal(second.ID, got[0].ReviewHold.ID)
		s.NotEmpty(got[0].StartedReviewSHA(first.ID.Hex()))
	})
	mgtest.RequireIndex(s.T(), ops, "tenantID: 1, startedReviews.id: 1")
}

// The first start of a commit stays when its review ended or expired and is started again.
func (s *TaskStorageSuite) TestSetReviewHold_KeepsTheFirstStart() {
	ctx := tenantCtx("tenant-first-start")
	t := s.newTask("tenant-first-start", "FS-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	x, y := strings.Repeat("a", 40), strings.Repeat("b", 40)
	start := func(sha string, hour int) *model.ReviewHold {
		at := handoffNow.Add(time.Duration(hour) * time.Hour)
		r := &model.ReviewHold{ID: bson.NewObjectID(), SHA: sha, Reviewer: "Opus", StartedAt: at, ExpiresAt: at.Add(30 * time.Minute)}
		ok, err := s.store.SetReviewHold(ctx, t.ID, r, nil, at)
		s.Require().NoError(err)
		s.Require().True(ok)
		return r
	}
	ended := start(x, 0)
	ok, err := s.store.ClearReviewHold(ctx, t.ID, ended.ID, nil)
	s.Require().NoError(err)
	s.Require().True(ok)
	start(x, 1) // expires
	start(y, 2)
	start(x, 3)
	refused, err := s.store.SetReviewHold(ctx, t.ID, &model.ReviewHold{ID: bson.NewObjectID(), SHA: strings.Repeat("c", 40), StartedAt: handoffNow}, nil, handoffNow.Add(3*time.Hour))
	s.Require().NoError(err)
	s.False(refused, "the review of x goes on")

	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().NoError(s.store.Update(ctx, got), "a plain task update keeps them")
	got, err = s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Require().Len(got.ReviewStarts, 2)
	s.True(handoffNow.Equal(got.ReviewStarts[x]), got.ReviewStarts[x])
	s.True(handoffNow.Add(2*time.Hour).Equal(got.ReviewStarts[y]), got.ReviewStarts[y])
}
