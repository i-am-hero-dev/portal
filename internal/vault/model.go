// Package vault is the hub side of vault files (HERO-117/119). A vault is a
// set of files owned by one person and served by exactly one machine running
// files-proxy. The hub keeps the list of vaults, hears each machine's
// heartbeat (the machine calls out; the hub never connects to it) and signs
// short links that only that vault's proxy accepts (pkg/vaultlink).
package vault

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OnlineWindow: a vault is online when its last heartbeat is this recent.
// files-proxy beats every minute, so three missed beats mean offline.
const OnlineWindow = 3 * time.Minute

// EnrollTTL is how long an enroll code works.
const EnrollTTL = 15 * time.Minute

// Vault is one person's set of files and the machine that serves it.
// TenantID is that person's personal tenant, never a shared one.
type Vault struct {
	ID       bson.ObjectID `bson:"_id"`
	TenantID string        `bson:"tenantID"`
	Name     string        `bson:"name"`
	// BaseURL is the public URL of the proxy, reported in its heartbeat.
	BaseURL string `bson:"baseURL,omitempty"`
	// EnrollHash / EnrollExpires: the pending one-time enroll code (hash only).
	EnrollHash    string     `bson:"enrollHash,omitempty"`
	EnrollExpires *time.Time `bson:"enrollExpires,omitempty"`
	// TokenHash is the hash of the source token the machine got on enroll.
	// It allows heartbeat and usage reports only.
	TokenHash string     `bson:"tokenHash,omitempty"`
	Disabled  bool       `bson:"disabled"`
	Beat      *Heartbeat `bson:"beat,omitempty"`
	CreatedAt time.Time  `bson:"createdAt"`
}

// Heartbeat is what the machine last reported about itself.
type Heartbeat struct {
	At        time.Time `bson:"at" json:"at"`
	Version   string    `bson:"version" json:"version"`
	StartedAt time.Time `bson:"startedAt" json:"started_at"`
	Healthy   bool      `bson:"healthy" json:"healthy"`
	Files     int       `bson:"files" json:"files"`
}

// Online reports whether the machine checked in within OnlineWindow.
func (v *Vault) Online(now time.Time) bool {
	return v.Beat != nil && now.Sub(v.Beat.At) < OnlineWindow
}

// Use is one link use reported by a proxy, written to the audit log.
type Use struct {
	JTI    string    `json:"jti"`
	Path   string    `json:"path"`
	Task   string    `json:"task"`
	User   string    `json:"user"`
	IP     string    `json:"ip"`
	UA     string    `json:"ua"`
	Status int       `json:"status"`
	At     time.Time `json:"at"`
}
