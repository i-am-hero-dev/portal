package service

import (
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// heldClaimThisCycle reports whether who, an agent, is an agent that held
// the task's claim in the current work cycle (HERO-263). The scenarios are
// what the agent's work is checked against, so an agent that worked on the
// task must not rewrite them. Looking only at the live claim was bypassed by
// release_task, then edit, then claim again, and by a second token of the
// same agent. So the whole cycle is read: the live claim and every "claimed"
// entry of the claim log since the task last went (back) to todo. An agent is
// the same agent by token id or by token name (a reconnect mints a new id).
// Owners and agents that never held the claim (the author) are not affected.
func heldClaimThisCycle(t *model.Task, who actor.Actor, now time.Time) bool {
	if who.Type != actor.TypeAgent {
		return false
	}
	if t.Claim.ActiveAt(now) && sameAgent(t.Claim.ActorType, t.Claim.ActorID, t.Claim.ActorName, who) {
		return true
	}
	start := cycleStart(t)
	for i := range t.ClaimLog {
		e := &t.ClaimLog[i]
		if e.Action == model.ClaimActionClaimed && !e.At.Before(start) && sameAgent(e.ByType, e.ByID, e.ByName, who) {
			return true
		}
	}
	return false
}

// sameAgent: the same token id, or an agent with the same token name.
func sameAgent(typ, id, name string, who actor.Actor) bool {
	if typ != "" && typ != string(actor.TypeAgent) {
		return false
	}
	return id == who.ID || (name != "" && name == who.Name)
}

// cycleStart is when the current work cycle began: the last time a person
// (or the system) moved the task to todo. Zero (the whole log) when nobody
// did. A move to todo by an agent does not start a cycle: an agent could
// otherwise release the task, move it to todo itself, rewrite the scenarios
// and claim it again (HERO-263 review). Entries written before ActorType
// existed count, as before.
func cycleStart(t *model.Task) time.Time {
	var start time.Time
	for i := range t.StatusHistory {
		c := &t.StatusHistory[i]
		if c.ActorType == string(actor.TypeAgent) {
			continue
		}
		if c.To == model.StatusTodo && c.ChangedAt.After(start) {
			start = c.ChangedAt
		}
	}
	return start
}
