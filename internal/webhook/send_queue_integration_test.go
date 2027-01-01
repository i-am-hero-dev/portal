//go:build integration

package webhook_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/settingscheck"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/internal/webhook/mocks"
	"iamhero.dev/pkg/tenant"
)

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSendTest_QueuesWithoutDialingAndWorkerPublishes(t *testing.T) {
	svc, store := newMockService(t, thoughtmocks.NewService(t))
	cache := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc.WithTestResults(settingscheck.Results{Redis: rdb})
	starter := mocks.NewDeliveryStarter(t)
	var jobs []webhook.DeliveryInput
	svc.SetDeliveryStarter(starter)
	called := make(chan struct{}, 1)
	svc.SetHTTPClient(&http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
		called <- struct{}{}
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody, Request: r}, nil
	})})
	ctx := tenant.Set(context.Background(), "u1")
	sub, _ := createSub(ctx, t, svc, store, "receiver", "task.completed")

	var started string
	var saved []byte
	var savedAs webhook.DeliveryInput
	find := store.EXPECT().FindSubscription(ofTenant("u1"), sub.ID).Return(sub, nil).Once()
	start := store.EXPECT().StartTest(ofTenant("u1"), sub.ID, mock.Anything).
		Run(func(_ context.Context, _ bson.ObjectID, key string) { started = key }).Return(nil).Once()
	save := store.EXPECT().SaveBody(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, in webhook.DeliveryInput, body []byte) { savedAs, saved = in, body }).Return(nil).Once()
	queue := starter.EXPECT().StartDelivery(mock.Anything, mock.Anything).
		Run(func(_ context.Context, in webhook.DeliveryInput) { jobs = append(jobs, in) }).Return(nil).Once()
	mock.InOrder(find, start, save, queue)
	key, err := svc.SendTest(ctx, sub.ID.Hex())
	require.NoError(t, err)
	require.Empty(t, called)
	require.Len(t, jobs, 1)
	require.Equal(t, key, jobs[0].DeliveryID)
	require.Equal(t, key, started)
	require.Equal(t, savedAs, jobs[0], "the worker is given what the body was saved under")

	var last *eventmodel.Event
	pub := eventmocks.NewPublisher(t)
	// The list and then the test are announced; each reader of the event reads the status.
	store.EXPECT().FindSubscription(ofTenant("u1"), sub.ID).Return(sub, nil).Times(3)
	store.EXPECT().Body(mock.Anything, savedAs).Return(saved, nil).Once()
	outcome := store.EXPECT().SaveDeliveryOutcome(ofTenant("u1"), sub.ID, key, "delivered ping", false).Return(nil).Once()
	drop := store.EXPECT().DropBody(mock.Anything, jobs[0]).Return(nil).Once()
	end := store.EXPECT().EndTest(ofTenant("u1"), sub.ID, key).Return(nil).Once()
	publish := pub.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, e *eventmodel.Event) error {
		last = e
		result, done, readErr := svc.TestStatus(ctx, sub.ID.Hex(), key)
		require.NoError(t, readErr)
		require.True(t, done, "the event may read the status before the workflow finishes")
		require.Equal(t, "delivered ping", result.Status)
		return nil
	}).Twice()
	mock.InOrder(outcome, drop, end, publish)
	require.NoError(t, svc.AttemptDelivery(ctx, jobs[0]))
	require.NoError(t, svc.FinishDelivery(ctx, pub, jobs[0], webhook.DeliveryResult{Status: "delivered ping"}))
	require.Len(t, called, 1)
	require.NotNil(t, last)
	messages := live.MapEvent(last)
	require.Equal(t, []live.Message{{Event: live.EventSettingsTestReady, Data: key}}, messages)
}
