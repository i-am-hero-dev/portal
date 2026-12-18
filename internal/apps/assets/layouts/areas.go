// Package layouts — areas.go groups the user's projects by area of
// responsibility for the sidebar (docs/mockups/areas.html).
package layouts

import (
	"encoding/json"
	"sort"
	"strings"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
)

// NoArea labels the group of projects without an area.
const NoArea = "no area"

// AreaGroup is one area in the sidebar with its active projects.
type AreaGroup struct {
	Name string
	// Area is the stored value ("" for the no-area group); the focus
	// button posts it.
	Area string
	// Class is the stable colour (same hashing as tags).
	Class    string
	Projects []ProjectLink
	// Focused: this area is the current focus. Dim: another area is.
	Focused, Dim bool
}

// ProjectLink is a project row in an area group.
type ProjectLink struct {
	ID, Href, Key, Name string
	// Progress feeds the bar and percent (ApplyProgress).
	Progress Progress
	// List marks a single-action list (never done), drawn with a "·".
	List   bool
	Active bool
}

// GroupByArea builds the sidebar groups: named areas sorted by name, then
// the no-area group. Only active projects are listed (on-hold, dropped and
// done ones live on the Projects page). Returns nil when no project has an
// area, so the sidebar stays as it was for users who do not use areas.
func GroupByArea(projects []*projectmodel.Project, focus string) []AreaGroup {
	byArea := map[string][]ProjectLink{}
	spelling := map[string]string{} // lowercase -> first spelling met
	named := false
	for _, p := range projects {
		if p.EffectiveStatus() != projectmodel.StatusActive {
			continue
		}
		// "Softhobby" and "SOFTHOBBY" are one group; the first spelling
		// met names it (the migration keeps the data to one spelling).
		area := p.Area
		if area != "" {
			named = true
			key := strings.ToLower(area)
			if _, ok := spelling[key]; !ok {
				spelling[key] = area
			}
			area = spelling[key]
		}
		byArea[area] = append(byArea[area], newProjectLink(p))
	}
	if !named {
		return nil
	}
	names := make([]string, 0, len(byArea))
	for a := range byArea {
		if a != "" {
			names = append(names, a)
		}
	}
	sort.Strings(names)
	if _, ok := byArea[""]; ok {
		names = append(names, "")
	}
	out := make([]AreaGroup, 0, len(names))
	for _, a := range names {
		links := byArea[a]
		sort.Slice(links, func(i, j int) bool { return links[i].Name < links[j].Name })
		g := AreaGroup{Name: a, Area: a, Class: TagClass(a), Projects: links}
		if a == "" {
			g.Name, g.Class = NoArea, "t-c-gray"
		}
		g.Focused = focus != "" && areascope.Same(a, focus)
		g.Dim = focus != "" && !areascope.Same(a, focus)
		out = append(out, g)
	}
	return out
}

// MarkActiveProject flags the project being viewed: its task list
// (/all?project=<id>) or its description page (/projects/<id>).
func (d *SidebarData) MarkActiveProject(path, project string) {
	for i := range d.Areas {
		for j := range d.Areas[i].Projects {
			id := d.Areas[i].Projects[j].ID
			d.Areas[i].Projects[j].Active = path == "/projects/"+id || (path == "/all" && project == id)
		}
	}
}

// focusVals is the hx-vals JSON for the focus buttons (json.Marshal, never
// string building: area names are user text).
func focusVals(area string) string {
	b, err := json.Marshal(map[string]string{"area": area})
	if err != nil {
		return "{}"
	}
	return string(b)
}
