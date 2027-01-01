//go:build integration

package storage_test

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// The calibration read streams every live task of the project, subtasks
// included, with only id, key, status and tier; it skips deleted tasks and
// other projects' and tenants'.
func (s *TaskStorageSuite) TestEachTierRow_ProjectTasksWithOnlyTheNeededFields() {
	ctx := tenantCtx("tenant-rows")
	project := bson.NewObjectID()
	parent := s.newTask("tenant-rows", "ROW-1", project)
	s.Require().NoError(s.store.Create(ctx, parent))
	for i := 2; i <= 150; i++ {
		t := s.newTask("tenant-rows", fmt.Sprintf("ROW-%d", i), project)
		t.Number = int64(i)
		t.Description = "a long description the calibration does not need"
		if i == 2 {
			t.ParentTaskID = &parent.ID
		}
		s.Require().NoError(s.store.Create(ctx, t))
	}
	gone := s.newTask("tenant-rows", "ROW-999", project)
	now := utc.Now()
	gone.DeletedAt = &now
	s.Require().NoError(s.store.Create(ctx, gone))
	other := s.newTask("tenant-rows", "OTH-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, other))
	s.Require().NoError(s.store.ApplyTier(ctx, parent.ID, &tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{"fix"}, By: tasktier.BySystem, At: now}, nil))

	seen := map[string]*model.Task{}
	s.Require().NoError(s.store.EachTierRow(ctx, project, func(t *model.Task) error { seen[t.Key] = t; return nil }))
	s.Len(seen, 150, "150 live tasks, the subtask included, nothing deleted, nothing of another project")
	s.NotContains(seen, "ROW-999")
	s.NotContains(seen, "OTH-1")
	s.Require().NotNil(seen["ROW-1"].Tier)
	s.Equal("fix", seen["ROW-1"].Tier.Predicted)
	s.Empty(seen["ROW-3"].Description, "fields the numbers do not need are not read")
	s.Equal("todo", seen["ROW-3"].Status)

	stop := errors.New("stop")
	n := 0
	err := s.store.EachTierRow(ctx, project, func(*model.Task) error { n++; return stop })
	s.ErrorIs(err, stop)
	s.Equal(1, n, "an error from fn ends the read")

	s.NoError(s.store.EachTierRow(tenantCtx("other-tenant"), project, func(*model.Task) error { s.Fail("another tenant's read must see nothing"); return nil }))
	s.NotPanics(func() {
		err := s.store.EachTierRow(context.Background(), project, func(*model.Task) error { return nil })
		s.Equal(401, errx.HTTPStatus(err))
	})
}

// The list page reads only the asked keys of the project, with key, title and
// status; deleted tasks, other projects' and other tenants' stay out.
func (s *TaskStorageSuite) TestFindTierListRows_OnlyTheAskedKeysOfTheProject() {
	ctx := tenantCtx("tenant-list")
	project := bson.NewObjectID()
	for _, k := range []string{"LST-1", "LST-2", "LST-3"} {
		t := s.newTask("tenant-list", k, project)
		t.Title = "Title " + k
		t.Description = "not needed"
		s.Require().NoError(s.store.Create(ctx, t))
	}
	gone := s.newTask("tenant-list", "LST-4", project)
	now := utc.Now()
	gone.DeletedAt = &now
	s.Require().NoError(s.store.Create(ctx, gone))
	s.Require().NoError(s.store.Create(ctx, s.newTask("tenant-list", "OTH-1", bson.NewObjectID())))

	rows, err := s.store.FindTierListRows(ctx, project, []string{"LST-1", "LST-3", "LST-4", "OTH-1", "NOPE-1"})
	s.Require().NoError(err)
	got := map[string]*model.Task{}
	for _, r := range rows {
		got[r.Key] = r
	}
	s.Len(got, 2, "deleted, other-project and unknown keys are left out")
	s.Equal("Title LST-1", got["LST-1"].Title)
	s.Equal("todo", got["LST-3"].Status)
	s.Empty(got["LST-1"].Description)

	none, err := s.store.FindTierListRows(tenantCtx("other-tenant"), project, []string{"LST-1"})
	s.Require().NoError(err)
	s.Empty(none, "another tenant sees nothing")
	empty, err := s.store.FindTierListRows(ctx, project, nil)
	s.Require().NoError(err)
	s.Empty(empty)
}
