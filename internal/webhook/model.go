// Package webhook delivers task events to URLs the user subscribes
// (outbound) and turns posts to secret URLs into inbox items (inbound).
//
// Outbound: each subscription lists event types; the hub's event router
// hands every task event to the Dispatcher, which POSTs a signed JSON
// envelope to matching subscriptions of that tenant. Signature header:
// X-Iamhero-Signature: sha256=<hex HMAC-SHA256(secret, body)>.
//
// Inbound: POST /hooks/in/<token> (no login) captures the body into the
// user's inbox. Only a hash of the token is stored. The sender must sign the
// raw body with the hook's own secret, same header format as outbound: the
// URL alone can leak (logs, proxies, browser history), the secret is never in it.
package webhook

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Purposes the signing secrets are sealed for (pkg/crypto Keyring, HERO-268):
// a secret only opens in its own field of its own record.
const (
	PurposeWebhookSecret = "webhook.secret"
	PurposeInboundSecret = "inbound.secret"
)

// Events a subscription can receive.
var KnownEvents = []string{
	"task.created", "task.updated", "task.completed", "task.deleted",
	"task.comment.created", "task.claimed", "task.released", "task.assigned", "thought.created",
}

// IsKnownEvent reports whether e can be subscribed to.
func IsKnownEvent(e string) bool {
	for _, k := range KnownEvents {
		if k == e {
			return true
		}
	}
	return false
}

// Subscription is one outbound webhook.
type Subscription struct {
	ID       bson.ObjectID `bson:"_id,omitempty" json:"id"`
	TenantID string        `bson:"tenantID"      json:"-"`
	Name     string        `bson:"name"          json:"name"`
	URL      string        `bson:"url"           json:"url"`
	// SecretEnc is the signing secret, encrypted with ENCRYPTION_KEY: the
	// dispatcher needs the plain secret to compute HMACs.
	SecretEnc      string     `bson:"secretEnc"                json:"-"`
	Events         []string   `bson:"events"                   json:"events"`
	Enabled        bool       `bson:"enabled"                  json:"enabled"`
	CreatedAt      time.Time  `bson:"createdAt"                json:"createdAt"`
	LastDeliveryAt *time.Time `bson:"lastDeliveryAt,omitempty" json:"lastDeliveryAt,omitempty"`
	LastStatus     string     `bson:"lastStatus,omitempty"     json:"lastStatus,omitempty"`
	FailCount      int        `bson:"failCount"                json:"failCount"`
	// TestKey names the test that runs now; its result clears it.
	TestKey string `bson:"testKey,omitempty" json:"-"`
}

// Wants reports whether the subscription receives event type t.
func (s *Subscription) Wants(t string) bool {
	for _, e := range s.Events {
		if e == t {
			return true
		}
	}
	return false
}

// InboundHook is a secret URL that captures posts into the inbox.
type InboundHook struct {
	ID        bson.ObjectID `bson:"_id,omitempty"        json:"id"`
	TenantID  string        `bson:"tenantID"             json:"-"`
	Name      string        `bson:"name"                 json:"name"`
	TokenHash string        `bson:"tokenHash"            json:"-"`
	// SecretEnc is the signing secret, encrypted with ENCRYPTION_KEY: the
	// hub needs the plain secret to recompute the HMAC of each post. Hooks
	// created before signing existed have none and reject every post.
	SecretEnc  string     `bson:"secretEnc,omitempty"  json:"-"`
	CreatedAt  time.Time  `bson:"createdAt"            json:"createdAt"`
	LastUsedAt *time.Time `bson:"lastUsedAt,omitempty" json:"lastUsedAt,omitempty"`
}

// Envelope is the JSON body POSTed to subscribers.
type Envelope struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	OccurredAt string `json:"occurred_at"`
	Data       any    `json:"data"`
}
