//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// HERO-286: run scope and approval round trip; FindScheduledRuns finds
// only open repeating tasks with an approval whose defer date has come,
// in the caller's tenant.
func (s *TaskStorageSuite) TestRunScopeApprovalAndScheduled() {
	ctx := tenantCtx("tenant-sched")
	now := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)
	later := now.Add(24 * time.Hour)
	mk := func(key string, approve, repeat bool, defer_ *time.Time, status string) *model.Task {
		t := s.newTask("tenant-sched", key, bson.NewObjectID())
		t.Status, t.DeferUntil = status, defer_
		if repeat {
			t.Repeat = &model.RepeatState{Rule: model.RepeatRule{Every: 1, Unit: "day"}}
		}
		s.Require().NoError(s.store.Create(ctx, t))
		if approve {
			s.Require().NoError(s.store.SetRunApproval(ctx, t.ID, &model.RunApproval{Template: "jira-sync", Secrets: []string{"JIRA_TOKEN"}, At: now}))
		}
		return t
	}
	due := mk("S-1", true, true, &now, "todo")
	mk("S-2", true, true, &later, "todo")     // not yet
	mk("S-3", false, true, nil, "todo")       // no approval
	mk("S-4", true, false, nil, "todo")       // not repeating
	mk("S-5", true, true, nil, "in_progress") // already going
	noDefer := mk("S-6", true, true, nil, "todo")

	got, err := s.store.FindScheduledRuns(ctx, now, 10)
	s.Require().NoError(err)
	keys := make([]string, 0, len(got))
	for _, t := range got {
		keys = append(keys, t.Key)
	}
	s.ElementsMatch([]string{due.Key, noDefer.Key}, keys)
	s.Equal([]string{"JIRA_TOKEN"}, got[0].RunApproval.Secrets)

	// An approval that names nobody is the tenant's person's; another member's
	// machine never starts it.
	bob, err := s.store.FindScheduledRuns(actor.WithOwner(ctx, "bob"), now, 10)
	s.Require().NoError(err)
	s.Empty(bob)
	other, err := s.store.FindScheduledRuns(tenantCtx("other"), now, 10)
	s.Require().NoError(err)
	s.Empty(other)

	s.Require().NoError(s.store.SetRunScope(ctx, due.ID, []model.RunScopeEntry{{Project: "MOCK", Write: true}}))
	back, err := s.store.FindByID(ctx, due.ID)
	s.Require().NoError(err)
	s.Equal([]model.RunScopeEntry{{Project: "MOCK", Write: true}}, back.RunScope)
	s.Require().NoError(s.store.SetRunScope(ctx, due.ID, nil))
	back, err = s.store.FindByID(ctx, due.ID)
	s.Require().NoError(err)
	s.Empty(back.RunScope)
}
