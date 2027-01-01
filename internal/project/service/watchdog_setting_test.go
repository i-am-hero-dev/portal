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

func TestProjectService_SetStuckAfter(t *testing.T) {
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

	require.NoError(t, svc.SetStuckAfter(ctx, id, 30))
	assert.Equal(t, 30, saved.Settings.StuckAfterMinutes)
	require.NoError(t, svc.SetStuckAfter(ctx, id, 0), "0 goes back to the default")
	assert.Equal(t, 0, saved.Settings.StuckAfterMinutes)

	saved = nil
	for _, bad := range []int{1, 4, 241, -3} {
		assert.Equal(t, 422, errx.HTTPStatus(svc.SetStuckAfter(ctx, id, bad)), "%d minutes", bad)
	}
	assert.Nil(t, saved, "a refused value saves nothing")
}
