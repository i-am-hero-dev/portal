package model

import (
	"net/url"
	"path"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// Routing rule kinds.
const (
	// RouteGitRemote matches the origin remote of the session's repository.
	RouteGitRemote = "git_remote"
	// RouteCwdPrefix matches the session's working directory and everything below it.
	RouteCwdPrefix = "cwd_prefix"
)

// Repo confirmation states (HERO-271). A repo is cloned and mirrored on the
// owner's machines and its git hooks run there, so a repo proposed through
// an API token (an agent's add_repo) is only a suggestion until the owner
// confirms it. A stored route with no status is confirmed: every route
// that existed before HERO-271 is confirmed without a migration.
const (
	RouteStatusConfirmed = "confirmed"
	RouteStatusPending   = "pending"
)

// MaxRoutePattern bounds a rule pattern; it ends up in an index.
const MaxRoutePattern = 512

// MaxRouteLabel bounds a repo label.
const MaxRouteLabel = 40

// Route is one routing rule of the global hook mode: events of a session
// whose repository or directory matches Pattern belong to a project. It
// exists because one hook on a whole laptop sends every session, and only
// the rules know which repo is which project.
type Route struct {
	ID       bson.ObjectID `bson:"_id,omitempty"`
	TenantID string        `bson:"tenantID"`
	// OwnerID is set on a directory rule: a folder is on one person's machine,
	// so the rule is theirs. A repo belongs to the project and has none.
	OwnerID    string        `bson:"ownerID,omitempty"`
	ProjectID  bson.ObjectID `bson:"projectID"`
	ProjectKey string        `bson:"projectKey"`
	// Area is the project's area when the rule was added; an event from an
	// area-limited token is routed only when this area is in its scope.
	Area string `bson:"area,omitempty"`
	// Label names a repo of a multi-repo project ("backend", "infra");
	// optional, git remote rules only.
	Label string `bson:"label,omitempty"`
	Kind  string `bson:"kind"`
	// Pattern is stored normalised (see NewRoute) so matching is a plain
	// comparison.
	Pattern   string    `bson:"pattern"`
	CreatedAt time.Time `bson:"createdAt"`
	// Status is "pending" for a repo proposed by an API token and waiting
	// for the owner; empty or "confirmed" means in use (see the constants).
	Status string `bson:"status,omitempty"`
	// ProposedBy is the name of the token that proposed a pending repo;
	// ProposedAt is when. Kept after confirmation as the audit of who added it.
	ProposedBy string    `bson:"proposedBy,omitempty"`
	ProposedAt time.Time `bson:"proposedAt,omitempty"`
	// AddedBy is the signed-in person who added the rule or confirmed a
	// proposed one. Empty when nobody is on record, as for an API key or a
	// sign-in with an area limit.
	AddedBy string `bson:"addedBy,omitempty"`
}

// IsPending reports whether the route still waits for the owner. Every
// consumer that acts on a route (hook routing, GitHub delivery, runs,
// auto-merge, default repo choices) must skip pending ones.
func (r *Route) IsPending() bool { return r.Status == RouteStatusPending }

// StatusLabel is the status as shown: confirmed unless pending.
func (r *Route) StatusLabel() string {
	if r.IsPending() {
		return RouteStatusPending
	}
	return RouteStatusConfirmed
}

// EventLink is what routing writes onto an event. TaskID is nil when only
// the project is known.
type EventLink struct {
	ProjectID  bson.ObjectID
	ProjectKey string
	TaskID     *bson.ObjectID
	TaskKey    string
}

// NewRoute validates a rule and normalises its pattern.
func NewRoute(kind, pattern string) (*Route, error) {
	pattern = strings.TrimSpace(pattern)
	if len(pattern) > MaxRoutePattern {
		return nil, errx.Validation("pattern is too long")
	}
	switch kind {
	case RouteGitRemote:
		p := NormalizeRemote(pattern)
		if !strings.Contains(p, "/") {
			return nil, errx.Validation("git remote must look like github.com/owner/repo or git@github.com:owner/repo.git")
		}
		return &Route{Kind: kind, Pattern: p}, nil
	case RouteCwdPrefix:
		p := path.Clean(pattern)
		if !strings.HasPrefix(pattern, "/") || strings.Count(p, "/") < 2 {
			return nil, errx.Validation("directory must be an absolute path at least two levels deep, e.g. /Users/me/code")
		}
		return &Route{Kind: kind, Pattern: p}, nil
	}
	return nil, errx.Validation("rule kind must be git_remote or cwd_prefix")
}

// NormalizeRemote reduces a git remote URL to host/path in lower case, so
// ssh://git@github.com/a/b.git, git@github.com:a/b and https://github.com/a/b
// compare equal. An empty or unparsable remote stays as it is.
func NormalizeRemote(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			s = u.Hostname() + "/" + strings.TrimPrefix(u.Path, "/")
		}
	} else {
		// scp-like: [user@]host:owner/repo
		if i := strings.Index(s, "@"); i >= 0 {
			s = s[i+1:]
		}
		s = strings.Replace(s, ":", "/", 1)
	}
	s = strings.TrimSuffix(strings.TrimRight(s, "/"), ".git")
	return strings.ToLower(strings.TrimRight(s, "/"))
}

// CwdMatches reports whether cwd is prefix or lies below it, by whole folder
// names. Both are cleaned first: a session reports its folder as it is, and
// "/work/app/../other" is not inside /work/app.
func CwdMatches(prefix, cwd string) bool {
	prefix, cwd = path.Clean(prefix), path.Clean(cwd)
	return cwd == prefix || strings.HasPrefix(cwd, prefix+"/")
}

// MatchRoute picks the one rule an event is filed under (see MatchRoutes);
// of several projects with the same folder the oldest rule wins, because an
// event belongs to one project. nil means no rule fits.
func MatchRoute(routes []Route, p Place) *Route {
	found := MatchRoutes(routes, p)
	if len(found) == 0 {
		return nil
	}
	return &found[0]
}

// RouteLabel trims and checks a repo label ("" is allowed).
func RouteLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	if len([]rune(label)) > MaxRouteLabel {
		return "", errx.Validation("repo label is at most 40 characters")
	}
	return label, nil
}
