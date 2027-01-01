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

// The outbox shares the run document so the lease, cancellation and
// dispatch permission have one linearization point on standalone Mongo.
type sessionOutbox struct {
	Version int64 `bson:"version"`
	Closed  bool  `bson:"closed"`
	// Keeper is the one that took over in a retry; empty = the first one.
	Keeper string                 `bson:"keeper,omitempty"`
	Items  []proto.SessionCommand `bson:"items"`
	// Goal is the last goal version handed to the runner. Only the newest one
	// matters, so it takes no place among the messages.
	Goal *proto.SessionCommand `bson:"goal,omitempty"`
	// resumed: this very change confirms the retry that was being sent.
	resumed bool
	// full: this very change moved the time of a tick, see pending.
	full bool
}

func commandFence(ctx context.Context, r *model.Run) bson.D {
	return append(sessionFence(ctx, r),
		bson.E{Key: "sessionID", Value: r.SessionID},
		bson.E{Key: fieldKeeperSession, Value: true},
		bson.E{Key: fieldCancelRequested, Value: bson.M{"$ne": true}},
		bson.E{Key: "$and", Value: bson.A{bson.M{fieldState: model.RunRunning}}})
}

func (s *SessionStore) Commands(ctx context.Context, r *model.Run, q *proto.CommandRequest) (proto.CommandReply, error) {
	var empty proto.CommandReply
	if q.Op == proto.CommandIdle {
		ended, err := s.endTick(ctx, r, q)
		return proto.CommandReply{Grant: ended}, err
	}
	const field = fieldCommands
	projection := options.FindOne().SetProjection(bson.M{field: 1, fieldTaskStop: 1, "goal": 1, "hosted.goal": 1, "takeOverAfter": 1})
	for range 8 {
		var doc struct {
			Box   sessionOutbox `bson:"sessionCommands"`
			Facts goalFacts     `bson:",inline"` // named: the driver skips an unexported embedded one
		}
		fence := append(commandFence(ctx, r), recoveryFence(q)...)
		err := s.runs.FindOne(ctx, fence, projection).Decode(&doc)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return empty, runner.ErrRunNotFound
		}
		if err != nil {
			return empty, fmt.Errorf("read commands: %w", err)
		}
		box := &doc.Box
		if doc.Facts.Stopping && q.Op == proto.CommandCancel {
			return empty, errx.Conflict("task interrupt cannot be cancelled")
		}
		if doc.Facts.Stopping && q.Kind == proto.CommandRetry {
			return empty, errx.Conflict("The session is stopping.")
		}
		if doc.Facts.Stopping {
			doc.Facts.Goal = nil
		}
		reply, changed, handled := box.applyGoal(q, &doc.Facts, utc.Now())
		if !handled {
			reply, changed, err = box.apply(r, q, utc.Now())
		}
		if err != nil || !changed {
			return reply, err
		}
		filter := append(slices.Clone(fence), bson.E{Key: field + ".version", Value: storedEpoch(box.Version)})
		if reply.Grant && !reply.Command.Expires.IsZero() {
			filter = append(filter, bson.E{Key: "$expr", Value: bson.M{"$lt": bson.A{"$$NOW", reply.Command.Expires}}})
		}
		box.Version++
		set := bson.M{field: box}
		if c := reply.Command; reply.Grant && q.Op == proto.CommandStart {
			filter = append(filter, goalStartFence()...)
		} else if reply.Grant && c.Kind == proto.CommandGoalTurn {
			filter = append(filter, goalTurnFence(c.Goal.Version)...)
			set["goal.turnFor"], set["goal.turns"] = c.Goal.Version, box.goalTurns()
		}
		if q.Kind == proto.CommandGoal && q.State == proto.CommandFailed {
			set["goal.refused"] = box.Goal.Goal.Version
		}
		if job := r.Orchestrator; job != nil && job.Tick != nil && q.Op == proto.CommandReceipt && q.ID == job.Tick.ID.Hex() {
			set[fieldTakenAt] = takenAt(q.State, utc.Now())
			if q.State == proto.CommandUncertain || q.State == proto.CommandFailed {
				set[fieldLostAt] = utc.Now()
			}
		}
		if box.full {
			set[fieldFullAt] = utc.Now()
		}
		if doc.Facts.Stopping && len(box.Items) > 0 && box.Items[len(box.Items)-1].FinishedAt != nil {
			set[fieldCancelRequested] = true
		}
		update := bson.M{"$set": set}
		if box.resumed {
			// The session needs nobody any more, in the same write that
			// reopens it for messages. A late repeat of an earlier retry must
			// not do this: the session may have lost its agent again.
			update[opUnset] = bson.M{fieldKeeperIssue: "", "reason": ""}
			// Nobody waits for an answer to what the lost agent asked. If only
			// the connection was lost, the runner reports the requests again,
			// and what was decided about them stays in the log.
			set["sessionApprovals.pending"] = bson.A{}
			update["$inc"] = bson.M{"keeperRetries": 1, fieldMoves: 1}
		}
		res, err := s.runs.UpdateOne(ctx, filter, update)
		if err != nil {
			return empty, fmt.Errorf("commit command: %w", err)
		}
		if res.MatchedCount == 1 {
			reply.Full = box.full
			return reply, nil
		}
	}
	return empty, errx.Conflict("session commands changed")
}

func (b *sessionOutbox) apply(r *model.Run, q *proto.CommandRequest, now time.Time) (proto.CommandReply, bool, error) {
	var reply proto.CommandReply
	if q.Op == proto.CommandOpen {
		if len(b.Items) == 0 {
			b.Items = []proto.SessionCommand{{ID: r.ID.Hex(), Kind: "message", Text: r.FirstMessage(q.Rules), Keeper: q.Keeper, State: proto.CommandQueued}}
			return proto.CommandReply{Command: &b.Items[0]}, true, nil
		}
		if b.Items[0].Keeper != q.Keeper {
			return reply, false, errx.Conflict("keeper changed")
		}
		return proto.CommandReply{Command: &b.Items[0]}, false, nil
	}
	if q.Op == proto.CommandPending {
		c, changed := b.pending(q.Full && now.Sub(r.CreatedAt) < model.OrchestratorSession, now)
		return proto.CommandReply{Command: c}, changed, nil
	}
	if len(b.Items) == 0 {
		if q.Op == proto.CommandPeek || q.Op == proto.CommandNext || q.Op == proto.CommandClose {
			return reply, false, nil
		}
		if q.Op == proto.CommandEnqueue && q.Kind == proto.CommandSteer {
			return reply, false, runner.ErrSessionStarting
		}
		return reply, false, runner.ErrRunNotFound
	}
	changed := false
	for i := range b.Items {
		c := &b.Items[i]
		if c.State == proto.CommandQueued && !c.Expires.IsZero() && !now.Before(c.Expires) {
			finishCommand(c, now, proto.CommandExpired)
			changed = true
		}
		if q.Op == proto.CommandClose && c.FinishedAt == nil {
			state := proto.CommandUncertain
			if c.State == proto.CommandQueued {
				state = proto.CommandCancelled
			}
			finishCommand(c, now, state)
		}
		if q.Op == proto.CommandNext && c.State == proto.CommandDelivered {
			// The agent has it and may be long in a tool call: the next
			// message does not wait for that.
			if reply.Command == nil && c.Kind != proto.CommandRetry {
				reply.Command = c
			}
			continue
		}
		if q.Op == proto.CommandPeek && c.FinishedAt == nil {
			if c.State != proto.CommandQueued {
				reply.Command = c
			}
			return reply, changed, nil
		}
		if q.Op == proto.CommandNext && c.FinishedAt == nil {
			reply.Command = c
			if c.State == proto.CommandQueued {
				c.State = proto.CommandSending
				reply.Grant = true
				changed = true
			}
			return reply, changed, nil
		}
		if c.ID == q.ID {
			reply.Command = c
		}
	}
	switch q.Op {
	case proto.CommandClose:
		changed = changed || !b.Closed
		b.Closed = true
	case proto.CommandNext:
	case proto.CommandPeek:
		reply.Command = nil
	case proto.CommandResume:
		return b.resume(q, reply, changed, now)
	case proto.CommandEnqueue:
		result, added, err := b.enqueue(q, reply, now)
		return result, added || changed, err
	default:
		if reply.Command == nil {
			return reply, false, runner.ErrRunNotFound
		}
		updated, err := commandTransition(reply.Command, q, now)
		return reply, changed || updated, err
	}
	return reply, changed, nil
}

func (b *sessionOutbox) enqueue(q *proto.CommandRequest, reply proto.CommandReply, now time.Time) (proto.CommandReply, bool, error) {
	if c := reply.Command; c != nil {
		if c.Kind != q.Kind || c.Text != q.Text || c.Expires.UnixMilli() != q.Expires.UnixMilli() {
			return proto.CommandReply{}, false, errx.Conflict("command ID already used")
		}
		return reply, false, nil
	}
	if q.Kind == proto.CommandRetry {
		if err := b.admitRetry(now); err != nil {
			return proto.CommandReply{}, false, err
		}
	}
	// Keep IDs for the run lifetime and cap the embedded payload below
	// Mongo's document limit. Never discard a receipt to admit a retry.
	switch {
	case b.Closed && q.Kind != proto.CommandRetry:
		return proto.CommandReply{}, false, errx.Conflict("The session takes no more messages. Nothing was sent.")
	case len(b.Items) >= 128:
		return proto.CommandReply{}, false, errx.Conflict("This session has reached its limit of 128 messages. Nothing was sent.")
	case !q.Expires.After(now):
		return proto.CommandReply{}, false, errx.Conflict("command expired")
	}
	c := proto.SessionCommand{ID: q.ID, Kind: q.Kind, Text: q.Text, Keeper: b.keeper(), State: proto.CommandQueued, Expires: q.Expires, By: q.By, QueuedAt: &now}
	b.Items = append(b.Items, c)
	return proto.CommandReply{Command: &c}, true, nil
}
