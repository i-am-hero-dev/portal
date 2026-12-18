package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type oneProj struct{ p *projectmodel.Project }

func (o oneProj) List(context.Context) ([]*projectmodel.Project, error) {
	return []*projectmodel.Project{o.p}, nil
}

type runnerListFake struct {
	list []*model.Runner
	err  error
}

func (f runnerListFake) List(context.Context) ([]*model.Runner, error) { return f.list, f.err }

// The refusals below happen before the store is touched, so a nil store is fine.
func TestRunDefaults_Set_RefusesTheMachineBeforeSaving(t *testing.T) {
	linux := &model.Runner{ID: bson.NewObjectID(), Status: model.Status{Modes: []string{model.ModeTest, model.ModeHandsOn}}}
	ctx := tenant.Set(context.Background(), "alice")
	proj := oneProj{&projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}}

	d := NewRunDefaults(nil, proj, nil, runnerListFake{list: []*model.Runner{linux}})
	err := d.Set(ctx, "HERO", model.ModeAuto, linux.ID.Hex(), "", false, "", "")
	require.Error(t, err)
	require.Equal(t, 422, errx.HTTPStatus(err))
	require.Contains(t, err.Error(), "cannot do auto runs")

	boom := errors.New("mongo is down")
	d = NewRunDefaults(nil, proj, nil, runnerListFake{err: boom})
	err = d.Set(ctx, "HERO", model.ModeAuto, linux.ID.Hex(), "", false, "", "")
	require.ErrorIs(t, err, boom, "a database error is not 'not your runner'")
}

// A pipeline that is not a name@vN is refused before anything is saved.
func TestRunDefaults_Set_RefusesABadPipeline(t *testing.T) {
	ctx := tenant.Set(context.Background(), "alice")
	proj := oneProj{&projectmodel.Project{ID: bson.NewObjectID(), Key: "HERO"}}
	d := NewRunDefaults(nil, proj, nil, runnerListFake{})
	for _, bad := range []string{"review", "Review@", "a b@v1", "review@v1; rm", "../x@v1"} {
		err := d.Set(ctx, "HERO", model.ModeAuto, "", "", false, "", bad)
		require.Error(t, err, bad)
		require.Equal(t, 422, errx.HTTPStatus(err), bad)
	}
}
