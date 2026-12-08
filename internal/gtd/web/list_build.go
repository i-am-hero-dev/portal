// Package web — list_build.go builds the data of a list page: tasks grouped
// by project and the chip filter row.
package web

import (
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/apps/assets/layouts"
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
	p := ViewPage{Title: title, Path: path, View: f.View, Search: f.Search, FilterQuery: filterQuery(f), Count: len(tasks)}
	rows := make([]TaskRow, 0, len(tasks))
	for _, t := range tasks {
		rows = append(rows, rowFor(t, snap))
	}
	h.addSubtaskCounts(c.Context(), rows)
	h.addLiveness(c.Context(), rows)
	h.addDelivery(c.Context(), rows)
	p.Groups = groupByProject(rows, snap)
	h.addProjectSteps(c.Context(), p.Groups)
	// Chip counts ignore the chosen context, so every chip says how many
	// tasks it would show; the other narrowing stays.
	base := tasks
	if f.Tag != "" {
		nf := f
		nf.Tag = ""
		base = snap.Index.Apply(nf)
	}
	p.Chips = contextChips(path, f, base, snap)
	if f.View == gtd.ViewAvailable {
		if n := snap.Index.BlockedCount(f); n > 0 {
			p.Blocked, p.BlockedHref = n, chipHref("/all", f)
		}
	}
	p.Hidden = hiddenParams(f)
	return p, nil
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

// contextChips is the filter row: ALL, one chip per context that has tasks
// in this view (coloured like everywhere else, with its count), and the
// "unclaimed" toggle that hides tasks an agent holds.
func contextChips(path string, f gtd.Filter, base []*taskmodel.Task, snap *gtd.Snapshot) []FilterChip {
	counts := map[string]int{}
	for _, t := range base {
		seen := map[string]bool{}
		for _, tg := range t.Tags {
			for _, k := range taskmodel.TagLineage(tg.Key) {
				if !seen[k] {
					seen[k] = true
					counts[k]++
				}
			}
		}
	}
	all := f
	all.Tag = ""
	chips := []FilterChip{{Label: "ALL", Href: chipHref(path, all), Class: "t-s-ink", Active: f.Tag == ""}}
	for _, tc := range snap.Index.SortedTags() {
		if counts[tc.Key] == 0 && tc.Key != f.Tag {
			continue
		}
		nf := f
		nf.Tag = tc.Key
		chips = append(chips, FilterChip{
			Label: "@" + tc.Key + " " + strconv.Itoa(counts[tc.Key]), Href: chipHref(path, nf),
			Class: layouts.TagClass(tc.Key), Active: tc.Key == f.Tag,
		})
		// A key:value filter (person:sasha, HERO-23) shows as its own
		// active chip next to its key, so the page says who it is about.
		if k, v, ok := strings.Cut(f.Tag, ":"); ok && v != "" && strings.EqualFold(k, tc.Key) {
			n := 0
			if ref, err := taskmodel.ParseTagRef(f.Tag); err == nil {
				for _, t := range base {
					if taskmodel.HasTag(t.Tags, ref) {
						n++
					}
				}
			}
			chips = append(chips, FilterChip{Label: "@" + f.Tag + " " + strconv.Itoa(n), Href: chipHref(path, f), Class: layouts.TagClass(tc.Key), Active: true})
		}
	}
	tog := f
	tog.Unclaimed = !f.Unclaimed
	return append(chips, FilterChip{Label: "unclaimed", Href: chipHref(path, tog), Class: "t-s-out", Active: f.Unclaimed})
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
