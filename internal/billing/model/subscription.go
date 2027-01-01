package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Subscription represents a tenant's subscription record.
type Subscription struct {
	ID           bson.ObjectID `bson:"_id,omitempty"       json:"id"`
	TenantID     string        `bson:"tenantID"            json:"tenantID"`
	Tier         Tier          `bson:"tier"                json:"tier"`
	PreviousTier Tier          `bson:"previousTier"        json:"previousTier,omitempty"`
	// Plan is the capacity plan (HERO-260). Empty on records that predate
	// plans, which Plan.Entitlements treats as owner (unlimited).
	Plan      Plan      `bson:"plan,omitempty" json:"plan,omitempty"`
	ChangedAt time.Time `bson:"changedAt"           json:"changedAt"`
	CreatedAt time.Time `bson:"createdAt"           json:"createdAt"`
	UpdatedAt time.Time `bson:"updatedAt"           json:"updatedAt"`
}
