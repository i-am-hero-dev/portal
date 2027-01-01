//go:build integration

package storage_test

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/automerge"
	automergemocks "iamhero.dev/internal/automerge/mocks"
	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverymocks "iamhero.dev/internal/delivery/service/mocks"
	deliverystore "iamhero.dev/internal/delivery/storage"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/handlers"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

const serverBudget = 80 * time.Millisecond

// The part of the button's POST and of its row that is the delivery record stays within the
// budget on MongoDB. The publish, the task and the release are stubbed here.
func TestMongo_BuildAgainWithinTheBudget(t *testing.T) {
	store := deliverystore.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "alice")
	stalled, release := context.WithCancel(context.Background())
	t.Cleanup(release)

	start := automergemocks.NewAgain(t)
	start.EXPECT().Again(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, delivery.AutoMergeRequest) error {
		<-stalled.Done()
		return nil
	}).Maybe()
	woken := &automerge.BuildEvents{Records: store, Start: start, Pauses: []time.Duration{0}}
	events := eventmocks.NewPublisher(t)
	events.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, e *eventmodel.Event) error {
		go func() { _ = woken.On(stalled, e) }()
		return nil
	})
	svc, err := deliverysvc.New(deliverysvc.Config{Storage: store, Publisher: events, Logger: zap.NewNop(),
		Tasks: deliverymocks.NewTasks(t), Routes: deliverymocks.NewRepoRoutes(t), Installs: deliverymocks.NewInstallations(t)})
	require.NoError(t, err)

	var posts, pages []time.Duration
	for n := 1; n <= 6; n++ {
		taskID := bson.NewObjectID()
		path := "/tasks/" + taskID.Hex() + "/release"
		rec := &deliverymodel.Delivery{TaskID: taskID, TaskKey: "DEMO-" + strconv.Itoa(n), ProjectID: bson.NewObjectID(),
			PRs: []deliverymodel.PR{{Repo: "acme/app", Number: n, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: "a1",
				Checks: []deliverymodel.PRCheck{{Name: "build", Conclusion: "failure", At: utc.Now()}},
				Gate:   &deliverymodel.MergeGate{SHA: "a1", Build: "build"}}}}
		task := &taskmodel.Task{ID: taskID, Key: rec.TaskKey, ProjectID: rec.ProjectID}
		require.NoError(t, store.Save(ctx, rec))
		app := fiber.New()
		app.Use(func(c fiber.Ctx) error {
			c.SetContext(tenant.Set(c.Context(), "alice"))
			return c.Next()
		})
		handlers.NewTask(&rowOf{task: task}, &rowOf{task: task}, svc).RegisterRoutes(app)

		form := url.Values{"repo": {"acme/app"}, "number": {strconv.Itoa(n)}, "sha": {"a1"}}
		post, body := timed(t, app, "POST", path+"/pulls/build", form)
		page, drawn := timed(t, app, "GET", path, nil)

		assert.Contains(t, body, "The build is asked for.")
		assert.Contains(t, drawn, "iamhero has not started it yet")
		saved, err := store.Find(ctx, rec.TaskID)
		require.NoError(t, err)
		require.Len(t, saved.Builds, 1)
		assert.Equal(t, deliverymodel.BuildAsked, saved.Builds[0].State)
		if n > 1 { // the first one dials
			posts, pages = append(posts, post), append(pages, page)
		}
	}
	slices.Sort(posts)
	slices.Sort(pages)
	t.Logf("POST %v, row %v", posts, pages)
	assert.Less(t, posts[len(posts)-1], serverBudget, "the slowest POST")
	assert.Less(t, pages[len(pages)-1], serverBudget, "the slowest row")
}

// timed serves one request and says how long it took.
func timed(t *testing.T, app *fiber.App, method, path string, form url.Values) (time.Duration, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	began := time.Now()
	resp, err := app.Test(req, dockertool.RequestLimit)
	took := time.Since(began)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 200, resp.StatusCode, string(body))
	return took, string(body)
}

// rowOf is the task and its release: the pull requests of the record, each with an ok.
type rowOf struct {
	handlers.TaskReleases // nothing else is asked for
	task                  *taskmodel.Task
}

func (r *rowOf) GetByID(context.Context, string) (*taskmodel.Task, error) { return r.task, nil }

func (r *rowOf) Candidate(context.Context, bson.ObjectID) (*release.State, error) {
	return &release.State{}, nil
}

func (r *rowOf) PullsOf(_ context.Context, rec *deliverymodel.Delivery) ([]release.Pull, error) {
	pulls := release.Pulls(rec, nil)
	for i := range pulls {
		pulls[i].Reviewed = release.ReviewOK
	}
	return pulls, nil
}
