package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestBoardRow_ProjectKey(t *testing.T) {
	reviews := []ProjectRole{{Key: "SHOP", Role: RoleReviews}}
	folder := func(keys ...string) SessionRow {
		var r SessionRow
		for _, k := range keys {
			r.Projects = append(r.Projects, ProjectRef{Key: k})
		}
		return r
	}
	holds := folder("SHOP")
	holds.TaskKey = "DEMO-1"
	for name, c := range map[string]struct {
		row  BoardRow
		want string
	}{
		"nothing known":                      {BoardRow{}, ""},
		"the task first":                     {BoardRow{SessionRow: holds, Roles: reviews}, "DEMO"},
		"the folder before a role elsewhere": {BoardRow{SessionRow: folder("DEMO"), Roles: reviews}, "DEMO"},
		"of two folders the one with a role": {BoardRow{SessionRow: folder("DEMO", "SHOP"), Roles: reviews}, "SHOP"},
		"only a role":                        {BoardRow{Roles: reviews}, "SHOP"},
	} {
		assert.Equal(t, c.want, c.row.ProjectKey(), name)
	}
}
