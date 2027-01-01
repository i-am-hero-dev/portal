// Package service — claim_service.go lets agents lease tasks so two of them
// never work on the same task at once.
package service

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Lease bounds: short enough that a crashed agent frees the task soon,
// long enough for real work; agents renew by claiming again (or hooks renew
// for them, see claim_renew.go).
const (
	DefaultClaimTTL = 30 * time.Minute
	maxClaimTTL     = 24 * time.Hour
)

// Claim leases the task to the context actor.
func (s *TaskService) Claim(ctx context.Context, taskID string, ttl time.Duration) (*model.Task, error) {
	return s.ClaimWaiting(ctx, taskID, ttl, "")
}

// ClaimWaiting implements task.Service.
func (s *TaskService) ClaimWaiting(ctx context.Context, taskID string, ttl time.Duration, waitsFor string) (*model.Task, error) {
	waitsFor = strings.Join(strings.Fields(waitsFor), " ")
	if utf8.RuneCountInString(waitsFor) > model.MaxClaimWait {
		return nil, errx.Validation("waits_for must be 200 characters or less")
	}
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	if ttl <= 0 {
		ttl = DefaultClaimTTL
		if waitsFor != "" { // no hook renews it while the session is quiet
			ttl = maxClaimTTL
		}
	}
	if ttl > maxClaimTTL {
		return nil, errx.Validation("claim ttl must be 24h or less")
	}
	// A someday task is an idea nobody committed to (HERO-147): moving it
	// to todo is the decision, claiming is not.
	cur, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if model.IsParked(cur.Status) {
		return nil, task.ErrSomedayClaim
	}
	tenantID := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tenantID)
	now := utc.Now()
	if cur.PRDReview.Awaiting(now) {
		return nil, task.ErrAwaitingReview
	}
	claim := &model.Claim{
		ActorID: who.ID, ActorType: string(who.Type), ActorName: who.Name,
		OwnerID: actor.OwnerOr(ctx, tenantID), TTLSeconds: int64(ttl / time.Second), ClaimedAt: now, ExpiresAt: now.Add(ttl),
	}
	if waitsFor != "" {
		claim.Waits = &model.ClaimWait{For: waitsFor, At: now}
	}
	if err = s.keepBeats(ctx, oid, claim, now); err != nil {
		return nil, err
	}
	ok, err := s.storage.SetClaim(ctx, oid, claim, now)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, s.whyClaimed(ctx, oid, who, now)
	}
	// One beat means a new claim (keepBeats carries beats over on renewal);
	// renewals are not logged.
	if len(claim.Beats) == 1 {
		s.logClaimEvent(ctx, oid, model.ClaimEvent{Action: model.ClaimActionClaimed}, who, now)
	}
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	s.publishEvent(ctx, "task.claimed", tenantID, t)
	logctx.L(ctx, s.log).Info("task claimed", zap.String("key", t.Key), zap.String("actor", who.ID), zap.Duration("ttl", ttl))
	return t, nil
}

// Release drops the claim. An agent may release a claim taken by its own
// token or by another token of the same person (the token changes after an
// MCP reconnect); a person (user actor) may release any claim on their tasks.
func (s *TaskService) Release(ctx context.Context, taskID string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	tenantID := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tenantID)
	before, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if err = s.storage.ClearClaim(ctx, oid, who.ID, actor.OwnerOr(ctx, tenantID), who.Type == actor.TypeUser); err != nil {
		if errors.Is(err, task.ErrClaimNotHeld) {
			return nil, claimNotHeldError(before, utc.Now())
		}
		return nil, err
	}
	s.afterRelease(ctx, oid, tenantID, before, who, utc.Now())
	return s.storage.FindByID(ctx, oid)
}

// afterRelease logs, publishes and announces a release that already happened.
func (s *TaskService) afterRelease(ctx context.Context, oid bson.ObjectID, tenantID string, before *model.Task, who actor.Actor, now time.Time) {
	if before.Claim != nil {
		ev := model.ClaimEvent{Action: model.ClaimActionReleased, Holder: before.Claim.HolderName(), HolderID: before.Claim.ActorID, Lapsed: !before.Claim.ActiveAt(now)}
		s.logClaimEvent(ctx, oid, ev, who, now)
	}
	if t, err := s.storage.FindByID(ctx, oid); err == nil {
		s.publishEvent(ctx, "task.released", tenantID, t)
	}
	if before.Claim != nil {
		notify(ctx, s.watcher, task.Change{TaskID: oid, Kind: task.ChangeRelease, Holder: before.Claim})
	}
}

// keepBeats carries the heartbeat history over when the same actor renews
// an active claim (and keeps its original ClaimedAt); a new claim starts
// with one beat. The write itself stays atomic in SetClaim: a concurrent
// renewal by the same actor can at worst drop one beat.
func (s *TaskService) keepBeats(ctx context.Context, oid bson.ObjectID, claim *model.Claim, now time.Time) error {
	claim.Beats = []time.Time{now}
	cur, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return err
	}
	old := cur.Claim
	if !old.ActiveAt(now) || !actor.Holds(claim.ActorID, old.ActorID) {
		return nil
	}
	claim.ClaimedAt = old.ClaimedAt
	if claim.Waits != nil && old.Waits != nil {
		claim.Waits.At = old.Waits.At // it waited before, whatever it was for
	}
	claim.Beats = append(append([]time.Time{}, old.Beats...), now)
	if n := len(claim.Beats); n > model.MaxClaimBeats {
		claim.Beats = claim.Beats[n-model.MaxClaimBeats:]
	}
	return nil
}
