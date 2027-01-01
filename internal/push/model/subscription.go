// Package model holds the push subscription.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Subscription is one browser (device) that agreed to receive pushes.
// Stored in "push_subscriptions". The endpoint is a capability URL of the
// browser vendor's push service: whoever knows it plus the keys can push to
// the device, so it is never put into HTML, logs or API responses.
type Subscription struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	UserID   string        `bson:"userID"`
	// Endpoint is unique across the collection.
	Endpoint string `bson:"endpoint"`
	// P256dh and Auth are the browser's public key and auth secret
	// (base64url) that the payload is encrypted to.
	P256dh string `bson:"p256dh"`
	Auth   string `bson:"auth"`
	// UserAgent labels the device in the settings list (truncated).
	UserAgent string    `bson:"userAgent,omitempty"`
	CreatedAt time.Time `bson:"createdAt"`
}
