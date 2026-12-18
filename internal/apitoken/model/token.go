// Package model holds the api token data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Scopes a token can carry.
const (
	ScopeTasksRead  = "tasks:read"
	ScopeTasksWrite = "tasks:write"
)

// IsValidScope reports whether s is a known scope.
func IsValidScope(s string) bool { return s == ScopeTasksRead || s == ScopeTasksWrite }

// Token is a stored personal API token. Hash is hex(SHA-256(plain token)).
type Token struct {
	ID       bson.ObjectID `bson:"_id,omitempty"        json:"id"`
	TenantID string        `bson:"tenantID"             json:"-"`
	// UserID is the person who made the key. A key is its maker's own: in a
	// shared tenant only the maker lists, counts and revokes it. Empty on keys
	// made before shared tenants, when the tenant was the person.
	UserID string `bson:"userID,omitempty"     json:"-"`
	Name   string `bson:"name"                 json:"name"`
	Hash   string `bson:"hash"                 json:"-"`
	// Prefix is the first characters of the plain token, shown in the UI so
	// the user can tell tokens apart without the secret.
	Prefix    string   `bson:"prefix"               json:"prefix"`
	Scopes    []string `bson:"scopes"               json:"scopes"`
	ActorType string   `bson:"actorType"            json:"actorType"`
	// Purpose is set by the hub for tokens it mints for its own use
	// ("assistant", "computer"); empty for tokens a person created (HERO-327).
	Purpose string `bson:"purpose,omitempty"    json:"-"`
	// Areas limits the token to projects in these areas (see
	// pkg/areascope); empty means every area. A limited token may still
	// add to the inbox but cannot read it.
	Areas []string `bson:"areas,omitempty"      json:"areas,omitempty"`
	// Run scope (HERO-165): set only on a token minted for one agent run.
	// Such a token may call /mcp only, and there only the run's own task
	// and its subtasks (see mcpserver run gate). ExpiresAt is also the TTL
	// index: MongoDB deletes the document a little after it passes, and
	// Authenticate refuses it at once.
	RunID     string `bson:"runID,omitempty"     json:"-"`
	TaskID    string `bson:"taskID,omitempty"    json:"-"`
	TaskKey   string `bson:"taskKey,omitempty"   json:"-"`
	ProjectID string `bson:"projectID,omitempty" json:"-"`
	// RunProjects is the task's run scope at mint time (HERO-286): other
	// projects the run may read, or also write in. A later change of the
	// task's scope does not widen a token already handed out.
	RunProjects []RunProject `bson:"runProjects,omitempty" json:"-"`
	ExpiresAt   *time.Time   `bson:"expiresAt,omitempty" json:"expiresAt,omitempty"`
	// OAuth tokens (HERO-266) carry a refresh token on the same record:
	// AccessExpiresAt ends the access value, RefreshHash (single use, rotated)
	// renews it, ExpiresAt (TTL) is the refresh token's end. Revoking the
	// record ends both, so a refresh can never bring a revoked token back.
	AccessExpiresAt *time.Time `bson:"accessExpiresAt,omitempty" json:"accessExpiresAt,omitempty"`
	RefreshHash     string     `bson:"refreshHash,omitempty"     json:"-"`
	OAuthClientID   string     `bson:"oauthClientID,omitempty"   json:"-"`
	CreatedAt       time.Time  `bson:"createdAt"            json:"createdAt"`
	LastUsedAt      *time.Time `bson:"lastUsedAt,omitempty" json:"lastUsedAt,omitempty"`
	// LastUsedIP is the client address of the last use (HERO-266), shown on
	// the tokens page so the owner can tell a stolen token from their own.
	LastUsedIP string     `bson:"lastUsedIP,omitempty" json:"lastUsedIP,omitempty"`
	RevokedAt  *time.Time `bson:"revokedAt,omitempty"  json:"revokedAt,omitempty"`
}

// OwnedBy reports whether the key is userID's: made by them, or made before
// shared tenants existed (no maker recorded; such a key's tenant is its
// person, so the tenant filter already limits it to them).
func (t *Token) OwnedBy(userID string) bool { return t.UserID == "" || t.UserID == userID }

// Person is the person behind the key: its maker, or for a key made before
// shared tenants the tenant, which was the person then.
func (t *Token) Person() string {
	if t.UserID != "" {
		return t.UserID
	}
	return t.TenantID
}

// RunProject is one extra project of a run token (HERO-286).
type RunProject struct {
	Key   string `bson:"key"`
	Write bool   `bson:"write"`
}

// KeyID is the short, stable label of a token shown in the activity next to
// the token's name and on the tokens page: the last 6 hex digits of its
// record id. The plain-token prefix cannot serve here, because OAuth tokens
// get a new access value (and prefix) on every refresh, while the record
// stays the same.
func (t *Token) KeyID() string {
	h := t.ID.Hex()
	return h[len(h)-6:]
}

// IsRun reports whether the token belongs to one agent run.
func (t *Token) IsRun() bool { return t.RunID != "" }

// HasScope reports whether the token carries scope s. Write implies read.
func (t *Token) HasScope(s string) bool {
	for _, have := range t.Scopes {
		if have == s || (s == ScopeTasksRead && have == ScopeTasksWrite) {
			return true
		}
	}
	return false
}
