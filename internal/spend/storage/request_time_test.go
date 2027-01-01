//go:build integration

package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	projectmodel "iamhero.dev/internal/project/model"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/spend/handlers"
	"iamhero.dev/internal/spend/handlers/mocks"
	"iamhero.dev/internal/spend/service"
	"iamhero.dev/internal/spend/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The two spend requests, whole, answer within the 80 ms a request has on a busy week.
func TestSpendRequests_OfABusyWeekStayInTheBudget(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	ctx := tenant.Set(context.Background(), "u1")
	monday := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	project := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	ids, done := make([]bson.ObjectID, weekTasks), make([]*taskmodel.Task, weekTasks)
	for i := range ids {
		ids[i] = bson.NewObjectID()
		at := monday.Add(time.Hour)
		done[i] = &taskmodel.Task{ID: ids[i], ProjectID: project.ID, Key: "DEMO-1", Title: "count the rows", CompletedAt: &at}
	}
	seedWeek(ctx, t, ses, ids, project.ID, monday)

	events, hours, runs := eventstore.NewMongoStorage(ses), storage.NewHourStorage(ses), runnerstore.NewRunStorage(ses)
	coverage := eventsvc.NewCoverage(events, events)
	row, err := service.New(runs, coverage, hours)
	require.NoError(t, err)
	tasks, projects, finished := mocks.NewTasks(t), mocks.NewProjects(t), mocks.NewDoneTasks(t)
	tasks.EXPECT().GetByID(mock.Anything, ids[0].Hex()).Return(done[0], nil)
	projects.EXPECT().GetByID(mock.Anything, project.ID.Hex()).Return(project, nil)
	finished.EXPECT().DoneInProject(mock.Anything, project.ID, mock.Anything, mock.Anything).Return(done, nil)

	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "u1"))
		return c.Next()
	})
	handlers.New(tasks, row).RegisterRoutes(app)
	handlers.NewProject(projects, finished, service.NewTotals(runs, coverage, hours)).
		WithNow(func() time.Time { return monday.AddDate(0, 0, 3) }).RegisterRoutes(app)

	for name, path := range map[string]string{
		"task": "/tasks/" + ids[0].Hex() + "/spend",
		"week": "/projects/" + project.ID.Hex() + "/spend/2026-12-21",
	} {
		var body []byte
		dockertool.WithinBudget(t, 80*time.Millisecond, func() {
			res, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil), dockertool.RequestLimit)
			require.NoError(t, err)
			body, err = io.ReadAll(res.Body)
			require.NoError(t, err)
			require.NoError(t, res.Body.Close())
			require.Equal(t, http.StatusOK, res.StatusCode, "%s", body)
		})
		assert.Contains(t, string(body), "$", name)
	}
}
