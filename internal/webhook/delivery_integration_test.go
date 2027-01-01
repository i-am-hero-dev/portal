//go:build integration

package webhook_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	sdkmocks "go.temporal.io/sdk/mocks"

	eventmodel "iamhero.dev/internal/event/model"
	thoughtmocks "iamhero.dev/internal/thought/mocks"
	"iamhero.dev/internal/webhook"
	"iamhero.dev/internal/webhook/mocks"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// temporalFake is Temporal as the hub sees it: an id runs once, and the input
// of every start is kept as the history would keep it.
func temporalFake(t *testing.T, history map[string]string) client.Client {
	c := sdkmocks.NewClient(t)
	c.On("ExecuteWorkflow", mock.Anything, mock.Anything, webhook.DeliveryWorkflow, mock.Anything).Return(
		func(_ context.Context, o client.StartWorkflowOptions, _ any, args ...any) (client.WorkflowRun, error) {
			require.Equal(t, enumspb.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE, o.WorkflowIDReusePolicy)
			if _, seen := history[o.ID]; seen {
				return nil, serviceerror.NewWorkflowExecutionAlreadyStarted("again", "", "")
			}
			in, err := json.Marshal(args[0])
			require.NoError(t, err)
			history[o.ID] = string(in)
			return nil, nil
		})
	return c
}

// asWaiter runs one queued workflow with everything the waiter registers and
// returns the activities it scheduled.
func asWaiter(t *testing.T, svc *webhook.Service, name, input string) []string {
	t.Helper()
	var in webhook.DeliveryInput
	require.NoError(t, json.Unmarshal([]byte(input), &in))
	env := temporaltest.NewEnv()
	svc.RegisterOn(env, nil)
	var used []string
	env.SetOnActivityStartedListener(func(a *activity.Info, _ context.Context, _ converter.EncodedValues) {
		used = append(used, a.ActivityType.Name)
	})
	env.ExecuteWorkflow(name, in)
	require.NoError(t, env.GetWorkflowError())
	return slices.Compact(used)
}

func TestDelivery_IDsInTemporalBodyInMongo(t *testing.T) {
	var mu sync.Mutex
	var got []string
	refuse := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		got = append(got, r.URL.Path+" "+string(b))
		if refuse {
			w.WriteHeader(http.StatusBadGateway)
		}
	}))
	defer srv.Close()
	svc, store := newMockService(t, thoughtmocks.NewService(t))
	svc.SetHTTPClient(srv.Client()) // the safe client refuses 127.0.0.1 by design
	history := map[string]string{}
	svc.SetDeliveryStarter(webhook.TemporalDelivery{Client: temporalFake(t, history), Queue: "q"})
	ctx := tenant.Set(context.Background(), "u1")
	ids, subs := map[string]string{}, map[string]*webhook.Subscription{}
	for _, name := range []string{"a", "b"} {
		sub, _ := createSub(ctx, t, svc, store, name, "task.updated")
		sub.URL = srv.URL + "/" + name // the safe check refuses it at creation
		ids[name], subs[name] = sub.ID.Hex(), sub
	}
	event := func(id string) *eventmodel.Event {
		data := json.RawMessage(`{"id":"` + bson.NewObjectID().Hex() + `","key":"DEMO-1","title":"Quiet title"}`)
		return &eventmodel.Event{EventID: id, EventType: "task.updated", TenantID: "u1", Timestamp: utc.Now(), Data: data}
	}
	idOf := func(name, event string) string { return "webhook-delivery-u1-" + ids[name] + "-" + event }

	// One workflow per subscription, named by the delivery, however often the bus sends the event.
	first := event("e1")
	bodies := expectDispatch(store, ids, subs, "e1", 3) // two now, one late below
	require.NoError(t, svc.Dispatch(ctx, first))
	require.NoError(t, svc.Dispatch(ctx, first))
	require.Len(t, history, 2)
	require.Len(t, bodies, 2, "one stored body per delivery, whatever the bus repeats")
	for _, name := range []string{"a", "b"} {
		expectDelivery(store, subs[name], "e1", bodies[ids[name]], 1, "delivered task.updated", false)
		require.JSONEq(t, `{"TenantID":"u1","SubscriptionID":"`+ids[name]+`","EventType":"task.updated","DeliveryID":"e1"}`, history[idOf(name, "e1")], "no task text")
		require.Equal(t, []string{"webhook.attempt_stored", "webhook.outcome_stored"}, asWaiter(t, svc, webhook.DeliveryWorkflow, history[idOf(name, "e1")]),
			"an older waiter knows none of these names")
	}
	require.Len(t, got, 2)
	assert.Contains(t, got[0], "/a ")
	assert.Contains(t, got[0], "Quiet title")
	require.NoError(t, svc.Dispatch(ctx, first))
	require.Len(t, history, 2, "a late redelivery starts nothing")

	// The workflow retries; the hub only queued.
	got, refuse = nil, true
	bodies = expectDispatch(store, ids, subs, "e2", 1)
	require.NoError(t, svc.Dispatch(ctx, event("e2")))
	require.Empty(t, got)
	expectDelivery(store, subs["a"], "e2", bodies[ids["a"]], 3, "failed: answered 502", true)
	asWaiter(t, svc, webhook.DeliveryWorkflow, history[idOf("a", "e2")])
	require.Len(t, got, 3)
	assert.Equal(t, got[0], got[2], "every attempt sends the same body")

	// A task with run secrets: neither the stored nor the sent body has its text.
	got, refuse = nil, false
	secretRuns := mocks.NewSecretRuns(t)
	secretRuns.EXPECT().TaskHadSecrets(mock.Anything, "u1", mock.Anything).Return(true, nil).Once()
	svc.SetSecretRuns(secretRuns)
	bodies = expectDispatch(store, ids, subs, "e3", 1)
	require.NoError(t, svc.Dispatch(ctx, event("e3")))
	assert.NotContains(t, string(bodies[ids["a"]]), "Quiet title")
	expectDelivery(store, subs["a"], "e3", bodies[ids["a"]], 1, "delivered task.updated", false)
	asWaiter(t, svc, webhook.DeliveryWorkflow, history[idOf("a", "e3")])
	require.Len(t, got, 1)
	assert.NotContains(t, got[0], "Quiet title")
	assert.Contains(t, got[0], `"key":"DEMO-1"`)
	assert.Contains(t, got[0], webhook.RedactedNote)

	// A body that is gone is not sent as an empty one.
	got = nil
	gone := delivery(subs["b"], "e3")
	store.EXPECT().FindSubscription(ofTenant("u1"), subs["b"].ID).Return(subs["b"], nil).Once()
	store.EXPECT().Body(mock.Anything, gone).Return(nil, webhook.ErrNoBody).Once() // not retried
	expectFinish(store, subs["b"], "e3", "failed: "+webhook.ErrNoBody.Error(), true)
	asWaiter(t, svc, webhook.DeliveryWorkflow, history[idOf("b", "e3")])
	assert.Empty(t, got)
	// A delivery queued by the previous version brings its own body and keeps the
	// activity names that its history may already have.
	store.EXPECT().FindSubscription(ofTenant("u1"), subs["b"].ID).Return(subs["b"], nil).Once()
	legacy := delivery(subs["b"], "e0")
	legacy.LegacyBody = json.RawMessage(`{"id":"old"}`)
	store.EXPECT().SaveDeliveryOutcome(ofTenant("u1"), subs["b"].ID, "e0", "delivered task.updated", false).Return(nil).Once()
	store.EXPECT().DropBody(mock.Anything, legacy).Return(nil).Once()
	used := asWaiter(t, svc, "webhook.deliver", `{"TenantID":"u1","SubscriptionID":"`+ids["b"]+`","EventType":"task.updated","DeliveryID":"e0","Body":{"id":"old"}}`)
	require.Equal(t, []string{`/b {"id":"old"}`}, got)
	require.Equal(t, []string{"webhook.attempt", "webhook.outcome"}, used)
}
