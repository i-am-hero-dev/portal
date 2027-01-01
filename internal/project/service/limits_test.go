package service_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
)

// A limit counts letters, not bytes: a Cyrillic letter is two bytes.
func TestLimitsCountLetters(t *testing.T) {
	ctx := tenantCtx("test-tenant")
	store := &mockStorage{findByIDFn: func(_ context.Context, id bson.ObjectID) (*model.Project, error) {
		return &model.Project{ID: id, Name: "Old"}, nil
	}}
	svc := newTestService(t, store, &mockPublisher{})

	p, err := svc.Create(ctx, &project.CreateInput{Name: strings.Repeat("я", 100), Area: strings.Repeat("д", 60)})
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("д", 60), p.Area)
	_, err = svc.Create(ctx, &project.CreateInput{Name: strings.Repeat("я", 101)})
	require.ErrorIs(t, err, project.ErrProjectNameTooLong)

	area := strings.Repeat("д", 60)
	_, err = svc.Update(ctx, bson.NewObjectID().Hex(), &project.UpdateInput{Area: &area})
	require.NoError(t, err)
	area += "д"
	_, err = svc.Update(ctx, bson.NewObjectID().Hex(), &project.UpdateInput{Area: &area})
	require.Error(t, err)
	_, err = svc.RenameArea(ctx, "Home", area)
	require.Error(t, err)
}
