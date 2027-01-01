package layouts

import (
	"hash/fnv"
	"sort"
	"strconv"
)

// Shape is a short fingerprint of what the sidebar lists: the contexts and
// the project rows with their names and areas, but not the numbers. The
// numbers arrive in the "counts" event; when the fingerprint of the event
// differs from the one the page was drawn with, a context or project came or
// went and the page fetches the sidebar once.
func (d *SidebarData) Shape() string {
	h := fnv.New64a()
	add := func(parts ...string) {
		for _, p := range parts {
			_, _ = h.Write([]byte(p))
			_, _ = h.Write([]byte{0})
		}
	}
	// The contexts are listed by their keys in a fixed order: when only the
	// ranking changes, the page reorders the rows itself.
	keys := make([]string, 0, len(d.Contexts))
	for _, c := range d.Contexts {
		keys = append(keys, c.Key)
	}
	sort.Strings(keys)
	for _, k := range keys {
		add("c", k)
	}
	add("more", strconv.Itoa(d.ContextsMore))
	row := func(p ProjectLink) { add("p", p.ID, p.Key, p.Name, strconv.FormatBool(p.List)) }
	for _, g := range d.Areas {
		add("a", g.Name)
		for _, p := range g.Projects {
			row(p)
		}
	}
	for _, p := range d.Projects {
		row(p)
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

// ProjectCounts is what the page needs to redraw one project row: the open
// count of a list, or the bar (filled segments) and percent of a project.
type ProjectCounts struct {
	Open    int `json:"open"`
	Percent int `json:"pct"`
	Segs    int `json:"segs"`
	// Label is the row's accessible name, which holds the percent.
	Label string `json:"label"`
}

// ProjectCountsByID lists the rows of the sidebar with their numbers.
func (d *SidebarData) ProjectCountsByID() map[string]ProjectCounts {
	out := map[string]ProjectCounts{}
	add := func(p ProjectLink) {
		out[p.ID] = ProjectCounts{Open: p.Progress.Open, Percent: p.Progress.Percent(), Segs: p.Progress.Segs(), Label: projectLabel(p)}
	}
	for _, g := range d.Areas {
		for _, p := range g.Projects {
			add(p)
		}
	}
	for _, p := range d.Projects {
		add(p)
	}
	return out
}

// ContextCounts maps each listed context key to its available count.
func (d *SidebarData) ContextCounts() map[string]int {
	out := make(map[string]int, len(d.Contexts))
	for _, c := range d.Contexts {
		out[c.Key] = c.Count
	}
	return out
}

// ContextOrder is the keys of the listed contexts in display order.
func (d *SidebarData) ContextOrder() []string {
	out := make([]string, 0, len(d.Contexts))
	for _, c := range d.Contexts {
		out = append(out, c.Key)
	}
	return out
}
