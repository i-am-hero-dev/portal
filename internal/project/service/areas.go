package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Areas returns the distinct area names of the user's projects, sorted.
// Areas are not stored on their own: an area exists while a project uses
// it, so renaming or emptying an area needs no separate bookkeeping.
func (s *ProjectService) Areas(ctx context.Context) ([]string, error) {
	projects, err := s.storage.FindByTenant(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects for areas: %w", err)
	}
	var out []string
	for _, p := range projects {
		// Case-insensitive: "Garage" and "GARAGE" are one area (the
		// first spelling met wins; the migration and the write path keep
		// the data to one spelling, this is the safety net).
		if p.Area != "" && !areascope.Contains(out, p.Area) {
			out = append(out, p.Area)
		}
	}
	slices.Sort(out)
	return out, nil
}

// CanonicalArea returns the spelling to store for area: the spelling an
// existing project (or the token's own scope) already uses when it matches
// case-insensitively, otherwise the trimmed input. A lookup failure falls
// back to the trimmed input — callers that must not guess use spellArea.
func (s *ProjectService) CanonicalArea(ctx context.Context, area string) string {
	c, err := s.spellArea(ctx, area, "")
	if err != nil {
		logctx.L(ctx, s.log).Debug("canonical area lookup failed, keeping the given spelling", zap.Error(err))
		return strings.TrimSpace(area)
	}
	return c
}

// spellArea reuses the existing spelling of area. An area-limited
// token's own areas come first so a project it creates stays inside its
// scope with the exact spelling the scope uses. skip names an area to leave
// out of the lookup (RenameArea: re-casing the area being renamed must not
// be undone by its old spelling).
func (s *ProjectService) spellArea(ctx context.Context, area, skip string) (string, error) {
	area = strings.TrimSpace(area)
	if area == "" {
		return "", nil
	}
	var known []string
	if sc := areascope.From(ctx); sc != nil {
		known = append(known, sc.Areas...)
	}
	projects, err := s.storage.FindByTenant(ctx)
	if err != nil {
		return "", fmt.Errorf("list projects for area spelling: %w", err)
	}
	for _, p := range projects {
		if p.Area != "" && (skip == "" || !areascope.Same(p.Area, skip)) {
			known = append(known, p.Area)
		}
	}
	return areascope.Canonical(area, known), nil
}

// ProjectIDsInAreas returns the ids of the projects in the given areas. The
// token middleware calls it once per request of an area-limited token and
// puts the ids into the scope the task storage filters on.
func (s *ProjectService) ProjectIDsInAreas(ctx context.Context, areas []string) ([]bson.ObjectID, error) {
	projects, err := s.storage.FindByTenant(areascope.With(ctx, &areascope.Scope{Areas: areas}))
	if err != nil {
		return nil, fmt.Errorf("list projects in areas: %w", err)
	}
	ids := make([]bson.ObjectID, 0, len(projects))
	for _, p := range projects {
		ids = append(ids, p.ID)
	}
	return ids, nil
}

// AreaCounts lists the areas in use with their project counts, sorted.
func (s *ProjectService) AreaCounts(ctx context.Context) ([]project.AreaCount, error) {
	projects, err := s.storage.FindByTenant(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects for areas: %w", err)
	}
	counts := map[string]int{}
	spelling := map[string]string{} // lowercase -> first spelling met
	for _, p := range projects {
		if p.Area == "" {
			continue
		}
		key := strings.ToLower(p.Area)
		if _, ok := spelling[key]; !ok {
			spelling[key] = p.Area
		}
		counts[spelling[key]]++
	}
	out := make([]project.AreaCount, 0, len(counts))
	for name, n := range counts {
		out = append(out, project.AreaCount{Name: name, Projects: n})
	}
	slices.SortFunc(out, func(a, b project.AreaCount) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// RenameArea moves every project of area from to area to (renaming, or
// merging two areas when to already exists). An area exists only through
// its projects, so this is the whole rename. Returns how many projects moved.
func (s *ProjectService) RenameArea(ctx context.Context, from, to string) (int, error) {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" || to == "" {
		return 0, errx.Validation("both the old and the new area name are required")
	}
	if utf8.RuneCountInString(to) > 60 {
		return 0, errx.Validation("area must be 60 characters or less")
	}
	if !areascope.AllowsArea(ctx, from) || !areascope.AllowsArea(ctx, to) {
		return 0, errx.Forbidden("this token may only use areas: " + strings.Join(areascope.From(ctx).Areas, ", "))
	}
	// Merging into an area that exists under another case reuses its
	// spelling; re-casing the area itself (work -> Work) keeps what was typed.
	if !areascope.Same(from, to) {
		c, err := s.spellArea(ctx, to, from)
		if err != nil {
			return 0, err
		}
		to = c
	}
	projects, err := s.storage.FindByTenant(ctx)
	if err != nil {
		return 0, fmt.Errorf("list projects for rename: %w", err)
	}
	tenantID := tenant.MustGet(ctx)
	moved := 0
	for _, p := range projects {
		if !areascope.Same(p.Area, from) {
			continue
		}
		before := *p
		p.Area = to
		err := s.storage.Update(ctx, &before, p)
		if errors.Is(err, project.ErrProjectChanged) {
			continue // it got another area meanwhile: not one of this area any more
		}
		if err != nil {
			return moved, fmt.Errorf("move project %s to area: %w", p.Key, err)
		}
		s.publishEvent(ctx, "project.updated", tenantID, p)
		moved++
	}
	if moved == 0 {
		return 0, errx.NotFound("no projects in area " + from)
	}
	return moved, nil
}
