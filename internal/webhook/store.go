package webhook

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Store is what the service needs from the persistence; Storage is the MongoDB one.
type Store interface {
	CreateSubscription(ctx context.Context, sub *Subscription) error
	ListSubscriptions(ctx context.Context) ([]*Subscription, error)
	FindSubscription(ctx context.Context, id bson.ObjectID) (*Subscription, error)
	EnabledFor(ctx context.Context, tenantID, t string) ([]*Subscription, error)
	DeleteSubscription(ctx context.Context, id bson.ObjectID) error
	SaveDeliveryOutcome(ctx context.Context, id bson.ObjectID, deliveryID, status string, failed bool) error
	StartTest(ctx context.Context, id bson.ObjectID, key string) error
	EndTest(ctx context.Context, id bson.ObjectID, key string) error
	CreateHook(ctx context.Context, h *InboundHook) error
	ListHooks(ctx context.Context) ([]*InboundHook, error)
	CountIn(ctx context.Context, tenantIDs []string) (int64, error)
	HookByTokenHash(ctx context.Context, hash string) (*InboundHook, error)
	TouchHook(ctx context.Context, id bson.ObjectID, at time.Time) error
	DeleteHook(ctx context.Context, id bson.ObjectID) error
	SaveBody(ctx context.Context, in DeliveryInput, body []byte) error
	Body(ctx context.Context, in DeliveryInput) ([]byte, error)
	DropBody(ctx context.Context, in DeliveryInput) error
}

var _ Store = (*Storage)(nil)
