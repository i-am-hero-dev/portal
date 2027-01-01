//go:build integration

package webhook_test

import (
	"context"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/webhook"
	"iamhero.dev/internal/webhook/mocks"
)

// delivery is what the store is asked about for one delivery of task.updated.
func delivery(sub *webhook.Subscription, event string) webhook.DeliveryInput {
	return webhook.DeliveryInput{TenantID: "u1", SubscriptionID: sub.ID.Hex(), EventType: "task.updated", DeliveryID: event}
}

// expectDispatch expects each dispatch of the event to queue a, then b, and returns the
// bodies given to the store by subscription id.
func expectDispatch(store *mocks.Store, ids map[string]string, subs map[string]*webhook.Subscription, event string, times int) map[string][]byte {
	bodies := map[string][]byte{}
	save := func(_ context.Context, in webhook.DeliveryInput, body []byte) { bodies[in.SubscriptionID] = body }
	list := []*webhook.Subscription{subs["a"], subs["b"]}
	for range times {
		calls := []*mock.Call{store.EXPECT().EnabledFor(mock.Anything, "u1", "task.updated").Return(list, nil).Once()}
		for _, name := range []string{"a", "b"} {
			in := delivery(subs[name], event)
			in.SubscriptionID = ids[name]
			calls = append(calls, store.EXPECT().SaveBody(mock.Anything, in, mock.Anything).Run(save).Return(nil).Once())
		}
		mock.InOrder(calls...)
	}
	return bodies
}

// expectDelivery expects the attempts of one delivery and then its end.
func expectDelivery(store *mocks.Store, sub *webhook.Subscription, event string, body []byte, attempts int, status string, failed bool) {
	store.EXPECT().FindSubscription(ofTenant("u1"), sub.ID).Return(sub, nil).Times(attempts)
	store.EXPECT().Body(mock.Anything, delivery(sub, event)).Return(body, nil).Times(attempts)
	expectFinish(store, sub, event, status, failed)
}

// expectFinish expects the outcome to be stored before the body is dropped.
func expectFinish(store *mocks.Store, sub *webhook.Subscription, event, status string, failed bool) {
	saved := store.EXPECT().SaveDeliveryOutcome(ofTenant("u1"), sub.ID, event, status, failed).Return(nil).Once()
	store.EXPECT().DropBody(mock.Anything, delivery(sub, event)).Return(nil).Once().NotBefore(saved)
}
