package service

import (
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// heldClaimThisCycle reports whether who, an agent, is an agent that held
// the task's claim in the current work cycle. The scenarios are
// what the agent's work is checked against, so an agent that worked on the
// task must not rewrite them. Looking only at the live claim was bypassed by
// release_task, then edit, then claim again, and by a second token of the
// same agent. So every claim of the cycle is read, see claimedThisCycle. Who is
// the same agent: see sameAgent. Owners and sessions that never held the claim, such
// as the author's, are not affected.
func heldClaimThisCycle(t *model.Task, who actor.Actor) bool {
	if who.Type != actor.TypeAgent {
		return false
	}
	author := t.CreatedBy != nil && t.CreatedBy.Type == string(actor.TypeAgent) && sameSession(t.CreatedBy.ID, who.ID)
	return claimedThisCycle(t, func(typ, id, name string) bool {
		if author { // it is known by its session, so only its own claim counts
			return sameSession(id, who.ID)
		}
		return sameAgent(typ, id, name, who)
	})
}

// claimedThisCycle reports whether somebody for whom is holds had the claim since
// the task last went (back) to todo. ClaimStarts has every claim, written together
// with it, and says when each ended. The log keeps only the newest events and may miss
// one. It is read for claims from before ClaimStarts existed, which its times judge,
// and for the type and name that the first records do not have.
func claimedThisCycle(t *model.Task, is func(typ, id, name string) bool) bool {
	reset, start := cycleStart(t)
	cur := t.Claim
	if cur != nil && cur.ExpiresAt.After(start) && is(cur.ActorType, cur.ActorID, cur.ActorName) {
		return true
	}
	for i := range t.ClaimStarts {
		c := &t.ClaimStarts[i]
		if is(c.ByType, c.ByID, c.ByName) && !endedBefore(t, i, reset, start) {
			return true
		}
	}
	for i := range t.ClaimLog {
		e := &t.ClaimLog[i]
		if e.Action != model.ClaimActionClaimed || !is(e.ByType, e.ByID, e.ByName) {
			continue
		}
		over := e.At.Before(start)
		if n := recordOf(t, e); n >= 0 {
			over = endedBefore(t, n, reset, start)
		}
		if !over {
			return true
		}
	}
	return false
}

// recordOf is the place in ClaimStarts of the claim that e logs, -1 without one.
// Both are written with the same time and actor.
func recordOf(t *model.Task, e *model.ClaimEvent) int {
	return slices.IndexFunc(t.ClaimStarts, func(c model.ClaimStart) bool { return c.ByID == e.ByID && c.At.Equal(e.At) })
}

// endedBefore: claim i of ClaimStarts is known to have ended before the cycle that
// StatusHistory[reset] began at start. A claim goes on when a person moves the task
// to todo under it, so its own end decides, not a release in the log: that may be of
// another claim. The end is a place in StatusHistory, so no clock is compared.
func endedBefore(t *model.Task, i, reset int, start time.Time) bool {
	c := &t.ClaimStarts[i]
	switch {
	case c.EndedAfter != nil:
		return *c.EndedAfter <= reset
	case !c.At.Before(start):
		return false
	case t.Claim != nil && t.Claim.ClaimedAt.Equal(c.At):
		return true // still on the task: claimedThisCycle judged it by its lease
	}
	// It ran out, or it is from before the end was stored. The next claim could only
	// be taken after it, so one from before the cycle shows that it was over. Without
	// one it counts: that refuses more, not less.
	return i+1 < len(t.ClaimStarts) && t.ClaimStarts[i+1].At.Before(start)
}

// sameAgent: the same session when both name one ("<token>#<session>"), because
// the sessions of a machine share a token and its name. When one of them names
// none, they cannot be told apart: then the same token or the same token name (a
// reconnect mints a new id) is the same agent.
func sameAgent(typ, id, name string, who actor.Actor) bool {
	if typ != "" && typ != string(actor.TypeAgent) {
		return false
	}
	if strings.Contains(id, "#") && strings.Contains(who.ID, "#") {
		return sameSession(id, who.ID)
	}
	return actor.Actor{ID: id}.KeyID() == who.KeyID() || (name != "" && name == who.Name)
}

// sameSession: both ids name the same session, under whatever token, with or
// without the start mark of its process (see actor.HolderIDs).
func sameSession(a, b string) bool {
	_, sa, na := strings.Cut(a, "#")
	_, sb, nb := strings.Cut(b, "#")
	return na && nb && (actor.Holds("t#"+sa, "t#"+sb) || actor.Holds("t#"+sb, "t#"+sa))
}

// cycleStart is the entry of StatusHistory that began the current work cycle, and
// its time: the last time a person (or the system) moved the task to todo. -1 and
// zero (all claims) when nobody did. A move to todo by an agent does not start a cycle: an agent could
// otherwise release the task, move it to todo itself, rewrite the scenarios
// and claim it again. Entries written before ActorType
// existed count, as before.
func cycleStart(t *model.Task) (int, time.Time) {
	reset, start := -1, time.Time{}
	for i := range t.StatusHistory {
		c := &t.StatusHistory[i]
		if c.ActorType == string(actor.TypeAgent) {
			continue
		}
		// A snooze appends a self-transition (todo to todo) only to reset the
		// stale timer; it is not a person moving the task, and an agent could
		// call snooze to restart the cycle.
		if c.From == c.To || c.Reason == "snoozed" {
			continue
		}
		if c.To == model.StatusTodo {
			reset, start = i, c.ChangedAt
		}
	}
	return reset, start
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
// hooked session, the token alone otherwise; see actor.MayHold), not just the same token. A
// scenario that session adds waits for the owner before it counts in the
// score (the owner decided so): it could pad the score with checks it
// then passes. Another session of the same token, such as the author working
// in a second terminal, adds scenarios that count as usual. This only sets the
// mark; heldClaimThisCycle decides who may change and remove.
func sameSessionHeldClaim(t *model.Task, who actor.Actor) bool {
	if who.Type != actor.TypeAgent || who.ID == "" {
		return false
	}
	return claimedThisCycle(t, func(_, id, _ string) bool { return actor.MayHold(who.ID, id) })
}

// decidedStays refuses a change of a decided scenario: it is what the owner answered.
func decidedStays(sc *model.Scenario) error {
	return errx.Forbidden(sc.ID + " is the owner's answer to " + sc.Question + ": send it back with its id, with the same text or none. When the owner decides otherwise, ask_owner records it with replaces " + sc.Question)
}
