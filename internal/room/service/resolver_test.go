package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/room/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

type fakeTasks map[string]bool

func (f fakeTasks) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	if !f[key] {
		return nil, errors.New("not found")
	}
	return &taskmodel.Task{Key: key}, nil
}

type fakeProjects []string

func (f fakeProjects) List(context.Context) ([]*projectmodel.Project, error) {
	out := make([]*projectmodel.Project, 0, len(f))
	for _, k := range f {
		out = append(out, &projectmodel.Project{Key: k})
	}
	return out, nil
}

func TestProjectTaskResolver(t *testing.T) {
	r := ProjectTaskResolver{Tasks: fakeTasks{"HERO-1": true}, Projects: fakeProjects{"HERO"}}
	require.NoError(t, r.Resolve(context.Background(), model.Ref{Name: "HERO", ProjectKey: "HERO"}))
	require.NoError(t, r.Resolve(context.Background(), model.Ref{Name: "HERO-1", ProjectKey: "HERO", IsTask: true}))
	for _, ref := range []model.Ref{
		{Name: "OTHER", ProjectKey: "OTHER"},
		{Name: "HERO-9", ProjectKey: "HERO", IsTask: true},
	} {
		err := r.Resolve(context.Background(), ref)
		require.Error(t, err)
		assert.Equal(t, 404, errx.HTTPStatus(err))
	}
}

func TestParseRoom(t *testing.T) {
	for in, want := range map[string]string{"#hero": "HERO", "HERO": "HERO", "#Hero-478": "HERO-478"} {
		ref, err := model.ParseRoom(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, ref.Name)
	}
	for _, bad := range []string{"", "#", "#-1", "#HERO-", "#HERO-x", "##HERO", "#HERO 1", "#HERO'}", "#1ABC", "#" + "ABCDEFGHIJKLMNOPQ"} {
		_, err := model.ParseRoom(bad)
		assert.Error(t, err, bad)
	}
}
