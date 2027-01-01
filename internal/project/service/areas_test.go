package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

func areaStore(projects ...*model.Project) (*mockStorage, *[]*model.Project) {
	updated := []*model.Project{}
	return &mockStorage{
		findByTenantFn: func(context.Context) ([]*model.Project, error) { return projects, nil },
		updateFn: func(_ context.Context, p *model.Project) error {
			updated = append(updated, p)
			return nil
		},
	}, &updated
}

func TestRenameArea_MovesEveryProject(t *testing.T) {
	store, updated := areaStore(
		&model.Project{ID: bson.NewObjectID(), Key: "ACME", Area: "Work"},
		&model.Project{ID: bson.NewObjectID(), Key: "PAY", Area: "Work"},
		&model.Project{ID: bson.NewObjectID(), Key: "PUMP", Area: "Home"},
	)
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))

	n, err := svc.RenameArea(tenantCtx("u1"), " Work ", "Acme")
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	require.Len(t, *updated, 2)
	for _, p := range *updated {
		assert.Equal(t, "Acme", p.Area)
	}

	counts, err := svc.AreaCounts(tenantCtx("u1"))
	require.NoError(t, err)
	assert.Equal(t, []project.AreaCount{{Name: "Acme", Projects: 2}, {Name: "Home", Projects: 1}}, counts)
}

// Other open pages follow a rename: each project that moved says so.
func TestRenameArea_PublishesEveryMovedProject(t *testing.T) {
	store, _ := areaStore(
		&model.Project{ID: bson.NewObjectID(), Key: "ACME", Area: "Work"},
		&model.Project{ID: bson.NewObjectID(), Key: "PUMP", Area: "Home"},
		&model.Project{ID: bson.NewObjectID(), Key: "PAY", Area: "Work"},
	)
	pub := &mockPublisher{}
	_, err := newTestService(t, store, pub).RenameArea(tenantCtx("u1"), "Work", "Office")
	require.NoError(t, err)
	require.Len(t, pub.published, 2)
	for _, evt := range pub.published {
		assert.Equal(t, "project.updated", evt.EventType)
		assert.Contains(t, string(evt.Data), "Office")
	}
}

func TestRenameArea_Errors(t *testing.T) {
	store, _ := areaStore(&model.Project{ID: bson.NewObjectID(), Key: "PUMP", Area: "Home"})
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))
	var de *errx.Error

	_, err := svc.RenameArea(tenantCtx("u1"), "Home", " ")
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindValidation, de.Kind())

	_, err = svc.RenameArea(tenantCtx("u1"), "Nope", "X")
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindNotFound, de.Kind())

	scoped := areascope.With(tenantCtx("u1"), &areascope.Scope{Areas: []string{"Work"}})
	_, err = svc.RenameArea(scoped, "Home", "Work")
	require.ErrorAs(t, err, &de)
	assert.Equal(t, errx.KindForbidden, de.Kind(), "a work token cannot pull home projects into work")
}

func TestCreate_ReusesTheExistingAreaSpelling(t *testing.T) {
	store, _ := areaStore(&model.Project{ID: bson.NewObjectID(), Key: "HERO", Area: "GARAGE"})
	var created *model.Project
	store.createFn = func(_ context.Context, p *model.Project) error {
		created = p
		p.ID = bson.NewObjectID()
		return nil
	}
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))

	_, err := svc.Create(tenantCtx("u1"), &project.CreateInput{Name: "Factory", Area: " garage "})
	require.NoError(t, err)
	assert.Equal(t, "GARAGE", created.Area)

	_, err = svc.Create(tenantCtx("u1"), &project.CreateInput{Name: "Garden", Area: " Garden "})
	require.NoError(t, err)
	assert.Equal(t, "Garden", created.Area, "a new area keeps the given spelling, trimmed")
}

func TestUpdate_ReusesTheExistingAreaSpelling(t *testing.T) {
	hero := &model.Project{ID: bson.NewObjectID(), Key: "HERO", Area: "GARAGE"}
	loose := &model.Project{ID: bson.NewObjectID(), Key: "LOOSE"}
	store, updated := areaStore(hero, loose)
	store.findByIDFn = func(context.Context, bson.ObjectID) (*model.Project, error) { return loose, nil }
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))

	area := "Garage"
	_, err := svc.Update(tenantCtx("u1"), loose.ID.Hex(), &project.UpdateInput{Area: &area})
	require.NoError(t, err)
	require.Len(t, *updated, 1)
	assert.Equal(t, "GARAGE", (*updated)[0].Area)
	assert.Equal(t, "Garage", area, "the caller's input is not rewritten")
}

func TestScopedCreate_UsesTheTokenSpelling(t *testing.T) {
	store, _ := areaStore()
	var created *model.Project
	store.createFn = func(_ context.Context, p *model.Project) error {
		created = p
		return nil
	}
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))
	ctx := areascope.With(tenantCtx("u1"), &areascope.Scope{Areas: []string{"Work"}})

	_, err := svc.Create(ctx, &project.CreateInput{Name: "Thing", Area: "work"})
	require.NoError(t, err)
	assert.Equal(t, "Work", created.Area)
}

func TestRenameArea_MergesIntoExistingSpellingAndRecases(t *testing.T) {
	store, updated := areaStore(
		&model.Project{ID: bson.NewObjectID(), Key: "A", Area: "work"},
		&model.Project{ID: bson.NewObjectID(), Key: "B", Area: "GARAGE"},
	)
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))

	n, err := svc.RenameArea(tenantCtx("u1"), "work", "garage")
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, "GARAGE", (*updated)[0].Area, "merging reuses the existing spelling")

	store2, updated2 := areaStore(&model.Project{ID: bson.NewObjectID(), Key: "A", Area: "work"})
	svc2 := newTestService(t, store2, event.NewNoopPublisher(zap.NewNop()))
	_, err = svc2.RenameArea(tenantCtx("u1"), "work", "Work")
	require.NoError(t, err)
	assert.Equal(t, "Work", (*updated2)[0].Area, "re-casing an area keeps what was typed")
}

func TestAreaCounts_MergesCaseVariants(t *testing.T) {
	store, _ := areaStore(
		&model.Project{Key: "HERO", Area: "GARAGE"},
		&model.Project{Key: "DEMO", Area: "GARAGE"},
		&model.Project{Key: "BLOG", Area: "garage"},
	)
	svc := newTestService(t, store, event.NewNoopPublisher(zap.NewNop()))
	counts, err := svc.AreaCounts(tenantCtx("u1"))
	require.NoError(t, err)
	assert.Equal(t, []project.AreaCount{{Name: "GARAGE", Projects: 3}}, counts)
	names, err := svc.Areas(tenantCtx("u1"))
	require.NoError(t, err)
	assert.Equal(t, []string{"GARAGE"}, names)
}
