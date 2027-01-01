package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// projectSessionsCollection has one row per session and project: what the
// project page lists. It is written with every routed event, because summing
// the events on each page load takes longer the more a project is worked on.
const projectSessionsCollection = "agent_project_sessions"

// Fields of a project session row.
const (
	fieldBranch = "branch"
	fieldFirst  = "first"
	fieldLast   = "last"
	fieldEvents = "events"
	fieldOwner  = "ownerID"
)

// ProjectSessions returns the person's sessions with routed events in the
// project, the newest first. Routing sets a project only when the sending
// token may see its area, so scope is already applied.
func (s *MongoStorage) ProjectSessions(ctx context.Context, projectID bson.ObjectID, since time.Time, limit int) ([]model.ProjectSession, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldOwner, Value: mg.OwnerOf(ctx)},
		{Key: fieldProjectID, Value: projectID},
		{Key: fieldLast, Value: bson.D{{Key: "$gte", Value: since}}},
	})
	opts := options.Find().SetSort(bson.D{{Key: fieldLast, Value: -1}}).SetLimit(int64(limit))
	cur, err := s.projectSessions.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("project agent sessions: %w", err)
	}
	var out []model.ProjectSession
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode project agent sessions: %w", err)
	}
	return out, nil
}

// countForProjects keeps the rows of the event's session. A count that could
// not be written is made up for by a recount, and the end of a session recounts
// it in every project (the last event itself may have none), so what an outage
// or a restart left out does not stay out.
func (s *MongoStorage) countForProjects(ctx context.Context, e *model.Event) error {
	if e.HookEvent == model.HookSessionEnd {
		return s.RecountProjectSessions(ctx, mg.MustWithTenant(ctx, bson.D{
			{Key: fieldSessionID, Value: e.SessionID},
			{Key: fieldProjectID, Value: bson.D{{Key: opExists, Value: true}}},
		}))
	}
	if e.ProjectID == nil {
		return nil
	}
	err := s.countProjectEvent(ctx, e)
	if err == nil {
		return nil
	}
	// The event is stored: count it also when the sender has left.
	if again := s.RecountSessions(context.WithoutCancel(ctx), *e.ProjectID, []string{e.SessionID}); again != nil {
		return errors.Join(err, again)
	}
	return nil
}

// countProjectEvent adds one routed event to the row of its session.
func (s *MongoStorage) countProjectEvent(ctx context.Context, e *model.Event) error {
	tid, owner := tenant.MustGet(ctx), mg.OwnerOf(ctx)
	set := bson.D{
		{Key: "tenantID", Value: tid}, {Key: fieldOwner, Value: owner},
		{Key: fieldProjectID, Value: *e.ProjectID}, {Key: fieldSessionID, Value: e.SessionID},
	}
	if e.Machine != "" {
		set = append(set, bson.E{Key: fieldMachine, Value: e.Machine})
	}
	if b := e.GitBranch(); b != "" {
		set = append(set, bson.E{Key: fieldBranch, Value: b})
	}
	latest := bson.D{{Key: fieldLast, Value: e.ReceivedAt}}
	if e.TaskKey != "" {
		latest = append(latest, bson.E{Key: fieldTaskKey, Value: e.TaskKey})
	}
	// The field order of _id is the one RecountProjectSessions writes.
	id := bson.D{
		{Key: "tenantID", Value: tid}, {Key: fieldOwner, Value: owner},
		{Key: fieldProjectID, Value: *e.ProjectID}, {Key: fieldSessionID, Value: e.SessionID},
	}
	_, err := s.projectSessions.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{
		{Key: "$set", Value: set},
		{Key: "$min", Value: bson.D{{Key: fieldFirst, Value: e.ReceivedAt}}},
		{Key: "$max", Value: latest},
		{Key: "$inc", Value: bson.D{{Key: fieldEvents, Value: 1}}},
	}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("count project agent event: %w", err)
	}
	return nil
}

// RecountSessions counts the sessions of the project anew, after a new rule
// linked older events to it.
func (s *MongoStorage) RecountSessions(ctx context.Context, projectID bson.ObjectID, sessionIDs []string) error {
	return s.RecountProjectSessions(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: sessionIDs}}},
		{Key: fieldProjectID, Value: projectID},
	}))
}

// keepWider merges a recounted row into the stored one. The recounted number
// is exact, higher or lower, unless the stored row reaches further: back to
// events that have expired, or on to one that came during the recount.
func keepWider() bson.D {
	pick := func(op, field string) bson.D {
		return bson.D{{Key: op, Value: bson.A{"$" + field, "$$new." + field}}}
	}
	ofNewest := func(field string) bson.D {
		newer := bson.D{{Key: "$gt", Value: bson.A{"$" + fieldLast, "$$new." + fieldLast}}}
		return bson.D{{Key: "$cond", Value: bson.A{newer, "$" + field, "$$new." + field}}}
	}
	covers := bson.D{{Key: "$and", Value: bson.A{
		bson.D{{Key: "$lte", Value: bson.A{"$$new." + fieldFirst, "$" + fieldFirst}}},
		bson.D{{Key: "$gte", Value: bson.A{"$$new." + fieldLast, "$" + fieldLast}}},
	}}}
	events := bson.D{{Key: "$cond", Value: bson.A{covers, "$$new." + fieldEvents, pick("$max", fieldEvents)}}}
	return bson.D{{Key: "$set", Value: bson.D{
		{Key: fieldFirst, Value: pick("$min", fieldFirst)}, {Key: fieldLast, Value: pick("$max", fieldLast)},
		{Key: fieldEvents, Value: events}, {Key: fieldTaskKey, Value: pick("$max", fieldTaskKey)},
		{Key: fieldMachine, Value: ofNewest(fieldMachine)}, {Key: fieldBranch, Value: ofNewest(fieldBranch)},
	}}}
}

// RecountProjectSessions sums the matched events into their rows. match must
// take whole sessions, or the counts come out too low. A migration calls it
// for every tenant, so it adds no tenant filter itself.
func (s *MongoStorage) RecountProjectSessions(ctx context.Context, match bson.D) error {
	// No owner = stored before shared tenants: the person whose tenant it is.
	owner := bson.D{{Key: "$cond", Value: bson.A{
		bson.D{{Key: "$in", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$ownerID", ""}}}, bson.A{""}}}}, "$tenantID", "$ownerID",
	}}}
	last := func(field string) bson.D { return bson.D{{Key: "$last", Value: "$" + field}} }
	cur, err := s.events.Aggregate(ctx, []bson.D{
		{{Key: "$match", Value: match}},
		{{Key: "$project", Value: bson.D{
			{Key: "tenantID", Value: 1}, {Key: fieldOwner, Value: owner}, {Key: fieldProjectID, Value: 1}, {Key: fieldSessionID, Value: 1},
			{Key: fieldMachine, Value: 1}, {Key: fieldBranch, Value: "$payload._iamhero.git_branch"}, {Key: fieldReceivedAt, Value: 1}, {Key: fieldTaskKey, Value: 1},
		}}},
		{{Key: "$sort", Value: bson.D{{Key: fieldReceivedAt, Value: 1}}}},
		{{Key: "$group", Value: bson.D{
			{Key: "_id", Value: bson.D{
				{Key: "tenantID", Value: "$tenantID"}, {Key: fieldOwner, Value: "$" + fieldOwner},
				{Key: fieldProjectID, Value: "$" + fieldProjectID}, {Key: fieldSessionID, Value: "$" + fieldSessionID},
			}},
			{Key: fieldMachine, Value: last(fieldMachine)},
			{Key: fieldBranch, Value: last(fieldBranch)},
			{Key: fieldFirst, Value: bson.D{{Key: "$first", Value: "$" + fieldReceivedAt}}},
			{Key: fieldLast, Value: last(fieldReceivedAt)},
			{Key: fieldEvents, Value: bson.D{{Key: "$sum", Value: 1}}},
			{Key: fieldTaskKey, Value: bson.D{{Key: "$max", Value: "$" + fieldTaskKey}}},
		}}},
		{{Key: "$set", Value: bson.D{
			{Key: "tenantID", Value: "$_id.tenantID"}, {Key: fieldOwner, Value: "$_id." + fieldOwner},
			{Key: fieldProjectID, Value: "$_id." + fieldProjectID}, {Key: fieldSessionID, Value: "$_id." + fieldSessionID},
		}}},
		{{Key: "$merge", Value: bson.D{{Key: "into", Value: projectSessionsCollection}, {Key: "whenMatched", Value: bson.A{keepWider()}}}}},
	})
	if err != nil {
		return fmt.Errorf("recount project agent sessions: %w", err)
	}
	if err := cur.Close(ctx); err != nil {
		return fmt.Errorf("recount project agent sessions: %w", err)
	}
	return nil
}
