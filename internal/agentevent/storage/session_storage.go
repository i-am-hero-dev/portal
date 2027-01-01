package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// ApplySession upserts the session document and applies the update in one
// round trip. Optional fields are only $set when non-empty, so an event that
// lacks cwd or machine does not wipe what an earlier event recorded.
func (s *MongoStorage) ApplySession(ctx context.Context, u *model.SessionUpdate) error {
	set := bson.D{{Key: "lastEventAt", Value: u.At}, {Key: "ownerID", Value: mg.OwnerOf(ctx)}}
	for _, f := range []struct{ key, val string }{
		{fieldMachine, u.Machine},
		{"cwd", u.Cwd},
		{"gitRemote", u.GitRemote},
		{"gitBranch", u.GitBranch},
		{"startDir", u.StartDir},
		{"repoRoot", u.RepoRoot},
		{"lastTool", u.LastTool},
		{"lastHook", u.LastHook},
		{"name", u.Name},
		{"pluginVersion", u.PluginVersion},
	} {
		if f.val != "" {
			set = append(set, bson.E{Key: f.key, Value: f.val})
		}
	}
	if u.Process != nil {
		set = append(set, bson.E{Key: "process", Value: u.Process})
	}
	if u.Begun {
		set = append(set, bson.E{Key: "begun", Value: true})
	}
	var unset bson.D
	if u.DeliveryProblem != "" {
		set = append(set, bson.E{Key: "deliveryProblem", Value: u.DeliveryProblem})
	} else {
		unset = append(unset, bson.E{Key: "deliveryProblem", Value: ""})
	}
	switch {
	case u.Bind != nil:
		set = append(set,
			bson.E{Key: fieldTaskID, Value: u.Bind.TaskID},
			bson.E{Key: fieldTaskKey, Value: u.Bind.TaskKey})
		if !u.Bind.ID.IsZero() {
			set = append(set, bson.E{Key: fieldBindID, Value: u.Bind.ID})
		}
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
		unset = append(unset, bson.E{Key: "endedAt", Value: ""}, bson.E{Key: "closed", Value: ""}, bson.E{Key: "restsSince", Value: ""})
	}

	update := bson.D{
		{Key: "$set", Value: set},
		{Key: "$setOnInsert", Value: bson.D{{Key: "createdAt", Value: u.At}}},
	}
	if u.EndedAt != nil {
		update = append(update, bson.E{Key: "$min", Value: bson.D{{Key: "restsSince", Value: *u.EndedAt}}}) // the first end stays
	}
	if len(unset) > 0 {
		update = append(update, bson.E{Key: "$unset", Value: unset})
	}
	// tenantID and sessionID come from the filter on upsert insert.
	if err := s.upsertSession(ctx, u.SessionID, update); err != nil {
		return fmt.Errorf("apply agent session: %w", err)
	}
	return s.recordCaller(ctx, u)
}

// upsertSession writes the caller's session. The id is unique in the tenant,
// so a duplicate key means either that a parallel first event of the same
// session won (the second try then finds the document) or that the id is
// another member's.
func (s *MongoStorage) upsertSession(ctx context.Context, sessionID string, update bson.D) error {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	for range 2 {
		_, err := s.sessions.UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true))
		if !mongo.IsDuplicateKeyError(err) {
			return err
		}
	}
	return agentevent.ErrSessionTaken
}

// refuseTaken returns ErrSessionTaken when the id is another member's session.
// An id no hook has reported yet is nobody's and passes.
func (s *MongoStorage) refuseTaken(ctx context.Context, sessionID string) error {
	var doc model.Session
	err := s.sessions.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}),
		options.FindOne().SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}})).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find the session's owner: %w", err)
	}
	if !doc.SeenBy(mg.OwnerOf(ctx)) {
		return agentevent.ErrSessionTaken
	}
	return nil
}

// SessionsForTasks returns the sessions bound to any of taskIDs for the
// tenant in ctx, those of every member: the caller shows the others' only as
// model.Session.ForOthers. It uses the (tenantID, taskID) index and reads only.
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
// agentevent.ErrSessionNotFound for a session the person does not have.
func (s *MongoStorage) SetTitle(ctx context.Context, sessionID, title string) error {
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "title", Value: title}}}}
	if title == "" {
		update = bson.D{{Key: "$unset", Value: bson.D{{Key: "title", Value: ""}}}}
	}
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	res, err := s.sessions.UpdateOne(ctx, filter, update)
	if err != nil {
		return fmt.Errorf("set session title: %w", err)
	}
	if res.MatchedCount == 0 {
		return agentevent.ErrSessionNotFound
	}
	return nil
}

// ReleaseBinding removes the task binding of a session that still holds
// exactly taskID: the owner released the task from the Sessions page, and the
// session must stop counting as its holder. The filter on taskID makes it
// safe against a session that has moved to another task meanwhile.
func (s *MongoStorage) ReleaseBinding(ctx context.Context, sessionID string, taskID bson.ObjectID) (bool, error) {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: fieldTaskID, Value: taskID}})
	update := bson.D{{Key: opUnset, Value: bson.D{{Key: fieldTaskID, Value: ""}, {Key: fieldTaskKey, Value: ""}}}}
	res, err := s.sessions.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, fmt.Errorf("release session binding: %w", err)
	}
	return res.ModifiedCount == 1, nil
}
