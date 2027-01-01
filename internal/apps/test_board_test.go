package apps

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/github"
	"iamhero.dev/internal/github/githubtest"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	trainmocks "iamhero.dev/internal/testtrain/mocks"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The hub answers as the hand-out does, also when it started without Temporal and asks for
// no plan: else it would let a review start that the hand-out still waits for.
func TestTestBoard_BeforeTheFirstTrain(t *testing.T) {
	asks := map[string]func(context.Context, bson.ObjectID) error{"with Temporal": func(context.Context, bson.ObjectID) error { return nil }, "without Temporal": nil}
	for name, ask := range asks {
		for kind, named := range map[string]bool{"a project that names tests": true, "a project that names none": false} {
			t.Run(name+", "+kind, func(t *testing.T) {
				task := handedOver()
				trains, reports := trainmocks.NewPlanReader(t), trainmocks.NewHandOvers(t)
				reports.EXPECT().LastHandOver(mock.Anything, task.ID).Return(nil, nil).Once() // no plan has noted it
				projects, stored := mocks.NewProjectResolver(t), mocks.NewRouteStorage(t)
				projects.EXPECT().GetByID(mock.Anything, task.ProjectID.Hex()).Return(&projectmodel.Project{ID: task.ProjectID, Key: "DEMO"}, nil)
				stored.EXPECT().ListRoutes(mock.Anything).Return([]eventmodel.Route{{ProjectID: task.ProjectID, Kind: eventmodel.RouteGitRemote, Pattern: "github.com/acme/shop"}}, nil)
				stored.EXPECT().CountProjectEvents(mock.Anything, task.ProjectID).Return(0, nil)
				routes, err := eventsvc.NewRouteService(eventsvc.RouteConfig{Storage: stored, Sessions: mocks.NewProjectSessionStorage(t),
					Projects: projects, Tasks: mocks.NewTaskResolver(t), Logger: zap.NewNop()})
				require.NoError(t, err)
				board := testBoard(trains, nil, reports, true, github.RunnerDelivery{AppClient: shopKinds(t, named)}, routes, ask)
				waitsBeforeTheFirstTrain(t, named, task, trains, board)
			})
		}
	}
}

// shopKinds is the real GitHub client over a repo acme/shop that names a kind of tests, or none.
func shopKinds(t *testing.T, named bool) *github.AppClient {
	t.Helper()
	app, _ := githubtest.App(t, func(r *http.Request) *http.Response {
		switch {
		case strings.Contains(r.URL.Path, "/git/ref/"):
			return githubtest.JSON(http.StatusOK, `{"object":{"sha":"`+strings.Repeat("a1", 20)+`"}}`)
		case strings.Contains(r.URL.Path, "/contents/") && named:
			file := base64.StdEncoding.EncodeToString([]byte("kinds:\n  unit:\n    paths: ['**']\n    command: make test\n    limit: 5m\n"))
			return githubtest.JSON(http.StatusOK, `{"type":"file","encoding":"base64","content":"`+file+`"}`)
		case strings.Contains(r.URL.Path, "/contents/"):
			return githubtest.JSON(http.StatusNotFound, `{}`)
		}
		return githubtest.JSON(http.StatusOK, `{"default_branch":"main"}`)
	})
	return app
}

// handedOver is a task in review.
func handedOver() *taskmodel.Task {
	return &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Status: taskmodel.StatusReview,
		StatusHistory: []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: utc.Now()}}}
}

// waitsBeforeTheFirstTrain reads the board before any plan and with a pending one without trains.
func waitsBeforeTheFirstTrain(t *testing.T, want bool, task *taskmodel.Task, trains *trainmocks.PlanReader, board *testtrain.Board) {
	t.Helper()
	ctx := tenant.Set(t.Context(), "acme")
	for name, plan := range map[string]*testtrain.Plan{"no plan yet": {}, "a pending plan without trains": {Asked: 1, AskedAt: utc.Now()}} {
		reads := 1
		if !want { // nothing waits, so the board goes on to list the tests
			reads = 2
		}
		trains.EXPECT().Of(mock.Anything, "acme", task.ID).Return(plan, nil).Times(reads)
		got, err := board.NotOver(ctx, task, nil)
		require.NoError(t, err)
		assert.Equal(t, want, got, name)
	}
}
