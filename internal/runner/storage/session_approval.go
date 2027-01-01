package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const (
	fieldApprovalLog  = "approvalLog"
	fieldEventRequest = "events.request"
)

// Exchange uses the lease fence even on reads. An answer racing a refresh
// survives only while that exact request is still pending.
func (s *SessionStore) Exchange(ctx context.Context, r *model.Run, q *proto.ApprovalExchange) (proto.ApprovalReply, error) {
	filter := approvalFence(ctx, r)
	var doc struct {
		Slot model.ApprovalSlot `bson:"sessionApprovals"`
	}
	projection := bson.M{"sessionApprovals": 1}
	var result *mongo.SingleResult
	switch q.Op {
	case proto.ApprovalSync:
		const literal = "$literal"
		values := make(bson.A, 0, len(q.Pending))
		left := bson.A{} // what the judge left to a person, by the hashed id
		for i := range q.Pending {
			a := q.Pending[i]
			if a.Reason != "" {
				left = append(left, model.RequestHash(a.Request))
			}
			same := bson.M{"$and": bson.A{
				bson.M{"$eq": bson.A{"$sessionApprovals.epoch", r.LeaseEpoch}},
				bson.M{"$eq": bson.A{"$sessionApprovals.session", bson.M{literal: r.SessionID}}},
				bson.M{"$eq": bson.A{"$$old.handle", a.Handle}},
				bson.M{"$eq": bson.A{"$$old.request", bson.M{literal: a.Request}}},
				bson.M{"$eq": bson.A{"$$old.tool", bson.M{literal: a.Tool}}},
			}}
			// A decision already in the log is the decision, also when the
			// runner never got the reply that carried it.
			settled := bson.M{"$filter": bson.M{"input": "$" + fieldApprovalLog, "as": "rec", "cond": bson.M{"$eq": bson.A{"$$rec.handle", a.Handle}}}}
			decided := bson.M{"$let": bson.M{"vars": bson.M{"rec": bson.M{"$arrayElemAt": bson.A{settled, 0}}}, "in": bson.M{"$cond": bson.A{
				bson.M{"$gt": bson.A{"$$rec.decision", nil}},
				bson.M{"handle": a.Handle, "request": bson.M{literal: a.Request}, "tool": bson.M{literal: a.Tool}, "decision": "$$rec.decision", "via": "$$rec.via"},
				nil,
			}}}}
			matches := bson.M{"$filter": bson.M{"input": "$sessionApprovals.pending", "as": "old", "cond": same}}
			values = append(values, bson.M{"$ifNull": bson.A{decided, bson.M{"$arrayElemAt": bson.A{matches, 0}}, bson.M{literal: a}}})
		}
		// The newest handoffs go last, so the bound drops the oldest ones.
		older := bson.M{"$filter": bson.M{"input": bson.M{"$ifNull": bson.A{"$sessionApprovals.left", bson.A{}}},
			"cond": bson.M{"$not": bson.A{bson.M{"$in": bson.A{"$$this", left}}}}}}
		kept := bson.M{"$slice": bson.A{bson.M{"$concatArrays": bson.A{older, bson.M{"$setUnion": bson.A{left}}}}, -model.MaxApprovalLog}}
		set := bson.M{"sessionApprovals": bson.M{"epoch": r.LeaseEpoch, "session": bson.M{literal: r.SessionID}, "pending": values,
			"left": kept}}
		result = s.runs.FindOneAndUpdate(ctx, filter, mongo.Pipeline{{{Key: "$set", Value: set}}}, options.FindOneAndUpdate().SetReturnDocument(options.After).SetProjection(projection))
	default:
		result = s.runs.FindOne(ctx, filter, options.FindOne().SetProjection(projection))
	}
	var reply proto.ApprovalReply
	if err := result.Decode(&doc); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return reply, runner.ErrRunNotFound
		}
		return reply, fmt.Errorf("exchange approval: %w", err)
	}
	if doc.Slot.Epoch == r.LeaseEpoch && doc.Slot.Session == r.SessionID {
		reply.Pending = doc.Slot.Pending
	}
	return reply, nil
}

// approvalFence matches the run only while this lease may still act on it.
func approvalFence(ctx context.Context, r *model.Run) bson.D {
	return append(sessionFence(ctx, r),
		bson.E{Key: fieldKeeperIssue, Value: nil}, bson.E{Key: "sessionID", Value: r.SessionID}, bson.E{Key: fieldKeeperSession, Value: true},
		bson.E{Key: fieldTaskStop, Value: bson.M{"$ne": true}}, bson.E{Key: fieldCancelRequested, Value: bson.M{"$ne": true}},
		bson.E{Key: "$and", Value: bson.A{bson.M{"state": model.RunRunning}}})
}

func logApproval(rec *model.ApprovalRecord) bson.E {
	return bson.E{Key: "$push", Value: bson.M{fieldApprovalLog: bson.M{"$each": bson.A{rec}, "$slice": -model.MaxApprovalLog}}}
}

// notLogged keeps a request at one decision for good.
func notLogged(rec *model.ApprovalRecord) bson.E {
	return bson.E{Key: fieldApprovalLog + ".handle", Value: bson.M{"$ne": rec.Handle}}
}

// Answer settles one pending request and writes its audit line in the same
// update. False: the request is not open any more under this lease, or the log
// already holds a decision for it.
func (s *SessionStore) Answer(ctx context.Context, r *model.Run, rec *model.ApprovalRecord) (bool, error) {
	open := bson.M{"handle": rec.Handle, "decision": bson.M{opExists: false}}
	filter := append(approvalFence(ctx, r), notLogged(rec),
		bson.E{Key: "sessionApprovals.epoch", Value: r.LeaseEpoch}, bson.E{Key: "sessionApprovals.session", Value: r.SessionID},
		bson.E{Key: "sessionApprovals.pending", Value: bson.M{"$elemMatch": open}})
	update := bson.D{{Key: "$set", Value: bson.M{"sessionApprovals.pending.$.decision": rec.Decision, "sessionApprovals.pending.$.via": rec.Via}}, logApproval(rec)}
	return s.updateApproval(ctx, filter, update)
}

// Settle records a decision a project rule made on the runner. The request
// was never reported as pending, so only the audit line is written, once.
func (s *SessionStore) Settle(ctx context.Context, r *model.Run, rec *model.ApprovalRecord) (bool, error) {
	filter := append(approvalFence(ctx, r), notLogged(rec),
		bson.E{Key: "sessionApprovals.pending.handle", Value: bson.M{"$ne": rec.Handle}})
	return s.updateApproval(ctx, filter, bson.D{logApproval(rec)})
}

// Judged records what a judge decided. A hands-on run has no keeper and may
// already wait at the open dialog of its terminal.
func (s *SessionStore) Judged(ctx context.Context, r *model.Run, rec *model.ApprovalRecord) (bool, error) {
	if r.Mode != model.ModeHandsOn {
		return s.Settle(ctx, r, rec)
	}
	filter := append(sessionFence(ctx, r), notLogged(rec), bson.E{Key: "sessionID", Value: r.SessionID},
		bson.E{Key: fieldTaskStop, Value: bson.M{"$ne": true}}, bson.E{Key: fieldCancelRequested, Value: bson.M{"$ne": true}},
		bson.E{Key: "state", Value: bson.M{"$in": bson.A{model.RunRunning, model.RunWaiting}}})
	return s.updateApproval(ctx, filter, bson.D{logApproval(rec)})
}

func (s *SessionStore) updateApproval(ctx context.Context, filter, update bson.D) (bool, error) {
	res, err := s.runs.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, fmt.Errorf("settle approval: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// ApprovalEvents returns the stored, redacted request events by hashed
// request id: one, unless the agent used an id twice. The run never holds a tool's input.
func (s *SessionStore) ApprovalEvents(ctx context.Context, r *model.Run, requests []string) (map[string][]model.SessionEvent, error) {
	out := make(map[string][]model.SessionEvent, len(requests))
	if len(requests) == 0 {
		return out, nil
	}
	filter := bson.M{"tenantID": r.TenantID, sessionRunField: r.ID, fieldEventRequest: bson.M{"$in": requests}, "expiresAt": bson.M{"$gt": utc.Now()}}
	cur, err := s.coll.Find(ctx, filter, options.Find().SetProjection(bson.M{"events": 1}))
	if err != nil {
		return nil, fmt.Errorf("find approval events: %w", err)
	}
	var batches []sessionBatch
	if err = cur.All(ctx, &batches); err != nil {
		return nil, fmt.Errorf("decode approval events: %w", err)
	}
	for i := range batches {
		for _, e := range batches[i].Events {
			if e.Kind == string(agent.EventApproval) && slices.Contains(requests, e.Request) {
				out[e.Request] = append(out[e.Request], e)
			}
		}
	}
	return out, nil
}
