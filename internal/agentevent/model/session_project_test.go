package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

func TestProjectsOf(t *testing.T) {
	demo, film := bson.NewObjectID(), bson.NewObjectID()
	folder := func(id bson.ObjectID, key, dir string) model.Route {
		return model.Route{ProjectID: id, ProjectKey: key, Kind: model.RouteCwdPrefix, Pattern: dir}
	}
	routes := []model.Route{
		folder(demo, "DEMO", "/work"),
		folder(film, "FILM", "/work/film"),
		folder(demo, "DEMO", "/notes"),
		folder(film, "FILM", "/notes"),
		{ProjectID: demo, ProjectKey: "DEMO", Kind: model.RouteGitRemote, Pattern: "github.com/acme/demo"},
		{ProjectID: film, ProjectKey: "FILM", Kind: model.RouteCwdPrefix, Pattern: "/asked", Status: model.RouteStatusPending},
	}
	cases := []struct {
		name string
		s    model.Session
		want []string
	}{
		{"inside a folder", model.Session{Cwd: "/work/app/cmd"}, []string{"DEMO"}},
		{"nested folders: the deepest only", model.Session{Cwd: "/work/film/cut"}, []string{"FILM"}},
		{"a sibling with the same prefix", model.Session{Cwd: "/workshop"}, nil},
		{"a path that leaves the folder", model.Session{Cwd: "/work/film/../../workshop"}, nil},
		{"a path that leaves for the folder around", model.Session{Cwd: "/work/film/../film-old"}, []string{"DEMO"}},
		{"a path that comes back into the folder", model.Session{Cwd: "/tmp/../work/film/./cut"}, []string{"FILM"}},
		{"a start folder and a checkout that leave it", model.Session{StartDir: "/work/../etc", RepoRoot: "/work/film/../../etc"}, nil},
		{"a trailing slash", model.Session{Cwd: "/work/film/"}, []string{"FILM"}},
		{"a folder of two projects", model.Session{Cwd: "/notes/today"}, []string{"DEMO", "FILM"}},
		{"a symlink into the folder", model.Session{Cwd: "/home/link", StartDir: "/work/film"}, []string{"FILM"}},
		{"a worktree elsewhere, by its remote", model.Session{Cwd: "/tmp/tree", GitRemote: "git@github.com:acme/demo.git"}, []string{"DEMO"}},
		{"a worktree elsewhere without a remote, by its main checkout", model.Session{Cwd: "/tmp/tree", StartDir: "/tmp/tree", RepoRoot: "/work/film"}, []string{"FILM"}},
		{"the repo beats a folder of another project", model.Session{Cwd: "/work/film", GitRemote: "https://github.com/acme/demo"}, []string{"DEMO"}},
		{"a folder still waiting for the owner", model.Session{Cwd: "/asked"}, nil},
		{"an old plugin that sent no folder", model.Session{}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []string
			for _, p := range model.ProjectsOf(routes, &c.s) {
				got = append(got, p.Key)
			}
			assert.Equal(t, c.want, got)
		})
	}
}

func TestMayHear_TheHolderOfTheTaskIsNotRefused(t *testing.T) {
	task, project := bson.NewObjectID(), bson.NewObjectID()
	other := bson.NewObjectID()
	assert.True(t, model.MayHear([]model.ProjectRef{{ID: project}}, &model.Session{}, task, project))
	assert.False(t, model.MayHear(nil, &model.Session{}, task, project))
	assert.True(t, model.MayHear(nil, &model.Session{TaskID: &task}, task, project), "it already has this task")
	assert.False(t, model.MayHear(nil, &model.Session{TaskID: &other}, task, project))
}
