// Package service — claim_log.go records claims and releases on the task
// (HERO-67): a claim never expires early on its own, so when one vanishes
// the holder must be able to see who released it.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

// logClaimEvent fills in the actor and time and appends ev. Best-effort:
// the claim itself already changed, so a failure is logged, not returned.
func (s *TaskService) logClaimEvent(ctx context.Context, oid bson.ObjectID, ev model.ClaimEvent, who actor.Actor, now time.Time) {
	ev.ByID, ev.ByType, ev.ByName, ev.At = who.ID, string(who.Type), who.Name, now
	if err := s.storage.AppendClaimEvent(ctx, oid, ev); err != nil {
		logctx.L(ctx, s.log).Warn("append claim event failed", zap.Error(err), zap.String("taskID", oid.Hex()))
	}
}

// claimNotHeldError explains a failed release: who holds the claim now, or
// who released it last, so an agent that lost its claim knows why.
func claimNotHeldError(t *model.Task, now time.Time) error {
	if t.Claim.ActiveAt(now) {
		return task.ErrClaimNotHeld.Wrap(fmt.Errorf("claimed by %s until %s UTC",
			agentFacingName(model.ClaimActorType(t.Claim.ActorType), t.Claim.ActorName, t.Claim.ActorID), t.Claim.ExpiresAt.UTC().Format("15:04")))
	}
	// A release removes the claim, so a claim still present has expired.
	if t.Claim != nil {
		return task.ErrClaimNotHeld.Wrap(errors.New("the claim expired at " + t.Claim.ExpiresAt.UTC().Format("2006-01-02 15:04") + " UTC"))
	}
	for i := len(t.ClaimLog) - 1; i >= 0; i-- {
		if e := t.ClaimLog[i]; e.Action == model.ClaimActionReleased {
			who := agentFacingName(model.ClaimActorType(e.ByType), e.ByName, e.ByID)
			return task.ErrClaimNotHeld.Wrap(fmt.Errorf("released by %s at %s UTC",
				who, e.At.UTC().Format("2006-01-02 15:04")))
		}
	}
	return task.ErrClaimNotHeld.Wrap(errors.New("the task is not claimed"))
}

// whyClaimed says who holds the task and until when. When it is the caller's
// own token, the holder may be the caller itself under another name, so it also
// says how to go on.
func (s *TaskService) whyClaimed(ctx context.Context, oid bson.ObjectID, who actor.Actor, now time.Time) error {
	t, err := s.storage.FindByID(ctx, oid)
	if err == nil && t.Repair != nil && t.Repair.Started != nil {
		return task.ErrTaskClaimed.Wrap(errors.New("a hosted run resolves the conflict of its pull request; the task is free when that run ends"))
	}
	if err == nil && !t.Claim.ActiveAt(now) && t.Assignment.Settles(now) && who.Type != actor.TypeUser {
		return task.ErrTextBeingSettled
	}
	if err != nil || !t.Claim.ActiveAt(now) {
		return task.ErrTaskClaimed // released meanwhile: the next try gets it
	}
	c := t.Claim
	why := fmt.Sprintf("%s holds it until %s UTC", agentFacingName(model.ClaimActorType(c.ActorType), c.ActorName, c.ActorID), hourMinute(c.ExpiresAt))
	switch token, _, named := strings.Cut(c.ActorID, "#"); {
	case token != who.KeyID():
	case actor.MayHold(who.ID, c.ActorID):
		why += "; if that is you, pass the session_id it was claimed with"
	case !named:
		why += "; it was claimed without a session_id that iamhero knew: if that was you, release_task first"
	}
	return task.ErrTaskClaimed.Wrap(errors.New(why))
}

// agentFacingName names an actor in an error an agent reads. The UI's "you"
// would read as the agent itself, so the owner is named; an unnamed agent
// gets its id, since "agent" alone says nothing about who held the claim.
func agentFacingName(t actor.Type, name, id string) string {
	switch {
	case name != "":
		return name
	case t == actor.TypeUser:
		return "the owner"
	case t == actor.TypeAgent && id != "":
		return "agent " + id
	}
	return actor.DisplayName(t, name, id)
}
