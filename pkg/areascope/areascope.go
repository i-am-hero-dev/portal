// Package areascope limits what a request can see to some areas of
// responsibility ("Acme", "Home"). An API token can be restricted to
// areas so a work agent never sees home tasks; the token middleware puts the
// scope into the request context and the project and task storages add it
// to every query. Requests without a scope (the signed-in owner, background
// jobs) are not limited.
//
// The filter lives in storage on purpose: every read and write path goes
// through it, so a new service method or MCP tool cannot forget the check.
// Out-of-scope projects and tasks look exactly like missing ones (404).
package areascope

import (
	"context"
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Scope is the set of areas a request may touch.
type Scope struct {
	// Areas are project area names, compared case-insensitively ("Work"
	// and "work" are one area; see Same).
	Areas []string
	// ProjectIDs are the projects in those areas, resolved once per request
	// by the token middleware; the task storage filters on them.
	ProjectIDs []bson.ObjectID
}

type ctxKey struct{}

// With returns ctx carrying scope s.
func With(ctx context.Context, s *Scope) context.Context {
	return context.WithValue(ctx, ctxKey{}, s)
}

// From returns the scope of the request, or nil when it is not limited.
func From(ctx context.Context) *Scope {
	s, _ := ctx.Value(ctxKey{}).(*Scope)
	return s
}

// AllowsArea reports whether area is inside the scope (always true when ctx
// has no scope). A project without an area is outside every scope.
func AllowsArea(ctx context.Context, area string) bool {
	s := From(ctx)
	return s == nil || Contains(s.Areas, area)
}

// Same reports whether two area names are the same area. Areas are free
// text typed by people and agents ("Softhobby" vs "SOFTHOBBY"), so the
// comparison ignores case and surrounding spaces.
func Same(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// Contains reports whether areas has a name that is the same area as area.
func Contains(areas []string, area string) bool {
	for _, a := range areas {
		if Same(a, area) {
			return true
		}
	}
	return false
}

// Canonical returns the spelling to store for area: the first name in known
// that is the same area, otherwise the trimmed input. Every write path goes
// through it so one area never ends up with two spellings.
func Canonical(area string, known []string) string {
	area = strings.TrimSpace(area)
	for _, k := range known {
		if Same(k, area) {
			return k
		}
	}
	return area
}

// areaMatchers turns area names into case-insensitive exact-match regexes
// for a Mongo "$in" (QuoteMeta: an area name is user text, not a pattern).
// An empty list stays an empty array, which matches nothing.
func areaMatchers(areas []string) bson.A {
	out := make(bson.A, 0, len(areas))
	for _, a := range areas {
		out = append(out, bson.Regex{Pattern: "^" + regexp.QuoteMeta(strings.TrimSpace(a)) + "$", Options: "i"})
	}
	return out
}

// ProjectFilter appends the area condition to a projects-collection filter.
func ProjectFilter(ctx context.Context, filter bson.D) bson.D {
	s := From(ctx)
	if s == nil {
		return filter
	}
	return and(filter, bson.D{{Key: "area", Value: bson.D{{Key: "$in", Value: areaMatchers(s.Areas)}}}})
}

// TaskFilter appends the project condition to a tasks-collection filter.
func TaskFilter(ctx context.Context, filter bson.D) bson.D {
	s := From(ctx)
	if s == nil {
		return filter
	}
	ids := s.ProjectIDs
	if ids == nil {
		ids = []bson.ObjectID{}
	}
	return and(filter, bson.D{{Key: "projectID", Value: bson.D{{Key: "$in", Value: ids}}}})
}

// and adds cond under "$and" instead of as a plain key: the caller's filter
// may already have "projectID" (FindByProjectID) or "area", and a bson.D
// with the same key twice is ambiguous. Filters in these storages do not
// use "$and" themselves (checked with grep when this was written).
func and(filter, cond bson.D) bson.D {
	out := make(bson.D, 0, len(filter)+1)
	out = append(out, filter...)
	return append(out, bson.E{Key: "$and", Value: bson.A{cond}})
}

type focusKey struct{}

// WithFocus marks the request as focused on one area: the GTD views (Today,
// Next, Forecast, Review, Projects) show only that area. Unlike a Scope it
// does not hide anything from direct links — it is a view filter the owner
// chose, not an access limit.
func WithFocus(ctx context.Context, area string) context.Context {
	if area == "" {
		return ctx
	}
	return context.WithValue(ctx, focusKey{}, area)
}

// Focus returns the focused area, "" when every area is shown.
func Focus(ctx context.Context) string {
	a, _ := ctx.Value(focusKey{}).(string)
	return a
}

type outsideKey struct{}

// NoteOutsideFocus marks a project page whose project lies outside the
// owner's focus. The page still shows the project's tasks (opening a
// project is an explicit choice, not a GTD view), and the focus bar says
// so instead of the project looking empty. Does nothing without a focus or
// when the project is inside it. Token scopes are not touched: those are
// access limits and stay strict.
func NoteOutsideFocus(ctx context.Context, projectKey, projectArea string) context.Context {
	if f := Focus(ctx); f != "" && !Same(f, projectArea) {
		return context.WithValue(ctx, outsideKey{}, projectKey)
	}
	return ctx
}

// OutsideFocus returns the key of the project page being shown outside the
// focus ("" when the page is not such a project).
func OutsideFocus(ctx context.Context) string {
	k, _ := ctx.Value(outsideKey{}).(string)
	return k
}

// CheckVia runs lookup only for area-limited requests. Records without a
// projectID (comments, reminders, plans) are checked by loading their task
// through the scoped task storage; lookup does that and returns its error
// (not found for a task outside the scope). Unlimited requests skip the
// extra query.
func CheckVia(ctx context.Context, lookup func() error) error {
	if From(ctx) == nil {
		return nil
	}
	return lookup()
}
