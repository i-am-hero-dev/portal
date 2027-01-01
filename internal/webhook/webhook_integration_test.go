//go:build integration

package webhook_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"

	eventmodel "iamhero.dev/internal/event/model"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/internal/webhook/mocks"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func TestDispatch_SignedDeliveryAndRetry(t *testing.T) {
	type got struct {
		sig, event string
		body       []byte
	}
	calls := make(chan got, 4)
	var attempts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		calls <- got{sig: r.Header.Get("X-Iamhero-Signature"), event: r.Header.Get("X-Iamhero-Event"), body: b}
		if attempts.Add(1) == 1 { // first attempt fails, the retry succeeds
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	svc, store := newMockService(t, thoughtmocks.NewService(t))
	starter := mocks.NewDeliveryStarter(t)
	var jobs []webhook.DeliveryInput
	starter.EXPECT().StartDelivery(mock.Anything, mock.Anything).
		Run(func(_ context.Context, in webhook.DeliveryInput) { jobs = append(jobs, in) }).Return(nil).Once()
	svc.SetDeliveryStarter(starter)
	svc.SetHTTPClient(srv.Client()) // the safe client refuses 127.0.0.1 by design
	ctx := tenant.Set(context.Background(), "u1")
	sub, secret := createSub(ctx, t, svc, store, "agent", "task.completed")
	sub.URL = srv.URL

	data, _ := json.Marshal(map[string]string{"key": "DEMO-1"})
	var saved []byte
	var savedAs webhook.DeliveryInput
	store.EXPECT().EnabledFor(mock.Anything, "u1", "task.completed").Return([]*webhook.Subscription{sub}, nil).Once()
	store.EXPECT().SaveBody(mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, in webhook.DeliveryInput, body []byte) { savedAs, saved = in, body }).Return(nil).Once()
	store.EXPECT().EnabledFor(mock.Anything, "u1", "task.created").Return(nil, nil).Once()
	store.EXPECT().EnabledFor(mock.Anything, "u2", "task.completed").Return(nil, nil).Once()
	require.NoError(t, svc.Dispatch(context.Background(), &eventmodel.Event{EventID: "e1", EventType: "task.completed", TenantID: "u1", Timestamp: utc.Now(), Data: data}))
	require.NoError(t, svc.Dispatch(context.Background(), &eventmodel.Event{EventID: "e2", EventType: "task.created", TenantID: "u1", Data: data}), "not subscribed")
	require.NoError(t, svc.Dispatch(context.Background(), &eventmodel.Event{EventID: "e3", EventType: "task.completed", TenantID: "u2", Data: data}), "other tenant")

	require.Len(t, jobs, 1)
	require.Empty(t, calls, "the hub only queued work")
	require.Equal(t, "e1", jobs[0].DeliveryID)
	require.Equal(t, savedAs, jobs[0], "the worker is given what the body was saved under")
	store.EXPECT().FindSubscription(ofTenant("u1"), sub.ID).Return(sub, nil).Twice()
	store.EXPECT().Body(mock.Anything, savedAs).Return(saved, nil).Twice()
	outcome := store.EXPECT().SaveDeliveryOutcome(ofTenant("u1"), sub.ID, "e1", "delivered task.completed", false).Return(nil).Once()
	store.EXPECT().DropBody(mock.Anything, jobs[0]).Return(nil).Once().NotBefore(outcome)
	workflowEnv := temporaltest.NewEnv()
	workflowEnv.RegisterActivityWithOptions(svc.AttemptDelivery, activity.RegisterOptions{Name: webhook.DeliveryAttempt})
	workflowEnv.RegisterActivityWithOptions(func(ctx context.Context, in webhook.DeliveryInput, out webhook.DeliveryResult) error {
		return svc.FinishDelivery(ctx, nil, in, out)
	}, activity.RegisterOptions{Name: webhook.DeliveryOutcome})
	workflowEnv.ExecuteWorkflow(webhook.RunDelivery, jobs[0])
	require.NoError(t, workflowEnv.GetWorkflowError())
	require.Len(t, calls, 2)

	first, second := <-calls, <-calls
	assert.Len(t, calls, 0, "only the subscribed event of this tenant was sent")
	assert.Equal(t, "task.completed", second.event)
	assert.Equal(t, webhook.Sign(secret, second.body), second.sig, "receiver can verify")
	assert.Equal(t, first.body, second.body, "retry resends the same body")
	var env webhook.Envelope
	require.NoError(t, json.Unmarshal(second.body, &env))
	assert.Equal(t, "e1", env.ID)
}

// The cap is of the owner: both kinds in all their tenants, nobody else's.
func TestCount_AllTenantsOfTheOwner(t *testing.T) {
	svc, store := newMockService(t, thoughtmocks.NewService(t))
	ctx := context.Background()
	tenants := []string{bson.NewObjectID().Hex(), bson.NewObjectID().Hex()}
	store.EXPECT().CountIn(ctx, tenants).Return(4, nil).Once()
	n, err := svc.Count(ctx, tenants)
	require.NoError(t, err)
	assert.EqualValues(t, 4, n)
}
