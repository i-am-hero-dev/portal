//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/handlers"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentmsg"
	msgstore "iamhero.dev/internal/agentmsg/storage"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type batchSessionHistory struct {
	handlers.SessionMessenger
	store *msgstore.Mongo
}

func (s batchSessionHistory) SessionHistories(ctx context.Context, ids []string, limit int) (map[string][]agentmsg.Message, error) {
	return s.store.RecentForSessions(ctx, ids, limit)
}

// The list costs the same commands for any length and reads no message; a detail reads five.
func TestSessions_PageIsOneReadForAllRowsAndDetailsReadOne(t *testing.T) {
	ses := dockermongo.SharedSession(t, "test_sessions_batch")
	ctx := tenant.Set(context.Background(), "owner")
	store := msgstore.New(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	now := utc.Now()
	rows := make([]model.SessionRow, 100)
	for i := range rows {
		id := fmt.Sprintf("session-%03d", i)
		rows[i] = model.SessionRow{Session: model.Session{SessionID: id}}
		for j := range 7 {
			require.NoError(t, store.Insert(ctx, &agentmsg.Message{
				TenantID: "owner", SessionID: id, Kind: agentmsg.KindDirect, Text: fmt.Sprintf("message-%03d-%d", i, j),
				CreatedAt: now.Add(time.Duration(j) * time.Millisecond), // the order must not hang on generated ids
				ExpireAt:  now.Add(time.Hour),
			}))
		}
	}
	require.NoError(t, store.Insert(tenant.Set(ctx, "other-owner"), &agentmsg.Message{
		TenantID: "other-owner", SessionID: rows[0].SessionID, Kind: agentmsg.KindDirect, Text: "another tenant message", CreatedAt: now, ExpireAt: now.Add(time.Hour),
	}))
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx, stats := mg.WithOpStats(tenant.Set(c.Context(), "owner"))
		c.SetContext(ctx)
		err := c.Next()
		c.Set("X-Test-Mongo-Ops", strconv.FormatInt(stats.Ops(), 10))
		return err
	})
	get := func(path string) (body, ops string) {
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, path, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		defer func() { require.NoError(t, resp.Body.Close()) }()
		require.Equal(t, http.StatusOK, resp.StatusCode)
		raw, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return string(raw), resp.Header.Get("X-Test-Mongo-Ops")
	}
	var listed []model.SessionRow
	list := eventmocks.NewSessionList(t)
	list.EXPECT().ListSessions(mock.Anything).RunAndReturn(func(context.Context) ([]model.SessionRow, error) {
		return listed, nil
	})
	list.EXPECT().GetSession(mock.Anything, "session-000").Return(&rows[0], nil)
	board := &service.SessionBoard{List: list, Store: eventstore.NewMongoStorage(ses), Roles: orchstore.New(ses), Runs: runnerstore.NewRunStorage(ses)}
	handlers.NewAllSessions(list, board, batchSessionHistory{store: store}).RegisterRoutes(app)
	for _, count := range []int{5, 100} {
		listed = rows[:count]
		body, ops := get("/sessions")
		require.Equal(t, "3", ops, "the strips, the hosted runs of the last hour and the older ones; without names of projects no roles")
		require.Equal(t, count, strings.Count(body, `class="t-srow"`))
		require.NotContains(t, body, "message-")
	}
	body, _ := get("/sessions/session-000/detail")
	previous := -1
	for j := 6; j >= 2; j-- {
		at := strings.Index(body, fmt.Sprintf("message-000-%d", j))
		require.Greater(t, at, previous, "message %d in:\n%s", j, body)
		previous = at
	}
	for _, other := range []string{"message-000-1", "message-001", "another tenant message"} {
		require.NotContains(t, body, other)
	}
}
