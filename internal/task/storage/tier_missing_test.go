//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// The sweep gets the open tasks of every tenant without a tier, page by page:
// not the closed, new or deleted ones, nor those with a predicted or an owner's tier.
func (s *TaskStorageSuite) TestListWithoutTier() {
	start := bson.NewObjectID()
	add := func(tenantID, key string, change func(*model.Task)) *model.Task {
		t := s.newTask(tenantID, key, bson.NewObjectID())
		t.Description, t.Scenarios = "paint the fence", []model.Scenario{{ID: "S1", Text: "Then it is green"}}
		change(t)
		s.Require().NoError(s.store.Create(tenantCtx(tenantID), t))
		return t
	}
	keep := func(*model.Task) {}
	add("tenant-miss1", "MISS-1", keep)
	started := add("tenant-miss2", "MISS-2", keep)
	_, err := s.store.MarkPredictionStarted(tenantCtx("tenant-miss2"), started.ID, "g1")
	s.Require().NoError(err)
	add("tenant-miss1", "MISS-3", func(t *model.Task) { t.Status = model.StatusDone })
	add("tenant-miss1", "MISS-4", func(t *model.Task) { t.Status = model.StatusCancelled })
	add("tenant-miss1", "MISS-5", func(t *model.Task) { t.Tier = &tasktier.Values{Predicted: "fix"} })
	add("tenant-miss1", "MISS-6", func(t *model.Task) { t.Tier = &tasktier.Values{Owner: "fix"} })
	cleared := add("tenant-miss1", "MISS-7", keep)
	ok, err := s.store.ApplyPredictedIfNewer(tenantCtx("tenant-miss1"), cleared.ID, "g1", predicted(""))
	s.Require().NoError(err)
	s.True(ok)
	gone := add("tenant-miss1", "MISS-8", keep)
	s.Require().NoError(s.store.SoftDelete(tenantCtx("tenant-miss1"), gone.ID))

	var keys []string
	after := start
	for {
		page, lerr := s.store.ListWithoutTier(context.Background(), after, utc.Now().Add(time.Minute), 2)
		s.Require().NoError(lerr)
		for _, t := range page {
			keys = append(keys, t.Key)
			after = t.ID
			s.NotEmpty(t.TenantID)
			s.NotEmpty(t.Description)
			s.NotEmpty(t.Title)
			s.Len(t.Scenarios, 1, "the sweep compares all that the model reads")
			if t.Key == "MISS-2" {
				s.Equal("g1", t.Tier.StartedGen)
			}
		}
		if len(page) < 2 {
			break
		}
	}
	s.Equal([]string{"MISS-1", "MISS-2", "MISS-7"}, keys)

	page, err := s.store.ListWithoutTier(context.Background(), start, utc.Now().Add(-time.Hour), 10)
	s.Require().NoError(err)
	s.Empty(page, "new tasks are left to their own prediction")
}
