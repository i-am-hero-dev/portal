package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/i-am-hero-dev/agents/agent"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

// SessionCalls returns the tool calls of a session and their answers, the
// oldest first: those after one position up to another, 0 = to its end. whole: the
// session is kept between them, or to the end of its agent, so nothing is missing.
func (s *SessionStore) SessionCalls(ctx context.Context, runID bson.ObjectID, after, upTo int64) (calls []model.SessionEvent, whole bool, err error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: sessionRunField, Value: runID}, {Key: fieldSessionConfirmed, Value: bson.D{{Key: "$gt", Value: after}}}}), sessionBatches(1).SetBatchSize(tailBatch))
	if err != nil {
		return nil, false, fmt.Errorf("find session calls: %w", err)
	}
	defer func() { err = errors.Join(err, cur.Close(ctx)) }()
	var covered []int64
	var last model.SessionEvent
	for cur.Next(ctx) {
		var b sessionBatch
		if err := cur.Decode(&b); err != nil {
			return nil, false, fmt.Errorf("decode session calls: %w", err)
		}
		covered = b.cover(covered)
		for i := range b.Events {
			e := &b.Events[i]
			if e.Seq <= after || upTo > 0 && e.Seq > upTo {
				continue
			}
			if e.Kind == string(agent.EventToolUse) || e.Kind == string(agent.EventToolResult) {
				calls = append(calls, *e)
			}
			if e.Seq > last.Seq {
				last = *e
			}
		}
		if upTo > 0 && b.Confirmed >= upTo {
			break
		}
	}
	if err := cur.Err(); err != nil {
		return nil, false, fmt.Errorf("read session calls: %w", err)
	}
	slices.SortFunc(calls, func(a, b model.SessionEvent) int { return int(a.Seq - b.Seq) })
	return calls, unbroken(covered, after, upTo) && (upTo > 0 || endsAgent(&last)), nil
}

// unbroken: these positions hold every one after a position up to another, 0 =
// up to the last of them.
func unbroken(positions []int64, after, upTo int64) bool {
	slices.Sort(positions)
	positions = slices.Compact(slices.DeleteFunc(positions, func(p int64) bool { return p <= after || upTo > 0 && p > upTo }))
	n := len(positions)
	return n > 0 && positions[0] == after+1 && positions[n-1] == after+int64(n) && (upTo == 0 || positions[n-1] == upTo)
}

// endsAgent: after a lost connection (detached) the agent may have gone on.
func endsAgent(e *model.SessionEvent) bool {
	var exited agent.Event
	return e.Kind == string(agent.EventExited) && !e.Truncated && json.Unmarshal([]byte(e.Payload), &exited) == nil && !exited.Detached
}

// recentCallBatches bounds one read of RecentCalls.
const recentCallBatches = 200

// RecentCalls returns the newest tool calls of a session, up to limit, and the
// answers that came after the oldest of them, the newest first.
func (s *SessionStore) RecentCalls(ctx context.Context, runID bson.ObjectID, limit int) (out []model.SessionEvent, err error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: sessionRunField, Value: runID},
		{Key: "events.kind", Value: bson.D{{Key: "$in", Value: bson.A{string(agent.EventToolUse), string(agent.EventToolResult)}}}},
	})
	cur, err := s.coll.Find(ctx, filter, sessionBatches(-1).SetBatchSize(tailBatch).SetLimit(recentCallBatches))
	if err != nil {
		return nil, fmt.Errorf("find recent session calls: %w", err)
	}
	defer func() { err = errors.Join(err, cur.Close(ctx)) }()
	calls := 0
	for calls < limit && cur.Next(ctx) {
		var b sessionBatch
		if err = cur.Decode(&b); err != nil {
			return nil, fmt.Errorf("decode recent session calls: %w", err)
		}
		for i := len(b.Events) - 1; i >= 0 && calls < limit; i-- {
			switch b.Events[i].Kind {
			case string(agent.EventToolUse):
				calls++
				out = append(out, b.Events[i])
			case string(agent.EventToolResult):
				out = append(out, b.Events[i])
			}
		}
	}
	return out, cur.Err()
}
