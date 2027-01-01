package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

func TestProjectService_SetPaceLimits(t *testing.T) {
	var saved *model.Project
	store := &mockStorage{
		findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
			return &model.Project{ID: id, TenantID: "test-tenant", Name: "Demo"}, nil
		},
		updateFn: func(_ context.Context, p *model.Project) error { saved = p; return nil },
	}
	svc := newTestServiceWithTasks(t, store, &mockTaskStorage{})
	ctx := tenantCtx("test-tenant")
	id := bson.NewObjectID().Hex()

	require.NoError(t, svc.SetPaceLimits(ctx, id, 100, 50), "the highest allowed")
	assert.Equal(t, []int{100, 50}, []int{saved.Settings.PaceRepairsPct, saved.Settings.PaceTakenBack})
	require.NoError(t, svc.SetPaceLimits(ctx, id, 0, 0), "0 goes back to the defaults")
	assert.Equal(t, []int{0, 0}, []int{saved.Settings.PaceRepairsPct, saved.Settings.PaceTakenBack})

	saved = nil
	for _, bad := range [][2]int{{101, 1}, {-1, 1}, {1, 51}, {1, -1}} {
		assert.Equal(t, 422, errx.HTTPStatus(svc.SetPaceLimits(ctx, id, bad[0], bad[1])), "%v", bad)
	}
	assert.Nil(t, saved, "a refused value saves nothing")
}
