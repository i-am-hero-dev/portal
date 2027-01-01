//go:build integration

package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/handlers"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// weekRow finds the numbers of a week on the page: all, failed, retried, stalled.
func weekRow(t *testing.T, body string, week time.Time) []string {
	t.Helper()
	row := regexp.MustCompile(`(?s)<tr data-week="` + week.Format(time.DateOnly) + `">(.*?)</tr>`).FindStringSubmatch(body)
	require.NotNil(t, row, "no row %s", week)
	out := make([]string, 0, 4)
	for _, m := range regexp.MustCompile(`<td[^>]*>(\d+)</td>`).FindAllStringSubmatch(row[1], -1) {
		out = append(out, m[1])
	}
	return out
}

func TestSessionsPage_WeeklyCountsOfRunnerSessions(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_runner_weeks")
	ctx := tenant.Set(context.Background(), "alice")
	runs, stalls, store := runnerstore.NewRunStorage(ses), eventstore.NewStallStorage(ses), runnerstore.NewWeekCountStorage(ses)
	require.NoError(t, runs.EnsureIndexes(ctx))
	require.NoError(t, stalls.EnsureIndexes(ctx))
	require.NoError(t, store.EnsureIndexes(ctx))
	weeks := runnersvc.NewWeekCounts(store)

	thisWeek := model.WeekStart(utc.Now())
	machine := bson.NewObjectID()
	add := func(change func(r *model.Run)) *model.Run {
		r := &model.Run{TenantID: "alice", TaskID: bson.NewObjectID(), Mode: model.ModeAuto, Pipeline: model.SessionPipeline, State: model.RunCleaned, RunnerID: &machine, CreatedAt: thisWeek}
		change(r)
		require.NoError(t, runs.Create(ctx, r))
		return r
	}
	stall := func(r *model.Run, session, recovery string) {
		created, openErr := stalls.OpenStall(ctx, &eventmodel.Stall{RunID: r.ID, TenantID: r.TenantID, SessionID: session, Recovery: recovery, LastEventAt: utc.Now(), DetectedAt: utc.Now()})
		require.NoError(t, openErr)
		require.True(t, created)
	}
	page := func(who string) string {
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			c.SetContext(tenant.Set(c.Context(), who))
			return c.Next()
		})
		list := eventmocks.NewSessionList(t)
		list.EXPECT().ListSessions(mock.Anything).Return(nil, nil)
		handlers.NewAllSessions(list, &service.SessionBoard{List: list}, nil).WithRunnerWeeks(weeks).RegisterRoutes(app)
		res, reqErr := app.Test(httptest.NewRequest(http.MethodGet, "/sessions", http.NoBody), dockertool.RequestLimit)
		require.NoError(t, reqErr)
		defer func() { require.NoError(t, res.Body.Close()) }()
		require.Equal(t, http.StatusOK, res.StatusCode)
		body, readErr := io.ReadAll(res.Body)
		require.NoError(t, readErr)
		return string(body)
	}

	require.NoError(t, weeks.Recount(ctx))
	require.NotContains(t, page("alice"), "runner-weeks", "no runner session yet: no table")

	add(func(r *model.Run) { r.State = model.RunFailed })
	retried := add(func(r *model.Run) { r.KeeperRetries = 1 })
	stall(retried, "recovery:one", "agent lost")
	// How a runner reports an agent that broke or never started.
	code := func(n int) *int { return &n }
	add(func(r *model.Run) { r.ExitCode = code(1) })
	add(func(r *model.Run) { r.Reason = model.CouldNotStart + ": no image" })
	// A good end, and the owner's own stop: sessions, but not failures.
	add(func(r *model.Run) { r.ExitCode = code(0) })
	add(func(r *model.Run) { r.ExitCode, r.CancelRequested, r.Reason = code(-1), true, "Stopped by owner" })
	twice := add(func(r *model.Run) { r.Pipeline = model.CodexPipeline })
	stall(twice, "hosted:one", "")
	stall(twice, "hosted:two", "")
	// None of these is a runner session of alice in this week.
	add(func(r *model.Run) { r.State, r.RunnerID = model.RunFailed, nil })
	add(func(r *model.Run) { r.State, r.Pipeline = model.RunFailed, model.DefaultPipeline })
	add(func(r *model.Run) { r.State, r.TenantID = model.RunFailed, "bob" })
	add(func(r *model.Run) { r.State, r.CreatedAt = model.RunFailed, thisWeek.Add(-time.Second) })
	add(func(r *model.Run) {
		r.State, r.CreatedAt = model.RunFailed, model.FirstCountedWeek(utc.Now()).Add(-time.Second)
	})

	require.NoError(t, weeks.Recount(ctx))
	require.NoError(t, weeks.Recount(ctx), "counting again replaces the rows")
	body := page("alice")
	require.Equal(t, []string{"7", "3", "1", "1"}, weekRow(t, body, thisWeek))
	lastWeek := thisWeek.AddDate(0, 0, -7)
	require.Equal(t, []string{"1", "1", "0", "0"}, weekRow(t, body, lastWeek))
	require.Equal(t, []string{"1", "1", "0", "0"}, weekRow(t, page("bob"), thisWeek))
	require.NotContains(t, page("carol"), "runner-weeks")
}
