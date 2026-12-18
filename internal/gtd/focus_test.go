package gtd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestFocusOn_KeepsOnlyTheArea(t *testing.T) {
	work := &projectmodel.Project{ID: bson.NewObjectID(), Area: "Work"}
	home := &projectmodel.Project{ID: bson.NewObjectID(), Area: "Home"}
	none := &projectmodel.Project{ID: bson.NewObjectID()}
	tw := &taskmodel.Task{ProjectID: work.ID, Key: "W-1"}
	th := &taskmodel.Task{ProjectID: home.ID, Key: "H-1"}
	tn := &taskmodel.Task{ProjectID: none.ID, Key: "N-1"}
	tasks, projects := []*taskmodel.Task{tw, th, tn}, []*projectmodel.Project{work, home, none}

	gotT, gotP := focusOn("Work", tasks, projects)
	assert.Equal(t, []*taskmodel.Task{tw}, gotT)
	assert.Equal(t, []*projectmodel.Project{work}, gotP)

	gotT, gotP = focusOn("", tasks, projects)
	assert.Len(t, gotT, 3)
	assert.Len(t, gotP, 3)
}

func TestFocusOn_IgnoresCase(t *testing.T) {
	a := &projectmodel.Project{ID: bson.NewObjectID(), Area: "SOFTHOBBY"}
	b := &projectmodel.Project{ID: bson.NewObjectID(), Area: "softhobby"}
	c := &projectmodel.Project{ID: bson.NewObjectID(), Area: "acme"}
	_, got := focusOn("Softhobby", nil, []*projectmodel.Project{a, b, c})
	assert.Equal(t, []*projectmodel.Project{a, b}, got)
}
