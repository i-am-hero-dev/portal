package layouts_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apps/assets/layouts"
	projectmodel "iamhero.dev/internal/project/model"
)

// "Softhobby" and "SOFTHOBBY" are one sidebar group, and a focus typed in
// either case focuses it.
func TestGroupByArea_MergesCaseVariants(t *testing.T) {
	mk := func(key, area string) *projectmodel.Project {
		return &projectmodel.Project{ID: bson.NewObjectID(), Key: key, Name: key, Area: area}
	}
	projects := []*projectmodel.Project{mk("HERO", "SOFTHOBBY"), mk("AGENT", "SOFTHOBBY"), mk("XF", "softhobby"), mk("PAD", "acme")}

	groups := layouts.GroupByArea(projects, "Softhobby")
	assert.Len(t, groups, 2)
	assert.Equal(t, "SOFTHOBBY", groups[0].Name)
	assert.Len(t, groups[0].Projects, 3)
	assert.True(t, groups[0].Focused)
	assert.False(t, groups[0].Dim)
	assert.True(t, groups[1].Dim, "acme is dimmed by the softhobby focus")
}

// A sidebar project row opens the project's task list (HERO-77) and is
// marked current both there and on the project's description page.
func TestProjectRow_OpensTaskList(t *testing.T) {
	p := &projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO", Name: "Hero", Area: "SOFTHOBBY"}
	d := layouts.SidebarData{Areas: layouts.GroupByArea([]*projectmodel.Project{p}, "")}
	row := &d.Areas[0].Projects[0]
	assert.Equal(t, "/all?project="+p.ID.Hex(), row.Href)

	for _, tc := range []struct {
		path, project string
		want          bool
	}{
		{"/all", p.ID.Hex(), true},
		{"/projects/" + p.ID.Hex(), "", true},
		{"/all", "", false},
		{"/next", p.ID.Hex(), false},
	} {
		d.MarkActiveProject(tc.path, tc.project)
		assert.Equal(t, tc.want, row.Active, tc.path+"?project="+tc.project)
	}
}
