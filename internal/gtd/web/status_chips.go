package web

import (
	"slices"
	"strconv"
	"strings"

	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
)

// statusOrder puts the statuses of the default workflow first; those of a
// project's own workflow follow by name, and hold is last.
var statusOrder = []string{taskmodel.StatusTodo, taskmodel.StatusInProgress, taskmodel.StatusReview}

// statusChips is the status filter: ANY and one chip per status among the tasks
// that every other filter lets through, with its count. Nil when all of them
// have the same status, as in a view that is about one status.
func statusChips(path string, f gtd.Filter, snap *gtd.Snapshot, tix *tierIndex) []FilterChip {
	rest := f
	rest.Status = ""
	counts := map[string]int{}
	for _, t := range tix.keep(snap.Index.Apply(rest), f.Tier) {
		counts[t.Status]++
	}
	if f.Status != "" {
		counts[f.Status] += 0
	}
	if len(counts) < 2 {
		return nil
	}
	names := make([]string, 0, len(counts))
	for s := range counts {
		names = append(names, s)
	}
	slices.SortFunc(names, compareStatus)
	chips := []FilterChip{statusChip(path, f, "", "any")}
	for _, s := range names {
		chips = append(chips, statusChip(path, f, s, strings.ReplaceAll(s, "_", " ")+" "+strconv.Itoa(counts[s])))
	}
	return chips
}

func statusChip(path string, f gtd.Filter, status, label string) FilterChip {
	active, class := f.Status == status, "t-s-out"
	if active {
		class = "t-s-ink"
	}
	f.Status = status
	return FilterChip{Label: label, Href: chipHref(path, f), Class: class, Active: active}
}

func compareStatus(a, b string) int {
	rank := func(s string) int {
		if s == taskmodel.StatusHold {
			return len(statusOrder) + 1
		}
		if i := slices.Index(statusOrder, s); i >= 0 {
			return i
		}
		return len(statusOrder)
	}
	if d := rank(a) - rank(b); d != 0 {
		return d
	}
	return strings.Compare(a, b)
}
