package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// ApplySession upserts the session document and applies the update in one
// round trip. Optional fields are only $set when non-empty, so an event that
// lacks cwd or machine does not wipe what an earlier event recorded.
func (s *MongoStorage) ApplySession(ctx context.Context, u *model.SessionUpdate) error {
	set := bson.D{{Key: "lastEventAt", Value: u.At}}
	for _, f := range []struct{ key, val string }{
		{"machine", u.Machine},
		{"cwd", u.Cwd},
		{"gitRemote", u.GitRemote},
		{"gitBranch", u.GitBranch},
		{"lastTool", u.LastTool},
		{"name", u.Name},
		{"pluginVersion", u.PluginVersion},
	} {
		if f.val != "" {
			set = append(set, bson.E{Key: f.key, Value: f.val})
		}
	}
	var unset bson.D
	switch {
	case u.Bind != nil:
		set = append(set,
			bson.E{Key: fieldTaskID, Value: u.Bind.TaskID},
			bson.E{Key: fieldTaskKey, Value: u.Bind.TaskKey})
	case u.Unbind:
		unset = append(unset, bson.E{Key: fieldTaskID, Value: ""}, bson.E{Key: fieldTaskKey, Value: ""})
	}
	switch {
	case u.EndedAt != nil && u.Closed:
		set = append(set, bson.E{Key: "endedAt", Value: *u.EndedAt}, bson.E{Key: "closed", Value: true})
	case u.EndedAt != nil:
		set = append(set, bson.E{Key: "endedAt", Value: *u.EndedAt})
		unset = append(unset, bson.E{Key: "closed", Value: ""})
	case u.Reopen:
		unset = append(unset, bson.E{Key: "endedAt", Value: ""}, bson.E{Key: "closed", Value: ""})
	}

	update := bson.D{
		{Key: "$set", Value: set},
		{Key: "$setOnInsert", Value: bson.D{{Key: "createdAt", Value: u.At}}},
	}
	if len(unset) > 0 {
		update = append(update, bson.E{Key: "$unset", Value: unset})
	}
	// tenantID and sessionID come from the filter on upsert insert.
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: u.SessionID}})
	if _, err := s.sessions.UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true)); err != nil {
		return fmt.Errorf("apply agent session: %w", err)
	}
	return nil
}

// SessionsForTasks returns the sessions bound to any of taskIDs for the
// tenant in ctx. It uses the (tenantID, taskID) index and reads only.
func (s *MongoStorage) SessionsForTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Session, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldTaskID, Value: bson.D{{Key: "$in", Value: taskIDs}}}})
	cur, err := s.sessions.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("find sessions for tasks: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode sessions for tasks: %w", err)
	}
	return out, nil
}

// SetTitle stores the owner's name for a session; an empty title removes
// it, so Claude Code's name shows again. It returns
// agentevent.ErrSessionNotFound for a session the tenant does not have.
func (s *MongoStorage) SetTitle(ctx context.Context, sessionID, title string) error {
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "title", Value: title}}}}
	if title == "" {
		update = bson.D{{Key: "$unset", Value: bson.D{{Key: "title", Value: ""}}}}
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	res, err := s.sessions.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("set session title: %w", err)
	}
	if res.MatchedCount == 0 {
		return agentevent.ErrSessionNotFound
	}
	return nil
}
