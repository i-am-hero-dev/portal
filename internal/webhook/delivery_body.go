package webhook

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// bodyKeep bounds how long a body stays when its delivery never ends; a
// finished delivery removes it at once.
const bodyKeep = time.Hour

// errNoBody: the stored body is gone, so there is nothing to send.
var errNoBody = errors.New("the delivery body is no longer stored")

// deliveryBody is what one delivery sends. It is kept here and not in the
// workflow input: Temporal keeps its history for days, and task text must not
// be in it. The text is already masked (payloadFor).
type deliveryBody struct {
	ID        string    `bson:"_id"` // the delivery's workflow id
	TenantID  string    `bson:"tenantID"`
	Body      []byte    `bson:"body"`
	CreatedAt time.Time `bson:"createdAt"`
}

// SaveBody keeps the body of a delivery; a redelivered event changes nothing.
func (s *Storage) SaveBody(ctx context.Context, in DeliveryInput, body []byte) error {
	doc := deliveryBody{ID: deliveryWorkflowID(in), TenantID: in.TenantID, Body: body, CreatedAt: utc.Now()}
	if _, err := s.bodies.UpdateByID(ctx, doc.ID, bson.D{{Key: "$setOnInsert", Value: doc}}, options.UpdateOne().SetUpsert(true)); err != nil && !mongo.IsDuplicateKeyError(err) {
		return fmt.Errorf("store webhook body: %w", err)
	}
	return nil
}

// Body returns the stored body, errNoBody when it is gone.
func (s *Storage) Body(ctx context.Context, in DeliveryInput) ([]byte, error) {
	var doc deliveryBody
	err := s.bodies.FindOne(ctx, bson.D{{Key: "_id", Value: deliveryWorkflowID(in)}, {Key: "tenantID", Value: in.TenantID}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errNoBody
	}
	if err != nil {
		return nil, fmt.Errorf("load webhook body: %w", err)
	}
	return doc.Body, nil
}

// DropBody removes the body of a finished delivery.
func (s *Storage) DropBody(ctx context.Context, in DeliveryInput) error {
	if _, err := s.bodies.DeleteOne(ctx, bson.D{{Key: "_id", Value: deliveryWorkflowID(in)}, {Key: "tenantID", Value: in.TenantID}}); err != nil {
		return fmt.Errorf("drop webhook body: %w", err)
	}
	return nil
}

func (s *Storage) ensureBodyIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.bodies, []mongo.IndexModel{{
		Keys: bson.D{{Key: "createdAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(int32(bodyKeep / time.Second)),
	}}); err != nil {
		return fmt.Errorf("ensure webhook body indexes: %w", err)
	}
	return nil
}
