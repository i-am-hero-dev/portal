// Package web — list_build.go builds the data of a list page: tasks grouped
// by project and the chip filter row.
package web

import (
	"context"
	"net/url"
	"sort"
	"sync"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// listPage evaluates a filter and builds the page data. It also returns the
// snapshot it read, so Today can build its forecast and counts from the same
// read instead of loading every task again.
func (h *Handler) listPage(c fiber.Ctx, f gtd.Filter, title, path string) (ViewPage, *gtd.Snapshot, error) {
	snap, tasks, err := h.gtd.ListView(c.Context(), f)
	if err != nil {
		return ViewPage{}, nil, err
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
	var (
		tix     *tierIndex
		tierErr error
		groups  []TaskGroup
		wg      sync.WaitGroup
		ctx     = c.Context()
	)
	wg.Go(func() { tix, tierErr = h.buildTierIndex(ctx, snap, wide, tasks, base) })
	if f.Tier == "" {
		// Every task stays in the list, so its rows need not wait for the tiers.
		groups = h.taskGroups(ctx, tasks, snap)
	}
	wg.Wait() // before any return: the request's context ends with it
	if tierErr != nil {
		return ViewPage{}, nil, tierErr
	}
	if err = tix.checkOpen(f); err != nil {
		return ViewPage{}, nil, err
	}
	p := ViewPage{Title: title, Path: path, View: f.View, Search: f.Search, FilterQuery: filterQuery(f), Tier: f.Tier}
	p.StatusChips = statusChips(path, f, snap, tix)
	p.TierChips = tix.tierChips(path, f, tasks)
	p.TierGone = tix.gone(f)
	if p.TierReading = tix.readingFor(f); len(p.TierReading) > 0 || p.TierGone {
		nf := f
		nf.Tier = tasktier.Unknown
		p.UnknownHref = chipHref(path, nf)
	}
	tasks, base = tix.keep(tasks, f.Tier), tix.keep(base, f.Tier)
	p.Count = len(tasks)
	if f.Tier != "" {
		groups = h.taskGroups(ctx, tasks, snap)
	}
	p.Groups = groups
	p.Chips = contextChips(path, f, base, snap)
	if f.View == gtd.ViewAvailable {
		if n := snap.Index.BlockedCount(f); n > 0 {
			p.Blocked, p.BlockedHref = n, chipHref("/all", f)
		}
	}
	p.Hidden = hiddenParams(f)
	return p, snap, nil
}

// taskGroups turns tasks into the project groups of the shared task table:
// the one place that fills a row with everything the Next actions row
// shows (subtask counts, agent liveness, delivery badge, project steps).
// Every page that lists tasks as rows goes through it, so the lists look
// and behave alike.
func (h *Handler) taskGroups(ctx context.Context, tasks []*taskmodel.Task, snap *gtd.Snapshot) []TaskGroup {
	var (
		steps map[string]taskmodel.SubtaskCount
		wg    sync.WaitGroup
	)
	wg.Go(func() { steps = h.projectSteps(ctx, sequentialOf(tasks, snap)) }) // needs no row
	groups := groupByProject(h.taskRows(ctx, tasks, snap), snap)
	wg.Wait()
	setProjectSteps(groups, steps)
	return groups
}

// taskRows are the filled rows of the tasks, in their order.
func (h *Handler) taskRows(ctx context.Context, tasks []*taskmodel.Task, snap *gtd.Snapshot) []TaskRow {
	rows := make([]TaskRow, 0, len(tasks))
	for _, t := range tasks {
		rows = append(rows, rowFor(t, snap))
	}
	// One query each, and each fills its own fields of the rows.
	var wg sync.WaitGroup
	wg.Go(func() { h.addSubtaskCounts(ctx, rows) })
	wg.Go(func() { h.addLiveness(ctx, rows) })
	wg.Go(func() { h.addDelivery(ctx, rows) })
	wg.Go(func() { h.addHolds(ctx, rows) })
	wg.Wait()
	return rows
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
	if f.Status != "" || f.StatusExplicit {
		m["status"] = f.Status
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
