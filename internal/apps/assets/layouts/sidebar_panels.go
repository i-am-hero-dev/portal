// Package layouts — sidebar_panels.go holds the data of the Contexts and
// Projects panels of the sidebar (docs/mockups/terminal.html).
package layouts

import (
	"net/url"
	"sort"
	"strconv"
	"strings"

	projectmodel "iamhero.dev/internal/project/model"
)

// segments is the length of the progress bar (one segment = 10%).
const segments = 10

// ContextLink is one context (tag) row in the sidebar.
type ContextLink struct {
	Href, Key, Label string
	// Class is the stable highlighter colour (TagClass).
	Class string
	// Depth indents nested contexts ("errands/hardware" is depth 1).
	Depth int
	// Count is the number of available actions; hidden while on hold.
	Count int
	// OnHold shows a HOLD chip instead of the count (own or a parent's hold).
	OnHold bool
	Active bool
}

// FlatContextLink builds a row of a flat list (the sidebar's top contexts,
// HERO-317): the label is the full key, so "errands/hardware" stays readable.
func FlatContextLink(key string, count int) ContextLink {
	l := NewContextLink(key, 0, count, false)
	l.Label = key
	return l
}

// NewContextLink builds a row of the nested contexts tree: nested keys show
// only their last segment, indented by depth.
func NewContextLink(key string, depth, count int, hold bool) ContextLink {
	label := key
	if i := strings.LastIndex(key, "/"); i >= 0 {
		label = key[i+1:]
	}
	return ContextLink{
		Href: "/next?tag=" + url.QueryEscape(key), Key: key, Label: label,
		Class: TagClass(key), Depth: depth, Count: count, OnHold: hold,
	}
}

// Progress is the open/finished split of one project (see gtd.Progress).
type Progress struct{ Open, Done int }

// Percent is the finished share of the project's work, 0 when it has none.
func (p Progress) Percent() int {
	if p.Open+p.Done == 0 {
		return 0
	}
	return p.Done * 100 / (p.Open + p.Done)
}

// Segs is how many of the bar's segments are filled.
func (p Progress) Segs() int { return (p.Percent() + 5) / segments }

// ApplyProgress fills ProjectLink.Progress from per-project counts.
func (d *SidebarData) ApplyProgress(m map[string]Progress) {
	for i := range d.Areas {
		for j := range d.Areas[i].Projects {
			d.Areas[i].Projects[j].Progress = m[d.Areas[i].Projects[j].ID]
		}
	}
	for i := range d.Projects {
		d.Projects[i].Progress = m[d.Projects[i].ID]
	}
}

// ActiveProjectLinks is the flat project list for users without areas:
// active projects sorted by name.
func ActiveProjectLinks(projects []*projectmodel.Project) []ProjectLink {
	var out []ProjectLink
	for _, p := range projects {
		if p.EffectiveStatus() == projectmodel.StatusActive {
			out = append(out, newProjectLink(p))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// newProjectLink: the row opens the project's task list, not its description
// page (the list is what one wants from the sidebar; the description is one
// click away from the list header).
func newProjectLink(p *projectmodel.Project) ProjectLink {
	return ProjectLink{
		ID: p.ID.Hex(), Href: "/all?project=" + p.ID.Hex(), Key: p.Key, Name: p.Name,
		List: p.Type == projectmodel.TypeSingleAction,
	}
}

// MarkActiveContext flags the context whose tag the current URL filters by.
func (d *SidebarData) MarkActiveContext(path, tag string) {
	for i := range d.Contexts {
		d.Contexts[i].Active = path == "/next" && tag == d.Contexts[i].Key
	}
}

// projectLabel is the accessible name of a project row (the visible row has
// only the key and the bar).
// The name starts with the row's visible text (key, then "· list N" or
// "N%"), as WCAG 2.5.3 and axe's label-content-name-mismatch want, then
// says what it means (HERO-306).
func projectLabel(p ProjectLink) string {
	if p.List {
		return p.Key + " · list " + strconv.Itoa(p.Progress.Open) + ": " + p.Name + ", " + strconv.Itoa(p.Progress.Open) + " open actions"
	}
	return p.Key + " " + strconv.Itoa(p.Progress.Percent()) + "%: " + p.Name + ", done"
}
