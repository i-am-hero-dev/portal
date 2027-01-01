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
	// ScopeReleasesWrite lets the token say what may go to production and what
	// is there. Only a person gives it, in the browser: every agent of a
	// computer shares one token, so without it none of them can let code out.
	ScopeReleasesWrite = "releases:write"
)

// RoleOrchestrator is the role of a run that hands out the work of one project.
// The MCP run gate has its own list of tools for it.
const RoleOrchestrator = "orchestrator"

// RoleReviewer is the role of a run that reviews an epic: it reads the epic and
// its subtasks and gives verdicts on the subtasks in ReviewKeys.
const RoleReviewer = "reviewer"

// IsValidScope reports whether a person may choose s for a key without a role.
func IsValidScope(s string) bool {
	return s == ScopeTasksRead || s == ScopeTasksWrite || s == ScopeReleasesWrite
}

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
	// Role is the KeyRole the scopes come from; empty on a key whose scopes were
	// chosen one by one, as on every key from before roles.
	Role string `bson:"role,omitempty"       json:"role,omitempty"`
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
	// RunRole is what the run is for: empty for a run that works on its task,
	// RoleOrchestrator for one that runs a project and has no task (ProjectKey is
	// that project), RoleReviewer for one that judges the subtasks in ReviewKeys.
	RunRole    string   `bson:"runRole,omitempty"    json:"-"`
	ProjectKey string   `bson:"projectKey,omitempty" json:"-"`
	ReviewKeys []string `bson:"reviewKeys,omitempty" json:"-"`
	// ReviewID is the review in progress that the verdict of a reviewer answers;
	// empty for the review of an epic.
	ReviewID string `bson:"reviewID,omitempty"  json:"-"`
	// ReviewSession is the session id its verdict is given under.
	ReviewSession string     `bson:"reviewSession,omitempty" json:"-"`
	Answers       bool       `bson:"answers,omitempty"   json:"-"` // a reviewer that answers a decision comment and gives no verdict
	Reads         bool       `bson:"reads,omitempty"     json:"-"` // a reviewer that reads the text of its task and gives no verdict
	ExpiresAt     *time.Time `bson:"expiresAt,omitempty" json:"expiresAt,omitempty"`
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

// InSharedTenant reports whether other people read what the key writes.
func (t *Token) InSharedTenant() bool { return t.Person() != t.TenantID }

// NameForTeam is what texts that other members read call the key. Its name is
// its maker's and often says which computer or client it is for; in a personal
// tenant there is nobody to hide it from.
func (t *Token) NameForTeam() string {
	if t.InSharedTenant() {
		return "a member's agent"
	}
	return t.Name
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

// IsOrchestrator reports whether the token belongs to a run that orchestrates
// a project.
func (t *Token) IsOrchestrator() bool { return t.IsRun() && t.RunRole == RoleOrchestrator }

// IsReviewer reports whether the token belongs to a run that reviews an epic.
func (t *Token) IsReviewer() bool { return t.IsRun() && t.RunRole == RoleReviewer }
