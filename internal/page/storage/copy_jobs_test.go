//go:build integration

package storage_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/testsuite"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/page"
	"iamhero.dev/internal/settingscheck"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/temporaltest"
	wmocks "iamhero.dev/pkg/temporaltest/mocks"
)

// copyBench is a hub whose copies are queued, not run: work runs the last one.
type copyBench struct {
	s       *bench
	blobs   *stagedObjects
	queued  page.CopyInput
	status  enumspb.WorkflowExecutionStatus // what Temporal says of a copy with no stored result
	sent    []*eventmodel.Event
	results settingscheck.Results
}

func newCopyBench(t *testing.T) *copyBench {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	store, blobs := newStageStore(t)
	b := &copyBench{
		blobs: blobs, results: settingscheck.Results{Redis: rdb},
		status: enumspb.WORKFLOW_EXECUTION_STATUS_RUNNING,
	}
	tc := mocks.NewClient(t)
	tc.On("ExecuteWorkflow", mock.Anything, mock.Anything, "page.publish_copy", mock.Anything).Maybe().
		Run(func(args mock.Arguments) { b.queued = args.Get(3).(page.CopyInput) }).Return(nil, nil) //nolint:errcheck // a wrong type fails the test
	tc.On("DescribeWorkflow", mock.Anything, mock.Anything, "").Maybe().Return(
		func(context.Context, string, string) *client.WorkflowExecutionDescription {
			return &client.WorkflowExecutionDescription{RawResponse: &workflowservice.DescribeWorkflowExecutionResponse{
				WorkflowExecutionInfo: &workflowpb.WorkflowExecutionInfo{Status: b.status},
			}}
		}, nil)
	b.s = newSvc(t)
	b.s.use(page.NewR2Blobs(store))
	b.s.WithCopyJobs(page.TemporalCopies{Client: tc, Queue: "q", Results: b.results})
	return b
}

// copyWorker takes the workflow and the activities of the copies into a test environment.
func copyWorker(t *testing.T, env *testsuite.TestWorkflowEnvironment) *wmocks.Worker {
	t.Helper()
	w := wmocks.NewWorker(t)
	w.EXPECT().RegisterWorkflowWithOptions(mock.Anything, mock.Anything).Run(env.RegisterWorkflowWithOptions).Return()
	w.EXPECT().RegisterActivityWithOptions(mock.Anything, mock.Anything).Run(env.RegisterActivityWithOptions).Return()
	return w
}

func (b *copyBench) work(t *testing.T) error {
	t.Helper()
	env := temporaltest.NewEnv()
	events := eventmocks.NewPublisher(t)
	events.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, evt *eventmodel.Event) error {
		b.sent = append(b.sent, evt)
		return nil
	})
	page.RegisterCopyJobs(copyWorker(t, env), b.s.Service, b.results, events)
	env.ExecuteWorkflow("page.publish_copy", b.queued)
	require.Len(t, b.sent, 1, "the waiting page is told either way")
	require.Equal(t, live.SettingsTestReadyTopic, b.sent[0].EventType)
	require.Contains(t, string(b.sent[0].Data), b.queued.Target.Hex())
	return env.GetWorkflowError()
}

func TestPublicCopy_QueuesWithoutReadingAndPublishesInWorker(t *testing.T) {
	t.Parallel()
	b := newCopyBench(t)
	ctx := ctxFor("A")
	task := bson.NewObjectID()
	source := publish(t, b.s, task)
	app := answersApp(t, b.s, map[string]bson.ObjectID{"HERO-1": task})

	path := "/settings/pages/copy/" + source.ID.Hex()
	status, _ := call(t, app, http.MethodPost, path, "")
	require.Equal(t, http.StatusNoContent, status)
	require.Equal(t, source.ID, b.queued.Source)
	require.Equal(t, source.Version, b.queued.Version)
	require.Zero(t, b.blobs.reads)
	require.Equal(t, 1, b.blobs.puts, "only the original exists")

	target := b.queued.Target.Hex()
	status, body := call(t, app, http.MethodGet, "/settings/pages?copy="+target+"&source="+source.ID.Hex(), "")
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, body, "Publishing public copy…")
	require.Contains(t, body, "settings-test-ready-"+target+" from:body")

	progress := path + "/status/" + target
	status, body = call(t, app, http.MethodGet, progress, "")
	require.Equal(t, http.StatusNoContent, status, "a running copy leaves the line alone")
	require.Empty(t, body)

	require.NoError(t, b.work(t))
	public, err := b.s.GetPublic(ctx, target)
	require.NoError(t, err)
	require.Equal(t, source.SHA256, public.SHA256)
	require.Equal(t, 1, b.blobs.reads)
	require.Equal(t, 2, b.blobs.puts)

	_, err = b.s.Delete(ctx, source.ID.Hex())
	require.NoError(t, err)
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, progress, http.NoBody), dockertool.RequestLimit)
	require.NoError(t, err)
	made, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode, "also when the source is gone by now")
	require.Equal(t, "/settings/pages?new="+target, resp.Header.Get("HX-Replace-Url"))
	require.Regexp(t, `<div [^>]*id="public-pages" hx-swap-oob="true"`, string(made))
	require.Contains(t, string(made), ">NEW<")
	require.NotContains(t, string(made), "settings-test-ready", "the line is done waiting")
}

func TestPublicCopy_SaysWhyNoPageWasMade(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("A")
	cases := map[string]struct {
		before func(*testing.T, *copyBench)
		reason string
	}{
		"source changed": {func(_ *testing.T, b *copyBench) { b.queued.Version++ }, "the page changed before it could be copied"},
		"account switched off": {func(t *testing.T, b *copyBench) {
			t.Helper()
			_, err := b.s.DisableAccount(ctx, "A", "test")
			require.NoError(t, err)
		}, "publishing pages is switched off for this account"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			b := newCopyBench(t)
			task := bson.NewObjectID()
			source := publish(t, b.s, task)
			app := answersApp(t, b.s, map[string]bson.ObjectID{"HERO-1": task})
			path := "/settings/pages/copy/" + source.ID.Hex()
			status, _ := call(t, app, http.MethodPost, path, "")
			require.Equal(t, http.StatusNoContent, status)
			tc.before(t, b)
			require.Error(t, b.work(t))
			status, body := call(t, app, http.MethodGet, path+"/status/"+b.queued.Target.Hex(), "")
			require.Equal(t, http.StatusOK, status)
			require.Contains(t, body, "The page was not shared: "+tc.reason)
			require.NotContains(t, body, "hx-get", "the page stops asking")
		})
	}
}

func TestPublicCopy_EndsWithoutAStoredResult(t *testing.T) {
	t.Parallel()
	b := newCopyBench(t)
	task := bson.NewObjectID()
	source := publish(t, b.s, task)
	app := answersApp(t, b.s, map[string]bson.ObjectID{"HERO-1": task})
	path := "/settings/pages/copy/" + source.ID.Hex() + "/status/" + bson.NewObjectID().Hex()

	b.status = enumspb.WORKFLOW_EXECUTION_STATUS_TIMED_OUT
	_, body := call(t, app, http.MethodGet, path, "")
	require.Contains(t, body, "press SHARE on the task again")

	_, err := b.s.Delete(ctxFor("A"), source.ID.Hex())
	require.NoError(t, err)
	_, body = call(t, app, http.MethodGet, path, "")
	require.Contains(t, body, "the page no longer exists")
}

func TestDelete_LeavesTheObjectToTheQueue(t *testing.T) {
	t.Parallel()
	b := newCopyBench(t)
	var queued []string
	b.s.WithObjectDeletion(func(_ context.Context, key string) error {
		queued = append(queued, key)
		return nil
	})
	source := publish(t, b.s, bson.NewObjectID())
	_, err := b.s.Delete(ctxFor("A"), source.ID.Hex())
	require.NoError(t, err)
	require.Equal(t, []string{source.StorageKey}, queued)
	require.Contains(t, b.blobs.data, source.StorageKey, "the request itself removes nothing")
}
