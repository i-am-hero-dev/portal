// Package web — list_build.go builds the data of a list page: tasks grouped
// by project and the chip filter row.
package web

import (
	"context"
	"net/url"
	"sort"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// listPage evaluates a filter and builds the page data.
func (h *Handler) listPage(c fiber.Ctx, f gtd.Filter, title, path string) (ViewPage, error) {
	snap, tasks, err := h.gtd.View(c.Context(), f)
	if err != nil {
		return ViewPage{}, err
	}
	// Chip counts ignore the chosen context, so every chip says how many
	// tasks it would show; the other narrowing stays.
	base := tasks
	if f.Tag != "" {
		nf := f
		nf.Tag = ""
		base = snap.Index.Apply(nf)
	}
	// The tier narrows last. Its chips count the tasks every other filter
	// already let through, the context chips count them after the tier.
	// The wide list (the view and project, no search, context or tier) feeds
	// the names the tier value is checked against.
	wide := snap.Index.Apply(gtd.Filter{View: f.View, ProjectID: f.ProjectID})
	tix, err := h.buildTierIndex(c.Context(), snap, wide, tasks, base)
	if err != nil {
		return ViewPage{}, err
	}
	if err = tix.validate(f.Tier); err != nil {
		return ViewPage{}, err
	}
	p := ViewPage{Title: title, Path: path, View: f.View, Search: f.Search, FilterQuery: filterQuery(f), Tier: f.Tier}
	p.TierChips = tix.tierChips(path, f, tasks)
	tasks, base = tix.keep(tasks, f.Tier), tix.keep(base, f.Tier)
	p.Count = len(tasks)
	p.Groups = h.taskGroups(c.Context(), tasks, snap)
	p.Chips = contextChips(path, f, base, snap)
	if f.View == gtd.ViewAvailable {
		if n := snap.Index.BlockedCount(f); n > 0 {
			p.Blocked, p.BlockedHref = n, chipHref("/all", f)
		}
	}
	p.Hidden = hiddenParams(f)
	return p, nil
}

// taskGroups turns tasks into the project groups of the shared task table:
// the one place that fills a row with everything the Next actions row
// shows (subtask counts, agent liveness, delivery badge, project steps).
// Every page that lists tasks as rows goes through it, so the lists look
// and behave alike.
func (h *Handler) taskGroups(ctx context.Context, tasks []*taskmodel.Task, snap *gtd.Snapshot) []TaskGroup {
	rows := make([]TaskRow, 0, len(tasks))
	for _, t := range tasks {
		rows = append(rows, rowFor(t, snap))
	}
	h.addSubtaskCounts(ctx, rows)
	h.addLiveness(ctx, rows)
	h.addDelivery(ctx, rows)
	groups := groupByProject(rows, snap)
	h.addProjectSteps(ctx, groups)
	return groups
}

// hiddenParams are the narrowing parameters the search form must keep.
func hiddenParams(f gtd.Filter) map[string]string {
	m := map[string]string{}
	if f.Tag != "" {
		m["tag"] = f.Tag
	}
	if f.ProjectID != "" {
		m["project"] = f.ProjectID
	}
	if f.Unclaimed {
		m["unclaimed"] = "true"
	}
	if f.Mine {
		m["mine"] = "true"
	}
	if f.Tier != "" || f.TierExplicit {
		// A perspective saved with a tier carries the param even when empty,
		// so "any" is told apart from "open the saved filter".
		m["tier"] = f.Tier
	}
	return m
}

// chipHref is the page URL for a filter. path is a literal route of ours.
func chipHref(path string, f gtd.Filter) string {
	v := url.Values{}
	for k, val := range hiddenParams(f) {
		v.Set(k, val)
	}
	if f.Search != "" {
		v.Set("q", f.Search)
	}
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

// groupByProject buckets rows by project (sorted by name) and puts each
// subtask right under its parent when the parent is in the same group.
func groupByProject(rows []TaskRow, snap *gtd.Snapshot) []TaskGroup {
	idx := map[string]int{}
	var groups []TaskGroup
	for ri := range rows {
		r := &rows[ri]
		k := r.ProjectKey
		i, ok := idx[k]
		if !ok {
			g := TaskGroup{ProjectKey: r.ProjectKey, ProjectName: r.ProjectName}
			if r.ProjectKey == "" {
				g.ProjectName = "no project"
			}
			idx[k], i = len(groups), len(groups)
			groups = append(groups, g)
		}
		groups[i].Rows = append(groups[i].Rows, *r)
	}
	for i := range groups {
		groups[i].Rows = nestSubtasks(groups[i].Rows)
		for _, p := range projectsOf(snap) {
			if p.Key == groups[i].ProjectKey {
				groups[i].Type = projectTypeLabel(p.EffectiveType())
				groups[i].ProjectID = p.ID.Hex()
				groups[i].Sequential = p.EffectiveType() == projectmodel.TypeSequential
			}
		}
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].ProjectName < groups[b].ProjectName })
	return groups
}

func projectTypeLabel(t string) string {
	if t == projectmodel.TypeSingleAction {
		return "single actions"
	}
	return t
}

// nestSubtasks moves each subtask behind its parent (when listed too).
func nestSubtasks(rows []TaskRow) []TaskRow {
	listed := map[string]bool{}
	for i := range rows {
		listed[rows[i].ID] = true
	}
	kids := map[string][]TaskRow{}
	var out []TaskRow
	for i := range rows {
		r := &rows[i]
		if r.ParentID != "" && listed[r.ParentID] {
			kids[r.ParentID] = append(kids[r.ParentID], *r)
		} else {
			if r.ParentID != "" {
				r.Orphan = true
			}
			out = append(out, *r)
		}
	}
	if len(kids) == 0 {
		return rows
	}
	nested := make([]TaskRow, 0, len(rows))
	for i := range out {
		nested = append(nested, out[i])
		nested = append(nested, kids[out[i].ID]...)
	}
	return nested
}

// filterQuery encodes the narrowing part of a filter for "save as perspective".
func filterQuery(f gtd.Filter) string {
	v := url.Values{}
	for k, val := range hiddenParams(f) {
		v.Set(k, val)
	}
	if f.Search != "" {
		v.Set("q", f.Search)
	}
	return v.Encode()
}

// projectsOf tolerates a nil snapshot (unit tests build groups without one).
func projectsOf(snap *gtd.Snapshot) []*projectmodel.Project {
	if snap == nil {
		return nil
	}
	return snap.Projects
}
