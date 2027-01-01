//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/project/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// ProjectStorageSuite runs integration tests for project MongoStorage against
// a real MongoDB instance managed via dockertest.
type ProjectStorageSuite struct {
	suite.Suite
	mongoContainer *dockermongo.Container
	ses            *mg.Session
	storage        *storage.MongoStorage
}

func (s *ProjectStorageSuite) SetupSuite() {
	container, err := dockermongo.Start()
	s.Require().NoError(err)
	s.mongoContainer = container

	ses := container.Session("test_projects")
	err = ses.Connect(context.Background())
	s.Require().NoError(err)
	s.ses = ses

	s.storage = storage.NewMongoStorage(ses, zap.NewNop())
	err = s.storage.EnsureIndexes(context.Background())
	s.Require().NoError(err)
}

func (s *ProjectStorageSuite) TearDownSuite() {
	if s.ses != nil {
		_ = s.ses.Client().Disconnect(context.Background())
	}
	if s.mongoContainer != nil {
		_ = s.mongoContainer.Stop()
	}
}

// TearDownTest clears the projects collection between tests so each test
// starts with a clean slate without restarting the container.
func (s *ProjectStorageSuite) TearDownTest() {
	_, err := s.ses.Collection("projects").DeleteMany(context.Background(), bson.D{})
	s.NoError(err)
}

func TestProjectStorageSuite(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	suite.Run(t, new(ProjectStorageSuite))
}

// tenantCtx returns a context carrying the given tenant ID, used to satisfy
// the tenant isolation middleware expected by storage methods.
func tenantCtx(tenantID string) context.Context {
	return tenant.Set(context.Background(), tenantID)
}

func (s *ProjectStorageSuite) TestCreate_And_FindByID() {
	ctx := tenantCtx("tenant-a")

	p := &model.Project{
		TenantID:    "tenant-a",
		Name:        "Test Project",
		Description: "A test project",
	}

	s.Require().NoError(s.storage.Create(ctx, p))
	s.False(p.ID.IsZero())
	s.False(p.CreatedAt.IsZero())
	s.False(p.UpdatedAt.IsZero())

	found, err := s.storage.FindByID(ctx, p.ID)
	s.NoError(err)
	s.Equal(p.Name, found.Name)
	s.Equal(p.Description, found.Description)
	s.Equal("tenant-a", found.TenantID)
}

func (s *ProjectStorageSuite) TestFindByTenant() {
	ctxA := tenantCtx("tenant-list-a")
	ctxB := tenantCtx("tenant-list-b")

	s.Require().NoError(s.storage.Create(ctxA, &model.Project{TenantID: "tenant-list-a", Name: "Project A"}))
	s.Require().NoError(s.storage.Create(ctxB, &model.Project{TenantID: "tenant-list-b", Name: "Project B"}))

	projects, err := s.storage.FindByTenant(ctxA)
	s.NoError(err)
	s.Len(projects, 1)
	s.Equal("Project A", projects[0].Name)
}

func (s *ProjectStorageSuite) TestUpdate() {
	ctx := tenantCtx("tenant-update")

	p := &model.Project{TenantID: "tenant-update", Name: "Original"}
	s.Require().NoError(s.storage.Create(ctx, p))

	before := *p
	p.Name = "Updated"
	p.Description = "Updated desc"
	s.NoError(s.storage.Update(ctx, &before, p))

	found, err := s.storage.FindByID(ctx, p.ID)
	s.NoError(err)
	s.Equal("Updated", found.Name)
	s.Equal("Updated desc", found.Description)
}

func (s *ProjectStorageSuite) TestSoftDelete() {
	ctx := tenantCtx("tenant-delete")

	p := &model.Project{TenantID: "tenant-delete", Name: "To Delete"}
	s.Require().NoError(s.storage.Create(ctx, p))

	s.Require().NoError(s.storage.SoftDelete(ctx, p.ID))

	// Soft-deleted projects excluded from list.
	projects, err := s.storage.FindByTenant(ctx)
	s.NoError(err)
	s.Empty(projects)

	// But still findable by ID.
	found, err := s.storage.FindByID(ctx, p.ID)
	s.NoError(err)
	s.NotNil(found.DeletedAt)
}

func (s *ProjectStorageSuite) TestDuplicateName_ReturnsConflict() {
	ctx := tenantCtx("tenant-dup")

	s.Require().NoError(s.storage.Create(ctx, &model.Project{TenantID: "tenant-dup", Name: "Dup"}))

	err := s.storage.Create(ctx, &model.Project{TenantID: "tenant-dup", Name: "Dup"})
	s.Error(err)

	var domainErr *errx.Error
	s.ErrorAs(err, &domainErr)
	s.Equal(errx.KindConflict, domainErr.Kind())
}

func (s *ProjectStorageSuite) TestCrossTenantIsolation() {
	ctxA := tenantCtx("tenant-iso-a")
	ctxB := tenantCtx("tenant-iso-b")

	p := &model.Project{TenantID: "tenant-iso-a", Name: "Secret Project"}
	s.Require().NoError(s.storage.Create(ctxA, p))

	// Tenant B cannot find tenant A's project.
	_, err := s.storage.FindByID(ctxB, p.ID)
	s.ErrorIs(err, project.ErrProjectNotFound)

	// Tenant B sees no projects.
	projects, err := s.storage.FindByTenant(ctxB)
	s.NoError(err)
	s.Empty(projects)
}

func (s *ProjectStorageSuite) TestCountByTenant() {
	ctx := tenantCtx("tenant-count")

	p1 := &model.Project{TenantID: "tenant-count", Name: "Project Alpha", Key: "ALPHA"}
	p2 := &model.Project{TenantID: "tenant-count", Name: "Project Beta", Key: "BETA"}
	s.Require().NoError(s.storage.Create(ctx, p1))
	s.Require().NoError(s.storage.Create(ctx, p2))

	// Soft-delete one project; count should only include active projects.
	s.Require().NoError(s.storage.SoftDelete(ctx, p1.ID))

	count, err := s.storage.CountByTenant(ctx)
	s.NoError(err)
	s.Equal(int64(1), count)
}

func (s *ProjectStorageSuite) TestUpdate_DuplicateName() {
	ctx := tenantCtx("tenant-update-dup")

	p1 := &model.Project{TenantID: "tenant-update-dup", Name: "First", Key: "FIRST"}
	p2 := &model.Project{TenantID: "tenant-update-dup", Name: "Second", Key: "SECOND"}
	s.Require().NoError(s.storage.Create(ctx, p1))
	s.Require().NoError(s.storage.Create(ctx, p2))

	// Attempting to rename p2 to p1's name must be rejected as a conflict.
	before := *p2
	p2.Name = "First"
	err := s.storage.Update(ctx, &before, p2)
	s.Error(err)

	var domainErr *errx.Error
	s.ErrorAs(err, &domainErr)
	s.Equal(errx.KindConflict, domainErr.Kind())
}

func (s *ProjectStorageSuite) TestUpdate_NonExistentID() {
	ctx := tenantCtx("tenant-update-nonexistent")

	p := &model.Project{
		ID:       bson.NewObjectID(),
		TenantID: "tenant-update-nonexistent",
		Name:     "Ghost Project",
	}

	err := s.storage.Update(ctx, &model.Project{ID: p.ID}, p)
	s.ErrorIs(err, project.ErrProjectNotFound)
}

func (s *ProjectStorageSuite) TestSoftDelete_NonExistentID() {
	ctx := tenantCtx("tenant-delete-nonexistent")

	err := s.storage.SoftDelete(ctx, bson.NewObjectID())
	s.ErrorIs(err, project.ErrProjectNotFound)
}
