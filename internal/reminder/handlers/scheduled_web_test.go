package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reminder/handlers/mocks"
	remindermocks "iamhero.dev/internal/reminder/mocks"
	"iamhero.dev/internal/reminder/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestScheduledCard_LinksTheRunOfAStartedSession(t *testing.T) {
	at := utc.Now()
	mk := func(status string) *model.Reminder {
		return &model.Reminder{ID: bson.NewObjectID(), Channel: model.ChannelSession, At: &at, LastStatus: status}
	}
	started, sent := mk(model.StatusStarted+"mac"), mk(model.StatusSent)
	runs := mocks.NewRunLookup(t) // only messages that started a session are looked up
	runs.EXPECT().ByMessage(mock.Anything, []bson.ObjectID{started.ID}).
		Return(map[bson.ObjectID]*runnermodel.Run{started.ID: {ID: started.ID, State: runnermodel.RunCleaned, LeaseEpoch: 1}}, nil).Once()
	svc := remindermocks.NewService(t)
	svc.EXPECT().ListByTask(mock.Anything, mock.Anything).Return([]*model.Reminder{started, sent}, nil).Once()
	app := fiber.New()
	New(svc).WithRuns(runs).RegisterWebRoutes(app)

	res, err := app.Test(httptest.NewRequest(http.MethodGet, "/tasks/"+bson.NewObjectID().Hex()+"/scheduled-messages", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, res.Body.Close()) }()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, res.StatusCode, string(body))
	require.Contains(t, string(body), `href="/runner-sessions/`+started.ID.Hex()+`"`)
	require.Contains(t, string(body), "session ended")
}
