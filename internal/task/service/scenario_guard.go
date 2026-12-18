package service

import (
	"strings"
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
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

// sameAgent: the same token id (any of its sessions: "<token>#<session>"),
// or an agent with the same token name.
func sameAgent(typ, id, name string, who actor.Actor) bool {
	if typ != "" && typ != string(actor.TypeAgent) {
		return false
	}
	return actor.Actor{ID: id}.KeyID() == who.KeyID() || (name != "" && name == who.Name)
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
		// A snooze appends a self-transition (todo to todo) only to reset the
		// stale timer; it is not a person moving the task, and an agent could
		// call snooze to restart the cycle (HERO-328).
		if c.From == c.To || c.Reason == "snoozed" {
			continue
		}
		if c.To == model.StatusTodo && c.ChangedAt.After(start) {
			start = c.ChangedAt
		}
	}
	return start
}

// onlyAdds lets the agent that held the claim this cycle add scenarios but
// refuses any change to or removal of one that exists. Adding is
// harmless to the check: the existing scenarios stay exactly what the work
// is judged against, and a new one only asks for more. The refusal names
// every scenario the call would change or remove, so the agent knows to
// send the existing ones unchanged with their ids.
func onlyAdds(log []model.ScenarioChange) error {
	var changed, removed []string
	for i := range log {
		switch log[i].Action {
		case model.ScenarioEdited:
			changed = append(changed, log[i].ID)
		case model.ScenarioRemoved:
			removed = append(removed, log[i].ID)
		}
	}
	if len(changed) == 0 && len(removed) == 0 {
		return nil
	}
	var what []string
	if len(changed) > 0 {
		what = append(what, strings.Join(changed, ", ")+" would change")
	}
	if len(removed) > 0 {
		what = append(what, strings.Join(removed, ", ")+" would be removed")
	}
	return errx.Forbidden("you held this task's claim in this work cycle: you may add scenarios, but not change or remove them (" +
		strings.Join(what, "; ") + "). Send every existing scenario with its id and the same text, plus the new ones without an id; the owner or the author changes the others")
}

// sameSessionHeldClaim reports whether who is the very session that held the
// task's claim this cycle: the full actor id ("<token>#<session>" for a
// hooked session, the token alone otherwise), not just the same token. A
// scenario that session adds waits for the owner before it counts in the
// score (the owner decided so): it could pad the score with checks it
// then passes. Another session of the same token, such as the author working
// in a second terminal, adds scenarios that count as usual. Changing and
// removing stay refused per token (onlyAdds), so this only sets the mark.
func sameSessionHeldClaim(t *model.Task, who actor.Actor, now time.Time) bool {
	if who.Type != actor.TypeAgent || who.ID == "" {
		return false
	}
	if t.Claim.ActiveAt(now) && t.Claim.ActorID == who.ID {
		return true
	}
	start := cycleStart(t)
	for i := range t.ClaimLog {
		e := &t.ClaimLog[i]
		if e.Action == model.ClaimActionClaimed && !e.At.Before(start) && e.ByID == who.ID {
			return true
		}
	}
	return false
}
