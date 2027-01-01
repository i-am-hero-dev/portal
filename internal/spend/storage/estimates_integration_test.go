//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/internal/spend/service"
	"iamhero.dev/internal/spend/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

func newEstimates(t *testing.T) (*storage.EstimateStorage, *mg.Session) {
	t.Helper()
	_, ses := newHours(t, nil)
	s := storage.NewEstimateStorage(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s, ses
}

// The tasks of an estimate: done, not deleted, of the project and the tenant,
// with the tier of the moment they were closed.
func TestEstimates_ClosedTasks(t *testing.T) {
	s, ses := newEstimates(t)
	bg, project := context.Background(), bson.NewObjectID()
	add := func(key string, change func(*taskmodel.Task)) {
		closed := ten
		task := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "acme", ProjectID: project, Key: key, Title: "Title " + key, Status: taskmodel.StatusDone, CompletedAt: &closed,
			Tier: &tasktier.Values{Owner: "security", History: []tasktier.Change{
				{Kind: tasktier.KindPredicted, Names: []string{"fix"}, Version: "v1", At: ten.Add(-time.Hour)},
				{Kind: tasktier.KindOwner, Names: []string{"security"}, Version: "v2", At: ten.Add(time.Hour)},
			}}}
		change(task)
		_, err := ses.Collection("tasks").InsertOne(bg, task)
		require.NoError(t, err)
	}
	add("DEMO-1", func(t *taskmodel.Task) { t.ClaimLog = []taskmodel.ClaimEvent{{Action: "claimed", ByType: "agent"}} })
	add("DEMO-2", func(t *taskmodel.Task) { t.ClaimLog = []taskmodel.ClaimEvent{{Action: "claimed", ByType: "user"}} })
	add("DEMO-3", func(t *taskmodel.Task) { t.Tier.Actual.SHAs = []string{"1a2b3c4"} })
	add("DEMO-4", func(t *taskmodel.Task) { t.Status = taskmodel.StatusReview })
	add("DEMO-5", func(t *taskmodel.Task) { t.DeletedAt = &ten })
	add("DEMO-6", func(t *taskmodel.Task) { t.Tier = nil })
	add("DEMO-7", func(t *taskmodel.Task) { t.TenantID = "other" })
	add("DEMO-8", func(t *taskmodel.Task) { t.ProjectID = bson.NewObjectID() })

	refs, err := s.ProjectsWithTiers(bg)
	require.NoError(t, err)
	assert.Len(t, refs, 3)
	assert.Contains(t, refs, spend.ProjectRef{TenantID: "acme", ProjectID: project})

	got, err := s.ClosedTasks(acme, project)
	require.NoError(t, err)
	worked := map[string]bool{}
	for _, c := range got {
		worked[c.Key] = c.AgentWorked
		assert.Equal(t, []string{"fix"}, c.Tiers, "a tier given after closing does not count")
		assert.Equal(t, "v1", c.Version)
		assert.Equal(t, "Title "+c.Key, c.Title)
	}
	assert.Equal(t, map[string]bool{"DEMO-1": true, "DEMO-2": false, "DEMO-3": true}, worked)
}

func TestEstimates_PutReadAndDrop(t *testing.T) {
	s, _ := newEstimates(t)
	project := bson.NewObjectID()
	tasks := []model.EstimateTask{{Key: "DEMO-2", USD: 2, DoneAt: ten}, {Key: "DEMO-1", USD: 1, DoneAt: ten}}
	fix := model.Estimate{ProjectID: project, Tier: "fix", Known: 2, MedianUSD: 1.5, LeftOut: 1, Tasks: tasks, CountedAt: ten}
	require.NoError(t, s.Put(acme, nil))
	require.NoError(t, s.Put(acme, []model.Estimate{fix, {ProjectID: project, Tier: "docs", CountedAt: ten}}))
	fix.Known, fix.CountedAt = 3, ten.Add(time.Minute)
	require.NoError(t, s.Put(acme, []model.Estimate{fix}))

	got, err := s.Estimates(acme, project, []string{"infra", "fix"}, 1)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, model.Estimate{ProjectID: project, Tier: "infra"}, got[0], "a tier nobody had is empty")
	assert.Equal(t, 3, got[1].Known, "a repeated count replaces the row")
	require.Len(t, got[1].Tasks, 1)
	assert.Equal(t, "DEMO-2", got[1].Tasks[0].Key)

	theirs, err := s.Estimates(other, project, []string{"fix"}, 1)
	require.NoError(t, err)
	assert.Zero(t, theirs[0].Known, "another tenant's numbers are not read")
	_, err = s.Estimates(context.Background(), project, []string{"fix"}, 1)
	require.Error(t, err)

	require.NoError(t, s.DropBefore(tenant.Set(context.Background(), ""), ten.Add(time.Minute), nil))
	got, err = s.Estimates(acme, project, []string{"docs", "fix"}, 5)
	require.NoError(t, err)
	assert.True(t, got[0].CountedAt.IsZero(), "no done task of this tier any more")
	assert.Equal(t, 3, got[1].Known)
}

// oneFails prices no task of the tenant "other".
type oneFails struct{}

func (oneFails) Totals(ctx context.Context, ids []bson.ObjectID) (map[bson.ObjectID]model.Total, error) {
	if tenant.MustGet(ctx) == "other" {
		return nil, errors.New("not readable")
	}
	return map[bson.ObjectID]model.Total{ids[0]: {USD: 1}}, nil
}

// One project fails in every pass: its numbers stay, and the old ones of the
// others go, also of a project that has no done task left at all.
func TestEstimates_AFailedProjectKeepsOnlyItsOwnOldNumbers(t *testing.T) {
	s, ses := newEstimates(t)
	bg, mine, theirs, gone := context.Background(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	for _, p := range []spend.ProjectRef{{TenantID: "acme", ProjectID: mine}, {TenantID: "other", ProjectID: theirs}, {TenantID: "acme", ProjectID: gone}} {
		require.NoError(t, s.Put(tenant.Set(bg, p.TenantID), []model.Estimate{{ProjectID: p.ProjectID, Tier: "fix", Known: 7, CountedAt: ten}}))
		if p.ProjectID == gone {
			continue
		}
		_, err := ses.Collection("tasks").InsertOne(bg, &taskmodel.Task{ID: bson.NewObjectID(), TenantID: p.TenantID, ProjectID: p.ProjectID, Key: "DEMO-1", Status: taskmodel.StatusDone, CompletedAt: &ten,
			Tier: &tasktier.Values{History: []tasktier.Change{{Kind: tasktier.KindPredicted, Names: []string{"docs"}, At: ten.Add(-time.Hour)}}}})
		require.NoError(t, err)
	}
	require.ErrorContains(t, service.NewEstimator(s, oneFails{}).Run(bg, func() {}), theirs.Hex())

	known := func(ctx context.Context, project bson.ObjectID) []int {
		got, err := s.Estimates(ctx, project, []string{"docs", "fix"}, 1)
		require.NoError(t, err)
		return []int{got[0].Known, got[1].Known}
	}
	assert.Equal(t, []int{1, 0}, known(acme, mine))
	assert.Equal(t, []int{0, 7}, known(other, theirs))
	assert.Equal(t, []int{0, 0}, known(acme, gone))
}
