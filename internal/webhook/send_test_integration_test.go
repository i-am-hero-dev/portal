//go:build integration

package webhook_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"

	"iamhero.dev/internal/event"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/settingscheck"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/internal/webhook/mocks"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// inBackground runs the real workflow beside the request, as the waiter does.
func inBackground(svc *webhook.Service, pub event.Publisher, done chan<- error) func(context.Context, webhook.DeliveryInput) error {
	return func(_ context.Context, in webhook.DeliveryInput) error {
		go func() {
			env := temporaltest.NewEnv()
			env.RegisterActivityWithOptions(svc.AttemptDelivery, activity.RegisterOptions{Name: webhook.DeliveryAttempt})
			env.RegisterActivityWithOptions(func(ctx context.Context, in webhook.DeliveryInput, r webhook.DeliveryResult) error {
				return svc.FinishDelivery(ctx, pub, in, r)
			}, activity.RegisterOptions{Name: webhook.DeliveryOutcome})
			env.ExecuteWorkflow(webhook.RunDelivery, in)
			done <- env.GetWorkflowError()
		}()
		return nil
	}
}

// The endpoint stays silent until the test lets it answer, so an answer to
// the request before that proves the request does not wait for it.
func TestSendTest_SilentEndpointDoesNotHoldTheRequest(t *testing.T) {
	answer, arrived := make(chan struct{}), make(chan struct{}, 1)
	letAnswer := sync.OnceFunc(func() { close(answer) })
	endpoint := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		arrived <- struct{}{}
		<-answer
		w.WriteHeader(http.StatusNoContent)
	}))
	defer endpoint.Close()
	defer letAnswer() // before Close, which waits for the request

	svc, store := newMockService(t, thoughtmocks.NewService(t))
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc.WithTestResults(settingscheck.Results{Redis: rdb})
	svc.SetHTTPClient(endpoint.Client()) // the safe client refuses 127.0.0.1 by design
	hub := live.NewHub(0, 0, nil)
	pub := eventmocks.NewPublisher(t)
	waiter, done := mocks.NewDeliveryStarter(t), make(chan error, 1)
	svc.SetDeliveryStarter(waiter)

	ctx := tenant.Set(context.Background(), "u1")
	sub, _ := createSub(ctx, t, svc, store, "receiver", "task.completed")
	sub.URL = endpoint.URL // the safe check refuses it at creation
	// finds states what the next reads of the subscription and of the page's list give.
	finds := func(found *webhook.Subscription, times int) {
		store.EXPECT().FindSubscription(ofTenant("u1"), sub.ID).Return(found, nil).Times(times)
	}
	lists := func(shown webhook.Subscription) {
		store.EXPECT().ListSubscriptions(ofTenant("u1")).Return([]*webhook.Subscription{&shown}, nil).Once()
		store.EXPECT().ListHooks(ofTenant("u1")).Return(nil, nil).Once()
	}

	app := fiber.New()
	app.Use(func(c fiber.Ctx) error { c.SetContext(tenant.Set(c.Context(), "u1")); return c.Next() })
	webhook.NewHandler(svc).RegisterRoutes(app)
	live.NewHandler(hub, nil).RegisterRoutes(app)
	ln, err := newLocalListener()
	require.NoError(t, err)
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	t.Cleanup(func() { _ = app.ShutdownWithTimeout(time.Second) })
	base := "http://" + ln.Addr().String()
	limit, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	path := "/settings/webhooks/out/" + sub.ID.Hex() + "/test"

	open, err := http.NewRequestWithContext(limit, http.MethodGet, base+"/events/stream", http.NoBody)
	require.NoError(t, err)
	stream, err := http.DefaultClient.Do(open)
	require.NoError(t, err)
	defer func() { _ = stream.Body.Close() }()
	lines := bufio.NewScanner(stream.Body)
	require.True(t, lines.Scan(), "the stream is open")

	keys := make(chan string, 1) // the key is made by the server's goroutine
	running := *sub
	finds(sub, 1) // the press
	store.EXPECT().StartTest(ofTenant("u1"), sub.ID, mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, k string) { keys <- k }).Return(nil).Once()
	var saved []byte
	var savedAs webhook.DeliveryInput
	store.EXPECT().SaveBody(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, in webhook.DeliveryInput, body []byte) { savedAs, saved = in, body }).Return(nil).Once()
	run := inBackground(svc, pub, done)
	waiter.EXPECT().StartDelivery(mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, in webhook.DeliveryInput) error {
			assert.Equal(t, savedAs, in, "the worker is given what the body was saved under")
			return run(ctx, in)
		}).Once()
	finds(sub, 1) // the attempt
	queued := mock.MatchedBy(func(in webhook.DeliveryInput) bool { return assert.ObjectsAreEqual(savedAs, in) })
	store.EXPECT().Body(mock.Anything, queued).
		RunAndReturn(func(context.Context, webhook.DeliveryInput) ([]byte, error) { return saved, nil }).Once()
	code, html := request(limit, t, http.MethodPost, base+path)
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, html, "sending test…")
	var key string
	select {
	case key = <-keys:
	case <-limit.Done():
		t.Fatal("the press stored no test key")
	}
	running.TestKey = key
	require.Equal(t, key, html[strings.Index(html, path+"/")+len(path)+1:][:24])
	select {
	case <-arrived: // the attempt has read all it needs from the store
	case <-limit.Done():
		t.Fatal("the attempt did not reach the endpoint")
	}
	finds(&running, 1)
	code, _ = request(limit, t, http.MethodGet, base+path+"/"+key)
	require.Equal(t, http.StatusNoContent, code, "still running")

	lists(running)
	_, html = request(limit, t, http.MethodGet, base+"/settings/webhooks")
	assert.Contains(t, html, path+"/"+key, "a reload during the test waits for it")
	finds(&running, 1) // no StartTest and no second start: the mocks would fail
	_, html = request(limit, t, http.MethodPost, base+path)
	assert.Contains(t, html, path+"/"+key, "a second press waits for the running test")
	lost := bson.NewObjectIDFromTimestamp(utc.Now().Add(-webhook.DeliveryTimeout - 2*time.Second)).Hex()
	finds(&running, 1)
	_, html = request(limit, t, http.MethodGet, base+path+"/"+lost)
	assert.Contains(t, html, webhook.TestLost)

	outcome := store.EXPECT().SaveDeliveryOutcome(ofTenant("u1"), sub.ID, key, "delivered ping", false).Return(nil).Once()
	store.EXPECT().DropBody(mock.Anything, mock.Anything).Return(nil).Once()
	end := store.EXPECT().EndTest(ofTenant("u1"), sub.ID, key).Return(nil).Once().NotBefore(outcome)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, e *eventmodel.Event) error {
		hub.Handle(e) // to the stream of the open page
		return nil
	}).Twice().NotBefore(end)
	letAnswer()
	event := ""
	for event != "event: "+live.EventSettingsTestReady && lines.Scan() {
		event = lines.Text()
	}
	require.True(t, lines.Scan(), "the event did not come: %v", lines.Err())
	require.Equal(t, "data: "+key, lines.Text())
	finds(sub, 1)
	code, html = request(limit, t, http.MethodGet, base+path+"/"+key)
	require.Equal(t, http.StatusOK, code)
	assert.Contains(t, html, "last · delivered ping")
	select {
	case err = <-done:
		require.NoError(t, err)
	case <-limit.Done():
		t.Fatal("the delivery did not end")
	}

	// The stream is closed; a reload reads the stored result.
	_ = stream.Body.Close()
	now := utc.Now()
	hourAgo := now.Add(-time.Hour)
	delivered := *sub
	delivered.LastStatus, delivered.LastDeliveryAt = "delivered ping", &now
	lists(delivered)
	_, html = request(limit, t, http.MethodGet, base+"/settings/webhooks")
	assert.Contains(t, html, "last · delivered ping")
	assert.NotContains(t, html, "sending test…")

	// A test that never ended is named beside an older delivery, not a newer one.
	delivered.TestKey = lost
	lists(delivered)
	_, html = request(limit, t, http.MethodGet, base+"/settings/webhooks")
	assert.NotContains(t, html, webhook.TestLost)
	delivered.LastDeliveryAt = &hourAgo
	lists(delivered)
	_, html = request(limit, t, http.MethodGet, base+"/settings/webhooks")
	assert.Contains(t, html, webhook.TestLost)
	assert.Contains(t, html, "last · delivered ping")

	// Deleted in another tab: both the press and the waiting line say so.
	store.EXPECT().DeleteSubscription(ofTenant("u1"), sub.ID).Return(nil).Once()
	require.NoError(t, svc.DeleteSubscription(ctx, sub.ID.Hex()))
	store.EXPECT().FindSubscription(ofTenant("u1"), sub.ID).Return(nil, webhook.ErrNotFound).Twice()
	for method, url := range map[string]string{http.MethodPost: base + path, http.MethodGet: base + path + "/" + key} {
		code, html = request(limit, t, method, url)
		assert.Equal(t, http.StatusOK, code)
		assert.Contains(t, html, webhook.WebhookGone)
	}
}

func newLocalListener() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }

func request(ctx context.Context, t *testing.T, method, url string) (code int, body string) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, method, url, http.NoBody)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}
