// Package model — claim.go defines agent claims (leases) on tasks.
package model

import "time"

// Claim says "an agent is working on this task until ExpiresAt". It stops
// two agents from picking the same task: claiming a task held by another
// actor fails until the lease expires. Agents renew by claiming again.
type Claim struct {
	ActorID   string `bson:"actorID"   json:"actorID"`
	ActorType string `bson:"actorType" json:"actorType"`
	ActorName string `bson:"actorName" json:"actorName,omitempty"`
	// OwnerID is the person (tenant/user id) the claiming token belongs to.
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
}

// MaxClaimBeats bounds Beats: 2 hours of 5-minute renewals.
const MaxClaimBeats = 24

// ActiveAt reports whether the claim still holds at now.
func (c *Claim) ActiveAt(now time.Time) bool { return c != nil && now.Before(c.ExpiresAt) }

// Claim log actions.
const (
	ClaimActionClaimed  = "claimed"
	ClaimActionReleased = "released"
)

// MaxClaimLog bounds Task.ClaimLog.
const MaxClaimLog = 20

// ClaimEvent is one claim or release, kept so a holder whose claim vanished
// can see who released it (renewals are not logged; Beats covers them).
type ClaimEvent struct {
	Action string `bson:"action" json:"action"` // claimed or released
	ByID   string `bson:"byID" json:"byID"`
	ByType string `bson:"byType" json:"byType"`
	ByName string `bson:"byName,omitempty" json:"byName,omitempty"`
	// Holder names whose claim was released; empty for claims.
	Holder string    `bson:"holder,omitempty" json:"holder,omitempty"`
	At     time.Time `bson:"at" json:"at"`
}

// Who is the display name of the actor: name, else "you" for a person,
// else the ID.
func (e ClaimEvent) Who() string {
	switch {
	case e.ByName != "":
		return e.ByName
	case e.ByType == "user":
		return "you"
	}
	return e.ByID
}

// HolderName is the display name of a claim's holder.
func (c *Claim) HolderName() string {
	if c.ActorName != "" {
		return c.ActorName
	}
	if c.ActorType == "user" {
		return "you"
	}
	return c.ActorID
}
