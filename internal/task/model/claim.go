// Package model — claim.go defines agent claims (leases) on tasks.
package model

import (
	"strings"
	"time"

	"iamhero.dev/pkg/actor"
)

// Claim says "an agent is working on this task until ExpiresAt". It stops
// two agents from picking the same task: claiming a task held by another
// actor fails until the lease expires. Agents renew by claiming again.
type Claim struct {
	ActorID   string `bson:"actorID"   json:"actorID"`
	ActorType string `bson:"actorType" json:"actorType"`
	ActorName string `bson:"actorName" json:"actorName,omitempty"`
	// OwnerID is the person (user id) the claiming token belongs to.
	// ActorID is the token, which changes after an MCP reconnect; OwnerID
	// stays, so the same person can release their own claim with a newer
	// token. Taking over or renewing still needs the same token: agents of
	// one person must keep skipping each other's work. Empty on claims written before this field existed.
	OwnerID string `bson:"ownerID,omitempty" json:"ownerID,omitempty"`
	// TTLSeconds is the lease length the claim was taken with; automatic
	// renewal from hook events extends by the same amount. 0 = unknown.
	TTLSeconds int64     `bson:"ttlSeconds,omitempty" json:"ttlSeconds,omitempty"`
	ClaimedAt  time.Time `bson:"claimedAt" json:"claimedAt"`
	ExpiresAt  time.Time `bson:"expiresAt" json:"expiresAt"`
	// Beats are the times the holder claimed or renewed (newest last),
	// capped at MaxClaimBeats. Renewing is the agent's heartbeat; the task
	// page draws them as a strip so a stalled agent is easy to spot.
	Beats []time.Time `bson:"beats,omitempty" json:"beats,omitempty"`
	// Waits: the holder does nothing on the task until this is there. Claiming again
	// without it says that the work goes on; the renewal from the hook keeps it.
	Waits *ClaimWait `bson:"waits,omitempty" json:"waits,omitempty"`
}

// ClaimGuard is a condition of a write that a claim decides: a claim does not raise Rev.
// At the time At no claim is live, or, with Held, that claim is.
type ClaimGuard struct {
	At   time.Time
	Held *Claim
}

// ClaimWait is what the holder of a claim waits for, such as a CI run.
type ClaimWait struct {
	For string    `bson:"for" json:"for"`
	At  time.Time `bson:"at"  json:"at"`
}

// MaxClaimWait bounds ClaimWait.For, in characters.
const MaxClaimWait = 200

// MaxClaimBeats bounds Beats: 2 hours of 5-minute renewals.
const MaxClaimBeats = 24

// HeldFor reports whether the holder works for person. A claim from before
// OwnerID existed is of the person whose tenant it is.
func (c *Claim) HeldFor(person, tenantID string) bool {
	if c.OwnerID == "" {
		return person == tenantID
	}
	return person == c.OwnerID
}

// ActiveAt reports whether the claim still holds at now.
func (c *Claim) ActiveAt(now time.Time) bool { return c != nil && now.Before(c.ExpiresAt) }

// NamelessHolder is the actor id of the claim when id is a token without a
// session and a session of that token holds the claim now, else "".
func (c *Claim) NamelessHolder(id string, now time.Time) string {
	if !c.ActiveAt(now) || c.ActorID == id || strings.Contains(id, "#") || !actor.MayHold(id, c.ActorID) {
		return ""
	}
	return c.ActorID
}

// Claim log actions.
const (
	ClaimActionClaimed  = "claimed"
	ClaimActionReleased = "released"
)

// ClaimStart is one claim taken on the task (a renewal is none): who and when.
// Type and name are missing on the ones from before they were stored.
type ClaimStart struct {
	ByID   string    `bson:"byID" json:"byID"`
	ByType string    `bson:"byType,omitempty" json:"byType,omitempty"`
	ByName string    `bson:"byName,omitempty" json:"byName,omitempty"`
	At     time.Time `bson:"at" json:"at"`
	// EndedAfter is how many entries StatusHistory had when this very claim was
	// cleared, counted by that update: the order of the writes, not of two clocks. Nil
	// while it goes on, for one that only ran out, and for one from before this was stored.
	EndedAfter *int `bson:"endedAfter,omitempty" json:"endedAfter,omitempty"`
}

// MaxClaimLog bounds Task.ClaimLog.
const MaxClaimLog = 100

// ShownClaimLog is how many of the newest events a page shows.
const ShownClaimLog = 20

// NewestClaims are the events to show, oldest first.
func (t *Task) NewestClaims() []ClaimEvent {
	return t.ClaimLog[max(0, len(t.ClaimLog)-ShownClaimLog):]
}

// ClaimEvent is one claim or release, kept so a holder whose claim vanished
// can see who released it (renewals are not logged; Beats covers them).
type ClaimEvent struct {
	Action string `bson:"action" json:"action"` // claimed or released
	ByID   string `bson:"byID" json:"byID"`
	ByType string `bson:"byType" json:"byType"`
	ByName string `bson:"byName,omitempty" json:"byName,omitempty"`
	// Holder names whose claim was released; empty for claims.
	Holder string `bson:"holder,omitempty" json:"holder,omitempty"`
	// HolderID is that holder's actor id, so a release by someone else is told
	// apart by identity, not by display name (two unnamed agents both read "agent").
	HolderID string `bson:"holderID,omitempty" json:"holderID,omitempty"`
	// Lapsed: the released claim had run out before.
	Lapsed bool      `bson:"lapsed,omitempty" json:"lapsed,omitempty"`
	At     time.Time `bson:"at" json:"at"`
}

// Who is the display name of the actor, from the shared actor.DisplayName.
func (e ClaimEvent) Who() string {
	return actor.DisplayName(ClaimActorType(e.ByType), e.ByName, e.ByID)
}

// ClaimActorType is the actor type of a claim or claim event. Claims are taken
// by agents and sessions; a record with no type is a legacy agent claim, not
// the owner, so it must not read "you" the way a typeless comment does.
func ClaimActorType(t string) actor.Type {
	if t == "" {
		return actor.TypeAgent
	}
	return actor.Type(t)
}

// HolderName is the display name of a claim's holder (actor.DisplayName).
func (c *Claim) HolderName() string {
	return actor.DisplayName(ClaimActorType(c.ActorType), c.ActorName, c.ActorID)
}

// ReleasedOwn reports whether a release was made by the holder itself. It
// compares actor ids when the event has the holder's id, and falls back to the
// display names for events written before HolderID existed.
func (e ClaimEvent) ReleasedOwn() bool {
	if e.HolderID != "" {
		return actor.MayHold(e.ByID, e.HolderID)
	}
	return e.Holder == e.Who()
}
