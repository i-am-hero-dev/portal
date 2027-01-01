package agentevent

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// Routing errors.
var (
	ErrRouteExists   = errx.Conflict("this rule already exists")
	ErrRouteNotFound = errx.NotFound("rule not found")
)

// BackfillWindow is how far back a new rule looks for unlinked events: the
// retention of unlinked events, since older ones are already gone.
const BackfillWindow = model.RawRetention

// MaxBackfillEvents caps one back-fill so a huge backlog cannot stall a request.
const MaxBackfillEvents = 50000

// RouteStorage persists routing rules and links stored events to projects.
// Tenant-scoped by ctx.
type RouteStorage interface {
	// InsertRoute returns ErrRouteExists for a repo that is in any project
	// already, and for a folder that is in this project already.
	InsertRoute(ctx context.Context, r *model.Route) error
	ListRoutes(ctx context.Context) ([]model.Route, error)
	// DeleteRoute returns ErrRouteNotFound when the project has no such rule.
	DeleteRoute(ctx context.Context, projectID, routeID bson.ObjectID) error
	// DeleteProjectRoutes removes every rule of the project, pending ones and
	// other members' folders included, and returns how many.
	DeleteProjectRoutes(ctx context.Context, projectID bson.ObjectID) (int64, error)
	// ConfirmRoute turns a pending rule of the project into a confirmed one
	// and returns it; ErrRouteNotFound when there is no pending rule with
	// that id (already confirmed, rejected or not the project's).
	ConfirmRoute(ctx context.Context, projectID, routeID bson.ObjectID) (*model.Route, error)
	// UnroutedEvents returns events since `since` that are linked to neither
	// a project nor a task (newest first, at most limit), with only the
	// fields routing reads: id, cwd and the _iamhero git context.
	UnroutedEvents(ctx context.Context, since time.Time, limit int) ([]model.Event, error)
	// LinkEvents applies the link to the events and returns how many changed.
	// A link with a task also removes expireAt, so the event is kept.
	LinkEvents(ctx context.Context, ids []bson.ObjectID, l model.EventLink) (int64, error)
	// RecountSessions counts the project's rows of these sessions anew from
	// their events; call it after LinkEvents.
	RecountSessions(ctx context.Context, projectID bson.ObjectID, sessionIDs []string) error
	// CountProjectEvents counts the events assigned to the project.
	CountProjectEvents(ctx context.Context, projectID bson.ObjectID) (int64, error)
}

// ProjectResolver loads a project without its texts: only the id, key, name,
// area, settings and deletedAt can be relied on. As in the project service, tenant and
// token-area scope apply.
type ProjectResolver interface {
	GetByID(ctx context.Context, id string) (*projectmodel.Project, error)
}

// RouteList is the rules of one project plus how many events they caught.
type RouteList struct {
	Routes []model.Route
	Events int64
}

// Routes manages the routing rules of the global hook mode.
type Routes interface {
	// AddRoute validates and stores a rule, then back-fills the last 30
	// days. It returns the rule and how many events were linked.
	AddRoute(ctx context.Context, projectID, kind, pattern string) (*model.Route, int, error)
	ListRoutes(ctx context.Context, projectID string) (*RouteList, error)
	DeleteRoute(ctx context.Context, projectID, routeID string) error
	// AddRepo adds a git remote rule with a label ("backend"); RemoveRepo
	// removes it by remote. A project lists any number of repos (HERO-90).
	AddRepo(ctx context.Context, projectID, remote, label string) (*model.Route, int, error)
	RemoveRepo(ctx context.Context, projectID, remote string) error
	// ProposeRepo adds a repo as pending (an API token's add_repo, HERO-271):
	// no back-fill, no routing, no runs until ConfirmRepo. proposedBy is the
	// token's name.
	ProposeRepo(ctx context.Context, projectID, remote, label, proposedBy string) (*model.Route, error)
	// ConfirmRepo confirms a pending repo and back-fills its last 30 days;
	// RejectRepo deletes a pending repo. Both return ErrRouteNotFound when
	// the rule is not pending.
	ConfirmRepo(ctx context.Context, projectID, routeID string) (*model.Route, int, error)
	RejectRepo(ctx context.Context, projectID, routeID string) error
	// AddDirectory adds a confirmed directory rule (the owner's session);
	// ProposeDirectory adds one as pending (an API token's add_directory),
	// confirmed or rejected like a pending repo; RemoveDirectory removes a
	// directory rule by its path, pending or confirmed.
	AddDirectory(ctx context.Context, projectID, dir string) (*model.Route, int, error)
	ProposeDirectory(ctx context.Context, projectID, dir, proposedBy string) (*model.Route, error)
	RemoveDirectory(ctx context.Context, projectID, dir string) error
}
