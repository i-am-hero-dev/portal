// Package web — list_tier.go narrows a list page by effective tier and builds
// its tier chip row. The task index knows nothing of tiers, so the narrowing
// happens here, through the tier service, after the view is built.
package web

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/errx"
)

// tierIndex holds the effective tier of every task a page may show, read once
// so the list, its context chip counts and the tier chip counts agree.
type tierIndex struct {
	eff map[bson.ObjectID]tasktier.Effective
	// names are the tier names of the sets in force for the listed projects,
	// in the order the sets give them, without repeats.
	names []string
	// any: at least one listed task belongs to a project with a confirmed
	// repo. Without one there is nothing to filter by and the row is hidden.
	any bool
	// reading are the projects in scope whose tier file was never read (see
	// list_tier_reading.go); listed holds the projects of the wide list.
	reading []*projectmodel.Project
	listed  map[bson.ObjectID]bool
}

// TierNames is what the tier service adds to TierViews: the tier names in
// force for projects, read from the projects and not from their tasks, and the
// projects whose names are not known yet because their file is being read. The
// handler uses it when the TierViews it was given also answers it.
type TierNames interface {
	ProjectTierNames(ctx context.Context, projectIDs []bson.ObjectID) (names []string, reading []bson.ObjectID, err error)
}

// buildTierIndex resolves the tasks of every list given (duplicates are read
// once). The names a tier filter may take come from the projects in scope, so
// they do not change when a search, a context or the last task leaves the view
// empty; the first list (the wide one: the view without search, context or
// tier) adds the names its tasks' sets carry and tells whether any task has a
// tier. A nil result with a nil error means tiers are not wired.
func (h *Handler) buildTierIndex(ctx context.Context, snap *gtd.Snapshot, lists ...[]*taskmodel.Task) (*tierIndex, error) {
	if h.tierViews == nil {
		return nil, nil
	}
	ctx = tasktier.WithRenderMemo(ctx) // one lookup per project for the whole list
	var all []*taskmodel.Task
	seen := map[bson.ObjectID]bool{}
	for _, l := range lists {
		for _, t := range l {
			if !seen[t.ID] {
				seen[t.ID] = true
				all = append(all, t)
			}
		}
	}
	ix := &tierIndex{eff: make(map[bson.ObjectID]tasktier.Effective, len(all)), listed: map[bson.ObjectID]bool{}}
	// The names first: they read every project of the snapshot at once, and the
	// tasks then find theirs in the memo. The other way round reads twice.
	if tn, ok := h.tierViews.(TierNames); ok {
		ids := make([]bson.ObjectID, 0, len(projectsOf(snap)))
		for _, p := range projectsOf(snap) {
			ids = append(ids, p.ID)
		}
		scoped, reading, nerr := tn.ProjectTierNames(ctx, ids)
		if nerr != nil {
			return nil, fmt.Errorf("resolve tier names of the projects: %w", nerr)
		}
		ix.names = slices.DeleteFunc(scoped, func(n string) bool { return n == tasktier.Unknown })
		for _, p := range projectsOf(snap) {
			if slices.Contains(reading, p.ID) {
				ix.reading = append(ix.reading, p)
			}
		}
		ix.any = len(ix.names) > 0 || len(ix.reading) > 0
	}
	views, err := h.tierViews.TaskViews(ctx, all)
	if err != nil {
		return nil, fmt.Errorf("resolve task tiers for the list: %w", err)
	}
	wide := map[bson.ObjectID]bool{}
	if len(lists) > 0 {
		for _, t := range lists[0] {
			wide[t.ID], ix.listed[t.ProjectID] = true, true
		}
	}
	for i, t := range all {
		ix.eff[t.ID] = views[i].Effective
		if !wide[t.ID] {
			continue
		}
		ix.any = ix.any || views[i].Effective.Applies
		for _, n := range views[i].Names {
			if n != tasktier.Unknown && !slices.Contains(ix.names, n) {
				ix.names = append(ix.names, n)
			}
		}
	}
	return ix, nil
}

// validate checks the tier query value against the names in force: an enum
// input must never reach a filter unchecked. Empty is "no filter".
func (ix *tierIndex) validate(name string) error {
	if name == "" || name == tasktier.Unknown {
		return nil
	}
	if ix != nil && slices.Contains(ix.names, name) {
		return nil
	}
	allowed := []string{tasktier.Unknown}
	if ix != nil {
		allowed = append(ix.names, allowed...)
	}
	return errx.Validation(fmt.Sprintf("tier %q is not a tier in force here; allowed: %s", name, strings.Join(allowed, ", ")))
}

// keep returns the tasks whose effective tier matches name; an empty name
// keeps all of them.
func (ix *tierIndex) keep(tasks []*taskmodel.Task, name string) []*taskmodel.Task {
	if name == "" || ix == nil {
		return tasks
	}
	out := make([]*taskmodel.Task, 0, len(tasks))
	for _, t := range tasks {
		if ix.eff[t.ID].Matches(name) {
			out = append(out, t)
		}
	}
	return out
}

// tierChips is the tier filter row: ALL, one chip per tier name with its
// count among tasks (already narrowed by everything but the tier), and
// "unknown". The active chip is always listed, so an empty result still shows
// what is filtering. Nil when no task of the view has a tier at all, so a page
// of tasks without a repo shows no row.
func (ix *tierIndex) tierChips(path string, f gtd.Filter, tasks []*taskmodel.Task) []FilterChip {
	if ix == nil || !ix.any && !ix.gone(f) {
		return nil
	}
	names := slices.Clone(ix.names)
	if f.Tier != "" && f.Tier != tasktier.Unknown && !slices.Contains(names, f.Tier) {
		names = append(names, f.Tier) // nobody knows it (see checkOpen)
	}
	counts := map[string]int{}
	for _, t := range tasks {
		e := ix.eff[t.ID]
		for _, n := range names {
			if e.Matches(n) {
				counts[n]++
			}
		}
		if e.Matches(tasktier.Unknown) {
			counts[tasktier.Unknown]++
		}
	}
	chip := func(label, name string) FilterChip {
		nf := f
		nf.Tier = name
		text := label
		if name != "" {
			text += " " + strconv.Itoa(counts[name])
		}
		class := "t-s-out"
		if f.Tier == name {
			class = "t-s-ink"
		}
		return FilterChip{Label: text, Href: chipHref(path, nf), Class: class, Active: f.Tier == name}
	}
	chips := []FilterChip{chip("any", "")}
	for _, n := range append(names, tasktier.Unknown) {
		if counts[n] > 0 || f.Tier == n {
			chips = append(chips, chip(n, n))
		}
	}
	return chips
}
