package mcpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	pacemodel "iamhero.dev/internal/pace/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// paces answers every read with this count.
func paces(t *testing.T, row *pacemodel.Row, err error) *mocks.Paces {
	m := mocks.NewPaces(t)
	m.EXPECT().Newest(mock.Anything, mock.Anything).Return(row, err)
	return m
}

func TestProjectPace(t *testing.T) {
	t.Parallel()
	s := mcpserver.Bare(&mcpserver.Config{Logger: zap.NewNop()})
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	read := func() *mcpserver.ProjectPaceOut { return mcpserver.ProjectPaceOf(s, context.Background(), p) }
	assert.Nil(t, read(), "a server without the counts says nothing")

	median := 7.5
	s.WithPaces(paces(t, &pacemodel.Row{
		CountedAt: time.Date(2026, 5, 4, 0, 20, 0, 0, time.UTC),
		This:      pacemodel.Week{Done: 5, Enough: true, NotLive: 1, Timed: 4, MedianHours: &median, Repairs: 3, Rollbacks: 2, Reopened: 1},
		Before:    pacemodel.Week{Done: 2, Repairs: 2, Rollbacks: 2},
	}, nil))
	assert.Equal(t, &mcpserver.ProjectPaceOut{
		CountedAt: "2026-05-04T00:20:00Z", Stale: true, Limits: &mcpserver.PaceLimitsOut{RepairsPct: 50, TakenBack: 2},
		ThisWeek: &mcpserver.PaceWeekOut{
			Done: 5, Enough: true, NotLive: 1, MedianHours: &median, Timed: 4,
			Repairs: 3, RepairsPct: 60, RepairsOver: true, TakenBack: 3, Rollbacks: 2, Reopened: 1, TakenBackOver: true,
		},
		WeekBefore: &mcpserver.PaceWeekOut{Done: 2, Repairs: 2, RepairsPct: 100, TakenBack: 2, Rollbacks: 2},
	}, read(), "two done tasks are too few to mark, and a number at its limit is not over it")

	p.Settings.PaceRepairsPct, p.Settings.PaceTakenBack = 60, 3
	got := read()
	assert.Equal(t, &mcpserver.PaceLimitsOut{RepairsPct: 60, TakenBack: 3}, got.Limits)
	assert.False(t, got.ThisWeek.RepairsOver || got.ThisWeek.TakenBackOver, "the project's own limits count")

	s.WithPaces(paces(t, &pacemodel.Row{CountedAt: utc.Now().Add(-35 * time.Hour), This: pacemodel.Week{Done: 199, Repairs: 100, Enough: true}}, nil))
	p.Settings.PaceRepairsPct = 50
	got = read()
	assert.InDelta(t, 50.3, got.ThisWeek.RepairsPct, 0.001)
	assert.True(t, got.ThisWeek.RepairsOver, "by a part of a percent")
	assert.False(t, got.Stale)

	s.WithPaces(paces(t, nil, nil))
	assert.Equal(t, &mcpserver.ProjectPaceOut{Problem: "not counted yet"}, read())
	s.WithPaces(paces(t, nil, errors.New("down")))
	got = read()
	assert.Contains(t, got.Problem, "could not be read")
	assert.Nil(t, got.ThisWeek)
}

func TestGetProject_HasThePace(t *testing.T) {
	t.Parallel()
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo"}
	s := mcpserver.Bare(&mcpserver.Config{Logger: zap.NewNop(), Projects: mcpserver.Listing(t, p)})
	s.WithPaces(paces(t, nil, errors.New("down")))
	ctx := tokenhandlers.WithToken(tenant.Set(t.Context(), "alice"), &tokenmodel.Token{Scopes: []string{tokenmodel.ScopeTasksRead}})
	_, out, err := mcpserver.GetProject(s, ctx, nil, mcpserver.GetProjectIn{ProjectKey: "DEMO"})
	require.NoError(t, err, "the project is answered all the same")
	require.NotNil(t, out.Project.Pace)
	assert.Contains(t, out.Project.Pace.Problem, "could not be read")
}
