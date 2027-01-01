package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Endpoint is a project's model endpoint for agent runs (HERO-158): the
// owner's Anthropic proxy (cerber) base URL and a client key. The key is
// stored encrypted (AES-GCM with ENCRYPTION_KEY); pages show its last 4.
type Endpoint struct {
	ID         bson.ObjectID `bson:"_id,omitempty"`
	TenantID   string        `bson:"tenantID"`
	OwnerID    string        `bson:"ownerID,omitempty"`
	ProjectID  bson.ObjectID `bson:"projectID"`
	ProjectKey string        `bson:"projectKey"`
	BaseURL    string        `bson:"baseURL"`
	KeyEnc     string        `bson:"keyEnc"`
	KeyLast4   string        `bson:"keyLast4"`
	UpdatedAt  time.Time     `bson:"updatedAt"`
}
