package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ agentevent.RouteStorage = (*MongoStorage)(nil)

const (
	routesCollection = "agent_routes"
	fieldProjectID   = "projectID"
)

// adder is the person behind the request whose word opens a repo's issues to
// the other members. As with the GitHub tick in the run defaults, a key or a
// sign-in with an area limit does not speak for them.
func adder(ctx context.Context) string {
	if areascope.From(ctx) != nil {
		return ""
	}
	return actor.Person(ctx)
}

// InsertRoute stores a rule; a directory rule becomes the caller's own. The
// unique indexes turn a duplicate into ErrRouteExists: a repo is in one
// project of the tenant, a folder is once in a project.
func (s *MongoStorage) InsertRoute(ctx context.Context, r *model.Route) error {
	r.TenantID = tenant.MustGet(ctx)
	// In a personal tenant the owner stays empty, as in the rules stored before
	// shared tenants: the unique index then still sees the same folder twice.
	if owner := mg.OwnerOf(ctx); r.Kind == model.RouteCwdPrefix && owner != r.TenantID {
		r.OwnerID = owner
	}
	if !r.IsPending() {
		r.AddedBy = adder(ctx)
	}
	if _, err := s.routes.InsertOne(ctx, r); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return agentevent.ErrRouteExists
		}
		return fmt.Errorf("insert agent route: %w", err)
	}
	return nil
}

// repoOrOwn matches the repos of the tenant and the caller's own folders.
func repoOrOwn(ctx context.Context) bson.E {
	return bson.E{Key: "$or", Value: bson.A{
		bson.D{{Key: "kind", Value: bson.D{{Key: "$ne", Value: model.RouteCwdPrefix}}}},
		bson.D{mg.OwnerMatch(tenant.Get(ctx), mg.OwnerOf(ctx))},
	}}
}

// ListRoutes returns the repos of the tenant and the person's own folders,
// oldest first.
func (s *MongoStorage) ListRoutes(ctx context.Context) ([]model.Route, error) {
	// Auto-merge reads the routes from a Temporal activity: without a tenant
	// refuse with an error, neither panic nor list every tenant's routes.
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	cur, err := s.routes.Find(ctx, mg.WithTenant(ctx, bson.D{repoOrOwn(ctx)}),
		options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find agent routes: %w", err)
	}
	var out []model.Route
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent routes: %w", err)
	}
	return out, nil
}

// DeleteRoute removes one rule of the project. Events already linked stay.
func (s *MongoStorage) DeleteRoute(ctx context.Context, projectID, routeID bson.ObjectID) error {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "_id", Value: routeID}, {Key: fieldProjectID, Value: projectID}, repoOrOwn(ctx)})
	res, err := s.routes.DeleteOne(ctx, filter)
	if err != nil {
		return fmt.Errorf("delete agent route: %w", err)
	}
	if res.DeletedCount == 0 {
		return agentevent.ErrRouteNotFound
	}
	return nil
}

// DeleteProjectRoutes removes all rules of the project, whoever's folders they
// are.
func (s *MongoStorage) DeleteProjectRoutes(ctx context.Context, projectID bson.ObjectID) (int64, error) {
	res, err := s.routes.DeleteMany(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldProjectID, Value: projectID}}))
	if err != nil {
		return 0, fmt.Errorf("delete agent routes of a project: %w", err)
	}
	return res.DeletedCount, nil
}

// ConfirmRoute clears the pending status of one rule of the project; whoever
// confirms it counts as the one who added it. The
// filter names status=pending, so confirming twice (or a confirmed rule)
// is a not-found, never a silent success.
func (s *MongoStorage) ConfirmRoute(ctx context.Context, projectID, routeID bson.ObjectID) (*model.Route, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: routeID},
		{Key: fieldProjectID, Value: projectID},
		{Key: "status", Value: model.RouteStatusPending},
		repoOrOwn(ctx),
	})
	update := bson.D{{Key: "$unset", Value: bson.D{{Key: "status", Value: ""}}}}
	if by := adder(ctx); by != "" {
		update = append(update, bson.E{Key: "$set", Value: bson.D{{Key: "addedBy", Value: by}}})
	}
	var out model.Route
	err := s.routes.FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrRouteNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("confirm agent route: %w", err)
	}
	return &out, nil
}

// routingProjection is all the back-fill reads of an event: its directory
// and the git context the hook script adds. Never the tool output.
var routingProjection = bson.D{
	{Key: "cwd", Value: 1},
	{Key: fieldSessionID, Value: 1},
	{Key: "scoped", Value: 1},
	{Key: "scopeAreas", Value: 1},
	{Key: "payload._iamhero.git_remote", Value: 1},
	{Key: "payload._iamhero.git_branch", Value: 1},
	{Key: "payload._iamhero.start_dir", Value: 1},
	{Key: "payload._iamhero.repo_root", Value: 1},
}

// UnroutedEvents finds the person's events nobody linked yet: neither
// projectID nor taskID. Another member's folders are not known here, so their
// events are left alone.
func (s *MongoStorage) UnroutedEvents(ctx context.Context, since time.Time, limit int) ([]model.Event, error) {
	filter := mg.MustWithOwner(ctx, bson.D{
		{Key: fieldProjectID, Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: fieldTaskID, Value: bson.D{{Key: "$exists", Value: false}}},
		{Key: fieldReceivedAt, Value: bson.D{{Key: "$gte", Value: since}}},
	})
	opts := options.Find().SetSort(bson.D{{Key: fieldReceivedAt, Value: -1}}).
		SetLimit(int64(limit)).SetProjection(routingProjection)
	cur, err := s.events.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find unrouted agent events: %w", err)
	}
	var out []model.Event
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode unrouted agent events: %w", err)
	}
	return out, nil
}

// LinkEvents sets the project (and task) on the events. The filter repeats
// "no project yet", so a concurrent ingest or a second back-fill never
// moves an event that was linked in between.
func (s *MongoStorage) LinkEvents(ctx context.Context, ids []bson.ObjectID, l model.EventLink) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	set := bson.D{{Key: fieldProjectID, Value: l.ProjectID}, {Key: "projectKey", Value: l.ProjectKey}}
	update := bson.D{{Key: "$set", Value: set}}
	if l.TaskID != nil {
		set = append(set, bson.E{Key: fieldTaskID, Value: *l.TaskID}, bson.E{Key: "taskKey", Value: l.TaskKey})
		update = bson.D{
			{Key: "$set", Value: set},
			{Key: "$unset", Value: bson.D{{Key: fieldExpireAt, Value: ""}}},
		}
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: fieldProjectID, Value: bson.D{{Key: "$exists", Value: false}}},
	})
	res, err := s.events.UpdateMany(ctx, filter, update)
	if err != nil {
		return 0, fmt.Errorf("link agent events: %w", err)
	}
	return res.ModifiedCount, nil
}

// CountProjectEvents counts the events assigned to the project.
func (s *MongoStorage) CountProjectEvents(ctx context.Context, projectID bson.ObjectID) (int64, error) {
	n, err := s.events.CountDocuments(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldProjectID, Value: projectID}}))
	if err != nil {
		return 0, fmt.Errorf("count project agent events: %w", err)
	}
	return n, nil
}
