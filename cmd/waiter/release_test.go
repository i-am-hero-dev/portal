package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func TestProjectKeys_ADeletedProjectIsNotFound(t *testing.T) {
	ctx, id, now := t.Context(), bson.NewObjectID(), utc.Now()
	store := projectmocks.NewStorage(t)
	store.EXPECT().FindByID(ctx, id).Return(&projectmodel.Project{Key: "DEMO"}, nil).Once()
	key, err := projectKeys{store}.ProjectKey(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "DEMO", key)
	store.EXPECT().FindByID(ctx, id).Return(&projectmodel.Project{Key: "DEMO", DeletedAt: &now}, nil).Once()
	_, err = projectKeys{store}.ProjectKey(ctx, id)
	assert.Equal(t, 404, errx.HTTPStatus(err))
}
