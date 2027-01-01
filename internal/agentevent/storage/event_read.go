package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// summaryProjection loads only what model.Summarize reads. The stored
// payload also holds tool_response (command output, file contents), which
// can be large and must never reach a page, so it is not fetched at all.
var summaryProjection = bson.D{
	{Key: fieldReceivedAt, Value: 1},
	{Key: "hookEvent", Value: 1},
	{Key: "toolName", Value: 1},
	{Key: "failed", Value: 1},
	{Key: "cwd", Value: 1},
	{Key: fieldSessionID, Value: 1},
	{Key: "payload.prompt", Value: 1},
	{Key: "payload.tool_input.command", Value: 1},
	{Key: "payload.tool_input.file_path", Value: 1},
	{Key: "payload.tool_input.notebook_path", Value: 1},
	{Key: "payload.tool_input.pattern", Value: 1},
	{Key: "payload.tool_input.task_key", Value: 1},
	{Key: "payload.tool_input.status", Value: 1},
}

// RecentEvents returns the newest events of a task, newest first, with the
// summary projection. hookEvent, when set, keeps only that event kind (used
// to find the last prompt). They hold prompts and commands, so only those of
// the person's own sessions are read. It uses the (tenantID, taskID, receivedAt) index.
func (s *MongoStorage) RecentEvents(ctx context.Context, taskID bson.ObjectID, hookEvent string, limit int) ([]model.Event, error) {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldTaskID, Value: taskID}})
	if hookEvent != "" {
		filter = append(filter, bson.E{Key: "hookEvent", Value: hookEvent})
	}
	opts := options.Find().SetSort(bson.D{{Key: fieldReceivedAt, Value: -1}}).SetLimit(int64(limit)).SetProjection(summaryProjection)
	cur, err := s.events.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find recent agent events: %w", err)
	}
	var out []model.Event
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode recent agent events: %w", err)
	}
	return out, nil
}

// SessionEvents returns the newest events of one of the person's sessions that
// are work (model.CountsAsWork), newest first, with the summary projection. It
// uses the (tenantID, sessionID, receivedAt) index.
func (s *MongoStorage) SessionEvents(ctx context.Context, sessionID string, limit int) ([]model.Event, error) {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "hookEvent", Value: bson.D{{Key: "$nin", Value: model.NotWork}}}})
	opts := options.Find().SetSort(bson.D{{Key: fieldReceivedAt, Value: -1}}).SetLimit(int64(limit)).SetProjection(summaryProjection)
	cur, err := s.events.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find events of a session: %w", err)
	}
	var out []model.Event
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode events of a session: %w", err)
	}
	return out, nil
}

// EventTimes returns the receive times of a task's events since `since`,
// newest first, at most limit of them, whoever's session sent them: that an
// agent works on a shared task is shared. Only receivedAt is loaded.
func (s *MongoStorage) EventTimes(ctx context.Context, taskID bson.ObjectID, since time.Time, limit int) ([]time.Time, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldTaskID, Value: taskID},
		{Key: fieldReceivedAt, Value: bson.D{{Key: "$gte", Value: since}}},
	})
	opts := options.Find().SetSort(bson.D{{Key: fieldReceivedAt, Value: -1}}).SetLimit(int64(limit)).
		SetProjection(bson.D{{Key: fieldReceivedAt, Value: 1}})
	cur, err := s.events.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find agent event times: %w", err)
	}
	var docs []struct {
		At time.Time `bson:"receivedAt"`
	}
	if err := cur.All(ctx, &docs); err != nil {
		return nil, fmt.Errorf("decode agent event times: %w", err)
	}
	out := make([]time.Time, len(docs))
	for i, d := range docs {
		out[i] = d.At
	}
	return out, nil
}
