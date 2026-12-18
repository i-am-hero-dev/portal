// Package web — context_chips.go builds the filter row of the list pages.
package web

import (
	"strconv"
	"strings"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/gtd"
	taskmodel "iamhero.dev/internal/task/model"
)

// contextChips is the filter row: ALL, one chip per context that has tasks
// in this view (coloured like everywhere else, with its count), and the
// "unclaimed" toggle that hides tasks an agent holds, and the "mine" toggle
// that keeps the tasks assigned to the viewer.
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
	// ALL is the filled chip only while no tag filter is on, so the active tag
	// chip is the one that stands out.
	allClass := "t-s-ink"
	if f.Tag != "" {
		allClass = "t-s-out"
	}
	chips := []FilterChip{{Label: "ALL", Href: chipHref(path, all), Class: allClass, Active: f.Tag == ""}}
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
	// A filter on a tag the registry does not list (an unknown name, or one
	// nothing carries any more) still shows as the active chip, so the page
	// says a filter is on and the empty text offers "clear" instead of the
	// generic one. Tapping the chip clears the filter, like the other toggles.
	if f.Tag != "" && !anyActive(chips) {
		chips = append(chips, FilterChip{Label: "@" + f.Tag + " 0", Href: chipHref(path, all), Class: "t-s-out", Active: true})
	}
	tog := f
	tog.Unclaimed = !f.Unclaimed
	chips = append(chips, FilterChip{Label: "unclaimed", Href: chipHref(path, tog), Class: "t-s-out", Active: f.Unclaimed})
	// "mine" is offered only once somebody has been assigned something: in a
	// workspace of one person it would be a chip that changes nothing. An
	// active filter keeps its chip so it can always be switched off.
	if f.Mine || snap.Index.HasAssignees() {
		mine := f
		mine.Mine = !f.Mine
		chips = append(chips, FilterChip{Label: "mine", Href: chipHref(path, mine), Class: "t-s-out", Active: f.Mine})
	}
	return chips
}

// anyActive reports whether a tag chip (anything but ALL) is already active.
func anyActive(chips []FilterChip) bool {
	for _, c := range chips {
		if c.Active && c.Label != "ALL" {
			return true
		}
	}
	return false
}
