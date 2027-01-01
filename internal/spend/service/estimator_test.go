package service_test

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
	"iamhero.dev/pkg/tenant"
)

type estimateStore struct {
	projects []spend.ProjectRef
	tasks    map[bson.ObjectID][]model.ClosedTask
	put      map[string]model.Estimate // by tenant and tier
	dropped  *time.Time
	kept     []bson.ObjectID
}

func (s *estimateStore) ProjectsWithTiers(context.Context) ([]spend.ProjectRef, error) {
	return s.projects, nil
}

func (s *estimateStore) ClosedTasks(_ context.Context, id bson.ObjectID) ([]model.ClosedTask, error) {
	if s.tasks[id] == nil {
		return nil, errors.New("not readable")
	}
	return s.tasks[id], nil
}

func (s *estimateStore) Put(ctx context.Context, list []model.Estimate) error {
	for _, e := range list {
		s.put[tenant.MustGet(ctx)+" "+e.Tier] = e
	}
	return nil
}

func (s *estimateStore) DropBefore(_ context.Context, at time.Time, keep []bson.ObjectID) error {
	s.dropped, s.kept = &at, keep
	return nil
}

// dollarEach prices every task at a dollar and notes how many it is asked for.
type dollarEach struct{ asked []int }

func (d *dollarEach) Totals(_ context.Context, ids []bson.ObjectID) (map[bson.ObjectID]model.Total, error) {
	d.asked = append(d.asked, len(ids))
	out := map[bson.ObjectID]model.Total{}
	for _, id := range ids {
		out[id] = model.Total{USD: 1}
	}
	return out, nil
}

func TestEstimator_CountsEveryProjectInBatches(t *testing.T) {
	a, b := bson.NewObjectID(), bson.NewObjectID()
	many := make([]model.ClosedTask, 250)
	for i := range many {
		many[i] = model.ClosedTask{Tiers: []string{"fix"}, DoneTask: model.DoneTask{ID: bson.NewObjectID()}}
	}
	st := &estimateStore{put: map[string]model.Estimate{}, projects: []spend.ProjectRef{{TenantID: "acme", ProjectID: a}, {TenantID: "other", ProjectID: b}},
		tasks: map[bson.ObjectID][]model.ClosedTask{a: many, b: many[:1]}}
	price, beats := &dollarEach{}, 0
	require.NoError(t, service.NewEstimator(st, price).Run(context.Background(), func() { beats++ }))
	assert.Equal(t, []int{100, 100, 50, 1}, price.asked)
	assert.Equal(t, 4, beats)
	assert.Equal(t, 250, st.put["acme fix"].Known)
	assert.Equal(t, 1, st.put["other fix"].Known)
	require.NotNil(t, st.dropped)
	assert.Equal(t, st.put["acme fix"].CountedAt, *st.dropped, "what this pass wrote stays")
	assert.Empty(t, st.kept)
}

func TestEstimator_AFailedProjectKeepsItsNumbersAndStopsNothing(t *testing.T) {
	bad, good := bson.NewObjectID(), bson.NewObjectID()
	st := &estimateStore{put: map[string]model.Estimate{}, projects: []spend.ProjectRef{{TenantID: "acme", ProjectID: bad}, {TenantID: "other", ProjectID: good}},
		tasks: map[bson.ObjectID][]model.ClosedTask{good: {{Tiers: []string{"fix"}, DoneTask: model.DoneTask{ID: bson.NewObjectID()}}}}}
	require.Error(t, service.NewEstimator(st, &dollarEach{}).Run(context.Background(), func() {}))
	assert.Contains(t, st.put, "other fix")
	require.NotNil(t, st.dropped, "old numbers of the others go")
	assert.Equal(t, []bson.ObjectID{bad}, st.kept)
}
