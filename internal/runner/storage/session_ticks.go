package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const (
	fieldCommands = "sessionCommands"
	fieldTakenAt  = model.TickField + ".takenAt"
	fieldLostAt   = model.TickField + ".lostAt"
	fieldFullAt   = model.TickField + ".fullAt"
	fieldHigh     = "sessionHigh"
	// keptTicks is how many old messages of ticks stay in the outbox, which has
	// room for 128.
	keptTicks = 10
)

// ticking is what the changes of a tick read and write together. The version of
// the outbox guards both.
type ticking struct {
	Box  sessionOutbox         `bson:"sessionCommands"`
	Job  model.OrchestratorJob `bson:"orchestrator"`
	High int64                 `bson:"sessionHigh"`
}

// change stores what set returns for the run as it is, nil = nothing.
func (s *SessionStore) change(ctx context.Context, fence bson.D, none error, set func(d *ticking) bson.M) error {
	projection := options.FindOne().SetProjection(bson.M{fieldCommands: 1, "orchestrator.tick": 1, fieldHigh: 1})
	for range 8 {
		var d ticking
		err := s.runs.FindOne(ctx, fence, projection).Decode(&d)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return none
		}
		if err != nil {
			return fmt.Errorf("read the tick: %w", err)
		}
		fields := set(&d)
		if fields == nil {
			return nil
		}
		filter := append(slices.Clone(fence), bson.E{Key: fieldCommands + ".version", Value: storedEpoch(d.Box.Version)})
		d.Box.Version++
		fields[fieldCommands] = &d.Box
		res, err := s.runs.UpdateOne(ctx, filter, bson.M{"$set": fields})
		if err != nil {
			return fmt.Errorf("store the tick: %w", err)
		}
		if res.MatchedCount == 1 {
			return nil
		}
	}
	return errx.Conflict("session commands changed")
}

// waiting is a session that has nothing to do and may get a message.
func waiting(tenantID string, runID bson.ObjectID) bson.D {
	return bson.D{
		{Key: "_id", Value: runID}, {Key: "tenantID", Value: tenantID}, {Key: "live", Value: true}, {Key: fieldState, Value: model.RunRunning},
		{Key: fieldKeeperSession, Value: true}, {Key: fieldCancelRequested, Value: bson.M{"$ne": true}}, {Key: fieldCommands + ".closed", Value: bson.M{"$ne": true}},
		{Key: model.TickEndedAtField, Value: bson.M{"$ne": nil}}, {Key: model.FinishAtField, Value: nil},
	}
}

// NextTick implements service.TickStore.
func (s *SessionStore) NextTick(ctx context.Context, tenantID string, runID bson.ObjectID, tick *model.Tick, text string) error {
	return s.change(ctx, waiting(tenantID, runID), runner.ErrNotIdle, func(d *ticking) bson.M {
		next := *tick
		next.From = d.High
		d.Box.dropOldTicks()
		d.Box.add(proto.CommandTick, tick.ID.Hex(), text, tick.At)
		return bson.M{model.TickField: next, "updatedAt": tick.At}
	})
}

// FinishSession implements service.TickStore.
func (s *SessionStore) FinishSession(ctx context.Context, tenantID string, runID bson.ObjectID, why string, now time.Time) error {
	return s.change(ctx, waiting(tenantID, runID), runner.ErrNotIdle, func(d *ticking) bson.M {
		d.Box.add(proto.CommandFinish, "finish", "", now)
		return bson.M{model.FinishAtField: now, model.FinishWhyField: why, "updatedAt": now}
	})
}

// takenAt is when the agent had the message of a tick, after a receipt. One that
// may be lost counts as not taken: a new session gets the same events after TickWait.
func takenAt(receipt string, now time.Time) *time.Time {
	if receipt == proto.CommandDelivered || receipt == proto.CommandExecuted {
		return &now
	}
	return nil
}

// pending is the message that CommandNext would come to, nil when there is none: like
// there, one that the agent has does not hide what stands behind it. With
// full the time of a queued tick starts again: no place is free for it. Not in a
// session so old that a new one is to take over: its token would end before the turn.
func (b *sessionOutbox) pending(full bool, now time.Time) (next *proto.SessionCommand, changed bool) {
	var delivered *proto.SessionCommand
	for i := range b.Items {
		c := &b.Items[i]
		if c.State == proto.CommandQueued && !c.Expires.IsZero() && !now.Before(c.Expires) {
			finishCommand(c, now, proto.CommandExpired)
			changed = true
		}
		if c.FinishedAt != nil {
			continue
		}
		if c.State == proto.CommandDelivered {
			if delivered == nil && c.Kind != proto.CommandRetry {
				delivered = c
			}
			continue
		}
		if next == nil {
			next = c
		}
		if full && c.Kind == proto.CommandTick && c.State == proto.CommandQueued {
			c.Expires, b.full, changed = now.Add(model.TickWait), true, true
		}
	}
	if next == nil {
		next = delivered
	}
	return next, changed
}

// endTick notes that the turn of the tick is over. Only a turn into which the agent
// took the message of the tick was that one: while the message was on its way, or
// lost, a turn for a person may have ended.
func (s *SessionStore) endTick(ctx context.Context, r *model.Run, q *proto.CommandRequest) (ended bool, err error) {
	err = s.change(ctx, commandFence(ctx, r), runner.ErrRunNotFound, func(d *ticking) bson.M {
		ended = false
		t := d.Job.Tick
		if t == nil || t.EndedAt != nil || q.Seq <= t.From || !d.Box.read(t.ID.Hex(), q.Read) {
			return nil
		}
		ended = true
		now := utc.Now()
		return bson.M{model.TickEndedAtField: now, model.TickField + ".to": q.Seq, model.TickField + ".answer": q.Text, "updatedAt": now}
	})
	return ended && err == nil, err
}

// read: this message is one of those that the agent echoed.
func (b *sessionOutbox) read(id string, echoed []string) bool {
	return slices.ContainsFunc(b.Items, func(c proto.SessionCommand) bool { //nolint:gocritic // a short list
		return c.ID == id && slices.Contains(echoed, proto.TextID(c.Text))
	})
}

func (b *sessionOutbox) add(kind, id, text string, now time.Time) {
	b.Items = append(b.Items, proto.SessionCommand{ID: id, Kind: kind, Text: text, Keeper: b.keeper(), State: proto.CommandQueued, Expires: now.Add(model.TickWait), QueuedAt: &now})
}

// dropOldTicks makes room. iamhero made their ids, nobody asks for one again.
func (b *sessionOutbox) dropOldTicks() {
	old := -keptTicks
	for i := range b.Items {
		if b.Items[i].Kind == proto.CommandTick && b.Items[i].FinishedAt != nil {
			old++
		}
	}
	b.Items = slices.DeleteFunc(b.Items, func(c proto.SessionCommand) bool { //nolint:gocritic // a short list
		if old <= 0 || c.Kind != proto.CommandTick || c.FinishedAt == nil {
			return false
		}
		old--
		return true
	})
}
